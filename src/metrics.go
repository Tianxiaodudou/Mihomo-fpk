package main

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 运行概况的实时指标（下行/上行速度、内核内存占用）。
//
// 设计说明：
//   - 只提供「按需采样」：前端每次调用 /api/metrics 时向后端取一次内核 /connections，
//     用相邻两次累计流量的差值 ÷ 时间差得到实时速度。这样界面关掉后不会留后台轮询，
//     也不会给内核管理接口增加任何常驻负担。
//   - 内核 /connections 里的 downloadTotal / uploadTotal 是内核启动后只增不减的累计值，
//     内核重启会归零；此时判定为「不可比」直接把速度置 0，不会出现负数或跳变。
//   - 内存优先用内核上报的 memory（字节）；拿不到时读 /proc/<pid>/status 的 VmRSS 兜底
//     （非 Linux 平台读不到就显示 0，不影响其它字段）。
type metricsSample struct {
	valid     bool
	up        float64
	down      float64
	mem       uint64
	upTotal   uint64
	downTotal uint64
	at        time.Time
}

var (
	metricsMu     sync.Mutex
	metricsLast   metricsSample
	metricsMinGap = 150 * time.Millisecond // 采样间隔小于该值时不重算速度，避免抖动
)

// round1 保留一位小数（速度/内存 MB 展示用）。
func round1(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return math.Round(f*10) / 10
}

// kernelRSS 读取内核进程常驻内存（字节）；非 Linux 或读不到返回 0。
func kernelRSS(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			return 0
		}
		kb, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

// hMetrics 返回内核实时上下行速度与内存占用（前端 1s 轮询）。
func (a *App) hMetrics(w http.ResponseWriter, r *http.Request) {
	if !a.Mihomo.Running() {
		metricsMu.Lock()
		metricsLast = metricsSample{}
		metricsMu.Unlock()
		writeJSON(w, 200, map[string]any{
			"running":        false,
			"up":             0,
			"down":           0,
			"memory":         uint64(0),
			"memory_mb":      0,
			"upload_total":   uint64(0),
			"download_total": uint64(0),
		})
		return
	}

	var up, down float64
	var mem, upTotal, downTotal uint64

	if b, code, err := a.Mihomo.API(http.MethodGet, "/connections", nil); err == nil && code == 200 {
		var c struct {
			DownloadTotal uint64 `json:"downloadTotal"`
			UploadTotal   uint64 `json:"uploadTotal"`
			Memory        uint64 `json:"memory"`
		}
		if json.Unmarshal(b, &c) == nil {
			now := time.Now()
			upTotal, downTotal, mem = c.UploadTotal, c.DownloadTotal, c.Memory
			if mem == 0 {
				mem = kernelRSS(a.Mihomo.pid())
			}

			metricsMu.Lock()
			prev := metricsLast
			if prev.valid && prev.downTotal <= downTotal && prev.upTotal <= upTotal {
				if el := now.Sub(prev.at).Seconds(); el >= metricsMinGap.Seconds() {
					down = float64(downTotal-prev.downTotal) / el
					up = float64(upTotal-prev.upTotal) / el
				} else {
					// 采样过密：沿用上一次计算结果，避免出现 0 或尖峰
					down, up = prev.down, prev.up
				}
			}
			metricsLast = metricsSample{
				valid:     true,
				up:        up,
				down:      down,
				mem:       mem,
				upTotal:   upTotal,
				downTotal: downTotal,
				at:        now,
			}
			metricsMu.Unlock()
		}
	}

	writeJSON(w, 200, map[string]any{
		"running":        true,
		"up":             round1(up),
		"down":           round1(down),
		"memory":         mem,
		"memory_mb":      round1(float64(mem) / 1048576.0),
		"upload_total":   upTotal,
		"download_total": downTotal,
	})
}
