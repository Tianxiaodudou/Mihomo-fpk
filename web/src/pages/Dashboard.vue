<script setup>
import { ref, inject, computed, onMounted, onUnmounted } from 'vue'
import { api } from '../api'
import { primaryGroup, resolveChain, effectiveNode, historyDelay, fmtDelay, delayClass } from '../proxies'
import { DONATE_WX, DONATE_ALI } from '../donate'

// 开源仓库地址（捐赠卡片里的可点击链接）
const GITHUB_URL = 'https://github.com/Tianxiaodudou/Mihomo-fpk'
// 捐赠收款码放大预览（小卡片只放缩略图，点开看大图再扫）
const zoom = ref('')

const emit = defineEmits(['goto'])
const notify = inject('notify')
const status = inject('status')
const loadStatus = inject('loadStatus')

const busy = ref(false)
const copied = ref('')
const testing = ref(false)
const proxies = ref({})
const liveDelay = ref(null)

const chain = computed(() => resolveChain(proxies.value, (primaryGroup(proxies.value) || {}).name))
const chainText = computed(() => (chain.value.length ? chain.value.join(' → ') : '—'))
const currentNode = computed(() => effectiveNode(proxies.value, chain.value))
const nodeDelay = computed(() => (liveDelay.value !== null ? liveDelay.value : historyDelay(proxies.value, currentNode.value)))

async function loadProxies() {
  if (!status.value.running) {
    proxies.value = {}
    return
  }
  try {
    proxies.value = await api.get('/api/proxies')
  } catch (e) {
    /* 内核刚起/刚停时可能短暂失败，忽略 */
  }
}

// 测速前先确认内核在运行：内核停止时所有延迟必然超时，测了没有意义
async function ensureKernel() {
  let ok = false
  try {
    const st = await api.get('/api/status')
    status.value = st
    ok = !!st.running
  } catch (e) {
    ok = !!status.value.running
  }
  if (!ok) notify('内核未运行，请先点本页总开关启动内核，再测速', true)
  return ok
}

async function testCurrent() {
  if (testing.value) return
  if (!(await ensureKernel())) return
  if (!currentNode.value) return notify('还没有生效节点，请先导入订阅并启动内核', true)
  testing.value = true
  try {
    const r = await api.raw(
      '/api/proxies/' + encodeURIComponent(currentNode.value) + '/delay?timeout=5000&url=' + encodeURIComponent('http://www.gstatic.com/generate_204')
    )
    const d = r.data && typeof r.data.delay === 'number' && r.data.delay > 0 ? r.data.delay : -1
    liveDelay.value = d
    notify(d > 0 ? '当前节点延迟 ' + d + ' ms' : '当前节点测速超时', d < 0)
  } catch (e) {
    liveDelay.value = -1
    notify(e.message, true)
  } finally {
    testing.value = false
  }
}

const siteList = [
  { id: 'github', label: 'GitHub', url: 'https://github.com/' },
  { id: 'google', label: '谷歌', url: 'https://www.google.com/generate_204' },
  { id: 'bilibili', label: '哔哩哔哩', url: 'https://www.bilibili.com/' },
  { id: 'baidu', label: '百度', url: 'https://www.baidu.com/' },
]
const siteResult = ref({})
const testingSite = ref('')

async function testSite(site, noCheck) {
  if (testingSite.value) return
  if (!noCheck && !(await ensureKernel())) return
  if (!currentNode.value) return notify('还没有生效节点，请先导入订阅并启动内核', true)
  testingSite.value = site.id
  try {
    const r = await api.raw(
      '/api/proxies/' + encodeURIComponent(currentNode.value) + '/delay?timeout=5000&url=' + encodeURIComponent(site.url)
    )
    const d = r.data && typeof r.data.delay === 'number' && r.data.delay > 0 ? r.data.delay : -1
    const next = Object.assign({}, siteResult.value)
    next[site.id] = d
    siteResult.value = next
    notify(site.label + '：' + (d > 0 ? d + ' ms' : '测试超时'), d < 0)
  } catch (e) {
    const next = Object.assign({}, siteResult.value)
    next[site.id] = -1
    siteResult.value = next
    notify(site.label + '：' + e.message, true)
  } finally {
    testingSite.value = ''
  }
}

