<script setup>
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { api } from '../api'
import { proxyMap, isGroup } from '../proxies'

const notify = inject('notify')
const status = inject('status')
const loadStatus = inject('loadStatus')

const rows = ref([])
const totals = ref({ up: 0, down: 0 })
const errMsg = ref('')
const busy = ref(false)

// 速度基线：上一次采样的「每条连接累计流量」与采样时刻
let prevMap = new Map()
let prevAt = 0
let timer = null
let ptimer = null
let inFlight = false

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

// 内核重启后累计流量归零，基线必须一起清掉，否则会算出负速度
function resetBaseline() {
  prevMap = new Map()
  prevAt = 0
}

function chainOf(c) {
  const arr = Array.isArray(c && c.chains) ? c.chains.filter((x) => !!x) : []
  return arr
}

// 策略组 / 节点名对照表（来自 /api/proxies），用来在 chains 里挑出真正的「出口节点」。
// 内核给的是「节点在前、策略组在后」，这里再按 isGroup 兜一层，顺序变了也不会显示错。
let groupMap = {}

async function loadProxiesLite() {
  try {
    const m = proxyMap(await api.get('/api/proxies')) || {}
    const g = {}
    for (const k of Object.keys(m)) g[k] = isGroup(m[k])
    groupMap = g
  } catch (e) {
    /* 内核刚起时可能取不到，保持上一次的结果 */
  }
}

function nodeName(chains) {
  const real = chains.find((n) => !groupMap[n])
  const first = real || chains[0] || ''
  if (!first || first === 'DIRECT') return '直连'
  if (first === 'REJECT' || first === 'REJECT-DROP') return '拒绝'
  return first
}

function applyData(d) {
  const now = Date.now()
  const list = Array.isArray(d && d.connections) ? d.connections : []
  const upTotal = Number(d && d.uploadTotal) || 0
  const downTotal = Number(d && d.downloadTotal) || 0
  // 内核重启：累计值变小 → 之前的所有记录都不再有效（与内核行为保持一致）
  if (downTotal < totals.value.down || upTotal < totals.value.up) resetBaseline()

  const gap = prevAt ? (now - prevAt) / 1000 : 0
  const next = new Map()
  const out = []

  for (const c of list) {
    if (!c || !c.id) continue
    const meta = c.metadata || {}
    const up = Number(c.upload) || 0
    const down = Number(c.download) || 0
    const old = prevMap.get(c.id)
    let upSpeed = 0
    let downSpeed = 0
    if (old && gap > 0.2) {
      if (up >= old.up) upSpeed = (up - old.up) / gap
      if (down >= old.down) downSpeed = (down - old.down) / gap
    }
    next.set(c.id, { up, down })

    const chains = chainOf(c)
    const host = String(meta.host || '').trim()
    const ip = String(meta.destinationIP || '').trim()
    const port = String(meta.destinationPort || '').trim()
    const rule = [c.rule, c.rulePayload].filter(Boolean).join('：')
    // 主标题优先用域名（host），副标题补上真实目标 IP / 端口
    let hostSub = ''
    if (host && ip && host !== ip) hostSub = port ? ip + ':' + port : ip
    else if (port) hostSub = '端口 ' + port

    out.push({
      id: c.id,
      host: host || ip || '未知主机',
      hostSub: hostSub,
      node: nodeName(chains),
      chain: chains.length ? chains.join(' → ') : '',
      rule: rule,
      network: String(meta.network || '').toLowerCase(),
      source: [String(meta.sourceIP || ''), String(meta.sourcePort || '')].filter(Boolean).join(':'),
      up,
      down,
      upSpeed,
      downSpeed
    })
  }

  out.sort((a, b) => (b.down + b.up) - (a.down + a.up))
  prevMap = next
  prevAt = now
  rows.value = out
  totals.value = { up: upTotal, down: downTotal }
}

async function load(force) {
  if (inFlight) return
  if (!status.value.running) {
    rows.value = []
    totals.value = { up: 0, down: 0 }
    resetBaseline()
    return
  }
  // 页面在后台时不刷，省掉无人看的轮询
  if (!force && typeof document !== 'undefined' && document.hidden) return
  inFlight = true
  try {
    const d = await api.get('/api/connections')
    applyData(d)
    errMsg.value = ''
  } catch (e) {
    errMsg.value = e.message
  } finally {
    inFlight = false
  }
}

async function closeOne(row) {
  try {
    await api.del('/api/connections/' + encodeURIComponent(row.id))
    notify('已关闭：' + row.host)
    await load(true)
  } catch (e) {
    notify(e.message, true)
  }
}

async function closeAll() {
  if (busy.value) return
  if (!rows.value.length) return notify('当前没有连接', true)
  if (!confirm('确定关闭当前全部 ' + rows.value.length + ' 条连接吗？')) return
  busy.value = true
  try {
    await api.del('/api/connections')
    notify('已关闭全部连接')
    resetBaseline()
    await load(true)
  } catch (e) {
    notify(e.message, true)
  } finally {
    busy.value = false
  }
}

const sumSpeed = computed(() => {
  let up = 0
  let down = 0
  for (const r of rows.value) {
    up += r.upSpeed
    down += r.downSpeed
  }
  return { up, down }
})