async function testSites() {
  if (!(await ensureKernel())) return
  if (!currentNode.value) return notify('还没有生效节点，请先导入订阅并启动内核', true)
  for (const site of siteList) {
    if (!currentNode.value) break
    await testSite(site, true)
  }
}

// ---------- 运行概况的实时指标（内存占用 / 上下行速度）----------
// 后端 /api/metrics 用「相邻两次采样差值」算速度，所以这里固定 1s 轮询一次。
const metrics = ref(null)

async function loadMetrics() {
  if (!status.value.running) {
    metrics.value = null
    return
  }
  try {
    metrics.value = await api.get('/api/metrics')
  } catch (e) {
    /* 内核刚起/刚停时可能短暂失败，保留上一次数值，避免界面闪烁 */
  }
}

function fmtBytes(n) {
  n = Number(n) || 0
  if (n < 1024) return n.toFixed(0) + ' B'
  const unit = ['KB', 'MB', 'GB', 'TB']
  let i = -1
  do {
    n /= 1024
    i++
  } while (n >= 1024 && i < unit.length - 1)
  return n.toFixed(n >= 100 ? 0 : 1) + ' ' + unit[i]
}
function fmtSpeed(n) {
  return fmtBytes(n) + '/s'
}
function fmtMem(mb) {
  if (mb === undefined || mb === null || !Number(mb)) return '—'
  return Number(mb).toFixed(1) + ' MB'
}

let timer = null
let mtimer = null
onMounted(async () => {
  await loadStatus()
  await loadProxies()
  await loadMetrics()
  timer = setInterval(() => {
    if (!busy.value) loadProxies()
  }, 15000)
  mtimer = setInterval(loadMetrics, 1000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
  if (mtimer) clearInterval(mtimer)
})

const lanAddr = computed(() => {
  const host = location.hostname || 'NAS-IP'
  return host + ':' + (status.value.port || 7890)
})

// 等待内核状态变成期望值（内核启动是异步的，需要等它真正生效）
async function waitRunning(expect, tries = 24, gap = 500) {
  for (let i = 0; i < tries; i++) {
    await new Promise((r) => setTimeout(r, gap))
    await loadStatus()
    if (!!status.value.running === expect) return true
  }
  return false
}

async function togglePower() {
  if (busy.value) return
  busy.value = true
  try {
    const on = !status.value.running
    const r = await api.put('/api/power', { enable: on })
    notify(r.message || (on ? '内核已启动' : '内核已关闭'))
    if (on) {
      // 总开关打开：等内核生效后立刻刷新「当前正在使用的节点」
      liveDelay.value = null
      const ok = await waitRunning(true)
      await loadProxies()
      const cur = currentNode.value
      if (ok && cur) notify('当前节点：' + cur)
      else if (!ok) notify('内核启动较慢，正在后台继续刷新当前节点', true)
    } else {
      await loadStatus()
      proxies.value = {}
      liveDelay.value = null
    }
  } catch (e) {
    notify(e.message, true)
  } finally {
    busy.value = false
  }
}

async function updateAll() {
  if (busy.value) return
  busy.value = true
  notify('正在更新订阅…')
  try {
    const r = await api.post('/api/subs/update', {})
    let msg = '订阅更新完成：可用节点 ' + r.unique + ' 个'
    if (r.duplicated) msg += '，去重 ' + r.duplicated + ' 个'
    notify(msg)
    if (r.errors && r.errors.length) notify(r.errors.join('；'), true)
    await loadStatus()
  } catch (e) {
    notify(e.message, true)
  } finally {
    busy.value = false
  }
}

async function copy(text, tag) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
    } else {
      const ta = document.createElement('textarea')
      ta.value = text
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    copied.value = tag
    setTimeout(() => (copied.value = ''), 1800)
  } catch (e) {
    notify('复制失败，请手动选择文本', true)
  }
}

function fmtTime(ts) {
  if (!ts) return '—'
  const d = new Date(ts * 1000)
  const p = (n) => String(n).padStart(2, '0')
  return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes())
}

</script>

<template>
  <div class="card">
    <div class="row between">
      <div class="row">
        <div class="switch" :class="{ on: status.running }" @click="togglePower"></div>
        <div>
          <div><b>总开关</b>
            <span class="badge" :class="status.running ? 'on' : 'off'">{{ status.running ? '已开启' : '已关闭' }}</span>
          </div>
          <div class="muted"><span class="kw kw-act">开启</span>后<span class="kw kw-key">内核</span>开始对外提供<span class="kw kw-key">代理服务</span>；<span class="kw kw-act">关闭</span>立即停止，不影响已保存的配置。</div>
        </div>
      </div>
      <button class="primary" :disabled="busy" @click="updateAll">立即更新全部订阅</button>
    </div>
    <div v-if="status.last_error" class="errbox" style="margin-top:12px">内核提示：{{ status.last_error }}</div>
    <div v-for="(n, i) in (status.notices || [])" :key="i" class="notice" style="margin-top:12px">{{ n }}</div>
  </div>

  <div class="card">
    <h2>代理入口</h2>
    <div class="stat-grid proxy-grid">
      <div class="stat">
        <div class="k">局域网地址（HTTP / SOCKS5 同端口混合）</div>
        <div class="v mono">{{ lanAddr }}</div>
        <div class="row" style="margin-top:8px">
          <button class="sm" @click="copy(lanAddr, 'lan')">{{ copied === 'lan' ? '已复制' : '复制' }}</button>
        </div>
      </div>
      <div class="stat">
        <div class="k">内网使用提示</div>
        <div class="v" style="font-size:12px; font-weight:400; line-height:1.7; color:var(--fg2)">
          手机 / 电脑把 <span class="kw kw-val">HTTP</span> 或 <span class="kw kw-val">SOCKS5</span> 代理设为左侧地址即可；<span class="kw kw-key">端口</span>可在<span class="kw kw-act">「设置」</span>中修改，<span class="kw kw-ok">国内网站默认直连</span>、境外流量走所选<span class="kw kw-key">节点</span>。
        </div>
      </div>
      <!-- ===== 捐赠卡片（二级卡片：完全自愿，与任何功能/权限无关）=====
           与上面两张卡同一行、各占 1/3 宽，面积天然小于两张卡之和 -->
      <div class="stat donate-mini">
        <div class="k">捐赠支持（完全免费 · 完全自愿）</div>
        <div class="donate-mini-body">
          <div class="donate-mini-text">
            <p>🌐 完全开源 · 源码在 <a class="donate-link" :href="GITHUB_URL" target="_blank" rel="noopener" :title="GITHUB_URL">GitHub 仓库 ↗</a> · 欢迎 issue / PR</p>
            <p>☕ 好用就打赏杯奶茶钱，<b class="kw kw-ok">自愿</b>，不解锁 / 不加速 / 不影响使用</p>
          </div>
          <div class="donate-mini-qrs">
            <figure>
              <img :src="DONATE_WX" alt="微信收款码" title="微信扫码打赏（点开可放大）" @click="zoom = DONATE_WX">
              <figcaption>微信</figcaption>
            </figure>
            <figure>
              <img :src="DONATE_ALI" alt="支付宝收款码" title="支付宝扫码打赏（点开可放大）" @click="zoom = DONATE_ALI">
              <figcaption>支付宝</figcaption>
            </figure>
          </div>
        </div>
      </div>
    </div>
  </div>

  <Teleport to="body">
    <div v-if="zoom" class="qr-mask" @click="zoom = ''">
      <img :src="zoom" alt="收款码" class="qr-big" @click.stop>
      <div class="qr-tip">点任意处关闭 · 用微信 / 支付宝扫码</div>
    </div>
  </Teleport>

  <div class="card">
    <div class="row between">
      <h2 style="margin:0">当前节点</h2>
      <div class="row">
        <span class="badge" :class="delayClass(nodeDelay)">{{ fmtDelay(nodeDelay) }}</span>
        <button :disabled="testing" @click="testCurrent">
          {{ testing ? '测速中…' : '测速' }}
        </button>
        <button @click="emit('goto', 'nodes')">切换节点</button>
      </div>
    </div>
    <div class="stat-grid" style="margin-top:8px">
      <div class="stat"><div class="k">出口链路</div><div class="v mono">{{ chainText }}</div></div>
      <div class="stat"><div class="k">当前节点</div><div class="v mono">{{ currentNode || '—' }}</div></div>
      <div class="stat"><div class="k">延迟</div><div class="v">{{ status.running ? fmtDelay(nodeDelay) : '内核未运行' }}</div></div>
    </div>
    <div class="muted" style="margin-top:8px">
      境外流量经由该<span class="kw kw-key">节点</span>，<span class="kw kw-ok">国内网站默认直连</span>；<span class="kw kw-key">延迟</span>为最近一次测速结果，可点<span class="kw kw-act">「测速」</span>重新测量。
    </div>
  </div>

  <div class="card">
    <div class="row between">
      <h2 style="margin:0">网络测试 <small>经当前<span class="kw kw-key">生效节点</span>访问下列站点</small></h2>
      <button :disabled="!!testingSite" @click="testSites">全部测试</button>
    </div>
    <div class="stat-grid" style="margin-top:8px">
      <div v-for="site in siteList" :key="site.id" class="stat">
        <div class="k">{{ site.label }}</div>
        <div class="v"><span class="badge" :class="delayClass(siteResult[site.id])">{{ fmtDelay(siteResult[site.id]) }}</span></div>
        <div class="row" style="margin-top:8px">
          <button class="sm" :disabled="!!testingSite" @click="testSite(site)">
            {{ testingSite === site.id ? '测试中…' : '测试' }}
          </button>
        </div>
      </div>
    </div>
    <div class="muted" style="margin-top:8px">
      测试方式是让<span class="kw kw-key">「当前生效节点」</span>分别去访问上述站点并返回真实往返<span class="kw kw-key">延迟</span>；显示<span class="kw kw-danger">「超时」</span>表示该节点访问该站点<span class="kw kw-danger">不通或过慢</span>。
    </div>
  </div>

  <div class="card">
    <h2>运行概况</h2>
    <div class="stat-grid">
      <div class="stat"><div class="k">内核版本</div><div class="v mono">{{ status.mihomo_version || '未运行' }}</div></div>
      <div class="stat"><div class="k">应用版本</div><div class="v mono">{{ status.app_version }}</div></div>
      <div class="stat"><div class="k">订阅数量</div><div class="v">{{ status.sub_count }}</div></div>
      <div class="stat"><div class="k">当前订阅</div><div class="v">{{ status.active_sub || '未激活' }}</div></div>
      <div class="stat"><div class="k">节点合计</div><div class="v">{{ status.node_count }}</div></div>
      <div class="stat"><div class="k">策略组</div><div class="v">{{ status.group_count }}</div></div>
      <div class="stat"><div class="k">自动更新</div><div class="v">{{ status.auto_update ? ('每 ' + status.auto_hours + ' 小时') : '未开启' }}</div></div>
      <div class="stat"><div class="k">自动切换订阅</div><div class="v">{{ status.auto_switch ? '已开启' : '未开启' }}</div></div>
      <div class="stat"><div class="k">最近更新</div><div class="v">{{ fmtTime(status.last_update) }}</div></div>
      <div class="stat">
        <div class="k">内存占用（内核常驻）</div>
        <div class="v mono">{{ status.running ? fmtMem(metrics ? metrics.memory_mb : null) : '未运行' }}</div>
      </div>
      <div class="stat">
        <div class="k">实时下载速度 ↓</div>
        <div class="v mono">{{ status.running && metrics ? fmtSpeed(metrics.down) : '未运行' }}</div>
      </div>
      <div class="stat">
        <div class="k">实时上传速度 ↑</div>
        <div class="v mono">{{ status.running && metrics ? fmtSpeed(metrics.up) : '未运行' }}</div>
      </div>
      <div class="stat">
        <div class="k">累计流量（本次内核）</div>
        <div class="v mono">
          <template v-if="status.running && metrics">↓ {{ fmtBytes(metrics.download_total) }} · ↑ {{ fmtBytes(metrics.upload_total) }}</template>
          <template v-else>未运行</template>
        </div>
      </div>
    </div>
    <div v-if="status.auto_switch && status.switch_info" class="notice" :class="{ errbox: status.switch_err }" style="margin-top:10px">
      自动切换：{{ status.switch_info }}<span v-if="status.switch_at" class="muted">（{{ fmtTime(status.switch_at) }}）</span>
    </div>
    <div class="row" style="margin-top:12px">
      <button @click="emit('goto', 'subs')">管理订阅</button>
      <button @click="emit('goto', 'nodes')">查看节点</button>
      <button @click="emit('goto', 'logs')">查看日志</button>
    </div>
  </div>