onMounted(async () => {
  await loadStatus()
  await loadProxiesLite()
  await load(true)
  timer = setInterval(load, 1000)
  ptimer = setInterval(loadProxiesLite, 60000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
  if (ptimer) clearInterval(ptimer)
  timer = null
  ptimer = null
  resetBaseline()
})
</script>

<template>
  <div class="card">
    <div class="row between">
      <h2 style="margin:0">
        连接
        <small>共 {{ rows.length }} 条</small>
      </h2>
      <div class="row">
        <span class="badge" :class="status.running ? 'on' : 'off'">{{ status.running ? '实时刷新中' : '内核未运行' }}</span>
        <button class="sm" :disabled="!status.running" @click="load(true)">刷新</button>
        <button class="sm" :disabled="busy || !rows.length" @click="closeAll">关闭全部</button>
      </div>
    </div>
    <div class="stat-grid" style="margin-top:10px">
      <div class="stat"><div class="k">实时下载速度 ↓</div><div class="v mono">{{ status.running ? fmtSpeed(sumSpeed.down) : '未运行' }}</div></div>
      <div class="stat"><div class="k">实时上传速度 ↑</div><div class="v mono">{{ status.running ? fmtSpeed(sumSpeed.up) : '未运行' }}</div></div>
      <div class="stat"><div class="k">累计下载（本次内核）</div><div class="v mono">{{ status.running ? fmtBytes(totals.down) : '未运行' }}</div></div>
      <div class="stat"><div class="k">累计上传（本次内核）</div><div class="v mono">{{ status.running ? fmtBytes(totals.up) : '未运行' }}</div></div>
    </div>
    <div class="muted" style="margin-top:10px">
      这里只显示内核<span class="kw kw-key">当前存活</span>的连接，每秒刷新一次速度；<span class="kw kw-warn">内核重启后全部记录都会消失</span>（累计流量同时清零），这是内核本身的行为。
      没有流量经过代理的连接（例如<span class="kw kw-ok">国内直连</span>）不会出现在这里。
    </div>
    <div v-if="errMsg" class="errbox" style="margin-top:10px">读取连接失败：{{ errMsg }}</div>
  </div>

  <div class="card">
    <div v-if="!status.running" class="empty">内核未运行，启动后可在此查看实时连接。</div>
    <div v-else-if="!rows.length" class="empty">暂无连接。浏览器 / APP 走这个代理产生流量后，这里会实时显示。</div>
    <div v-else class="conn-table">
      <div class="conn-row conn-head">
        <div class="c-cell">主机</div>
        <div class="c-cell">经过节点</div>
        <div class="c-cell num">下载速度</div>
        <div class="c-cell num">上传速度</div>
        <div class="c-cell num">总下载</div>
        <div class="c-cell num">总上传</div>
        <div class="c-cell"></div>
      </div>
      <div v-for="r in rows" :key="r.id" class="conn-row">
        <div class="c-cell c-host">
          <div class="mono host-name" :title="r.chain ? (r.host + ' → ' + r.chain) : r.host">{{ r.host }}</div>
          <div class="host-sub">
            <span v-if="r.hostSub" class="mono">{{ r.hostSub }}</span>
            <span v-if="r.rule" class="rule">{{ r.rule }}</span>
          </div>
        </div>
        <div class="c-cell c-node">
          <span class="node-tag" :title="r.chain">{{ r.node }}</span>
        </div>
        <div class="c-cell num mono" data-k="下载速度">{{ fmtSpeed(r.downSpeed) }}</div>
        <div class="c-cell num mono" data-k="上传速度">{{ fmtSpeed(r.upSpeed) }}</div>
        <div class="c-cell num mono" data-k="总下载">{{ fmtBytes(r.down) }}</div>
        <div class="c-cell num mono" data-k="总上传">{{ fmtBytes(r.up) }}</div>
        <div class="c-cell c-act">
          <button class="sm" @click="closeOne(r)">关闭</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.conn-table { display: flex; flex-direction: column; }
.conn-row {
  display: grid;
  grid-template-columns: minmax(0, 2.4fr) minmax(0, 1.3fr) 88px 88px 88px 88px 62px;
  gap: 8px;
  align-items: center;
  padding: 9px 6px;
  border-top: 1px solid var(--soft);
  font-size: 13px;
}
.conn-row:first-child { border-top: none; }
.conn-head {
  padding: 4px 6px 8px;
  border-top: none;
  font-size: 12px;
  color: var(--muted);
  font-weight: 600;
}
.conn-head .c-cell { color: var(--muted); }
.conn-table > .conn-row:not(.conn-head):hover { background: var(--accent-soft); border-radius: 8px; }
.c-cell { min-width: 0; }
.num { text-align: right; font-variant-numeric: tabular-nums; }
.conn-head .num { text-align: right; }
.host-name { font-size: 13px; font-weight: 600; word-break: break-all; }
.host-sub { margin-top: 2px; font-size: 11.5px; color: var(--muted); display: flex; gap: 8px; flex-wrap: wrap; }
.host-sub .rule { color: var(--k-key); }
.node-tag {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
  font-size: 12px;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--active-bg);
  color: var(--primary);
}
.c-act { text-align: right; }

@media (max-width: 760px) {
  .conn-head { display: none; }
  .conn-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 12px;
    padding: 10px 2px;
  }
  .conn-row .c-host { flex: 1 1 100%; order: 1; }
  .conn-row .c-node { flex: 1 1 auto; order: 2; min-width: 0; }
  .conn-row .num { flex: 0 0 auto; order: 3; text-align: left; color: var(--fg2); }
  .conn-row .num[data-k]::before { content: attr(data-k) " "; color: var(--muted); }
  .conn-row .c-act { flex: 0 0 auto; order: 9; margin-left: auto; }
}
</style>