</template>

<style scoped>
/* ===== 代理入口：三张卡同一行、自适应等分 ===== */
.proxy-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
@media (max-width: 900px) { .proxy-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 620px) { .proxy-grid { grid-template-columns: 1fr; } }

/* ===== 捐赠卡片（代理入口的第三个二级卡片）=====
   与另外两张卡同行、等宽，面积天然小于两张卡之和；文案保持两行。 */
.donate-mini { display: flex; flex-direction: column; }
.donate-mini .k { margin-bottom: 6px; }
.donate-mini-body { display: flex; flex-direction: column; gap: 8px; }
.donate-mini-text p {
  margin: 0 0 4px;
  font-size: 12px;
  font-weight: 400;
  line-height: 1.65;
  color: var(--fg2);
}
.donate-mini-text p:last-child { margin-bottom: 0; }
.donate-link { color: var(--primary); font-weight: 600; text-decoration: underline; text-underline-offset: 2px; }
.donate-link:hover { color: var(--primary-hover); }
.donate-mini-qrs { display: flex; gap: 14px; flex-wrap: wrap; }
.donate-mini-qrs figure { margin: 0; text-align: center; }
.donate-mini-qrs img {
  display: block;
  height: 84px;
  width: auto;
  background: #fff;
  border: 1px solid var(--border);
  border-radius: 6px;
  cursor: zoom-in;
}
.donate-mini-qrs img:hover { border-color: var(--primary); }
.donate-mini-qrs figcaption { margin-top: 4px; font-size: 11.5px; color: var(--muted); }

/* 点开的大图（扫码用） */
.qr-mask {
  position: fixed;
  inset: 0;
  z-index: 999;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 20px;
  background: rgba(0, 0, 0, .62);
  cursor: zoom-out;
}
.qr-big {
  max-width: 92vw;
  max-height: 78vh;
  background: #fff;
  border-radius: 12px;
  padding: 8px;
  box-shadow: 0 12px 40px -12px rgba(0, 0, 0, .6);
}
.qr-tip { font-size: 12.5px; color: #fff; opacity: .85; }

@media (max-width: 620px) {
  .donate-mini-qrs { justify-content: flex-start; }
}
</style>
