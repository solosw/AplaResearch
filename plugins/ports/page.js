const style = document.createElement('style')
style.textContent = `
* { box-sizing: border-box }
.panel {
  --muted: color-mix(in srgb, currentColor 70%, transparent);
  --line: color-mix(in srgb, currentColor 12%, transparent);
  --hover: color-mix(in srgb, currentColor 8%, transparent);
  --gold: #e7b36e; --link: #a65b05;
  padding: 10px 12px; line-height: 1.4; overflow-wrap: anywhere;
}
.vscode-dark .panel, .vscode-high-contrast .panel { --link: #edb875 }
header, .tools, .group, .connection, .draft, .summary { display: flex; align-items: center }
header { justify-content: space-between; height: 26px; font-weight: 600; font-size: .92rem; color: var(--muted) }
button, input, select { min-width: 0; border: 0; border-radius: 5px; color: inherit; background: transparent; padding: 5px 10px }
button { cursor: pointer; font-size: .96rem; line-height: 20px; font-weight: 500 }
button:hover, .group button { background: var(--hover) }
button:disabled { cursor: default; opacity: .5 }
button:focus-visible, input:focus, select:focus { outline: 2px solid var(--gold); outline-offset: 1px }
svg { width: 17px; height: 17px; flex: none; display: block }
.icon { width: 25px; height: 25px; flex: none; display: grid; place-items: center; color: var(--muted); padding: 0 }
header .icon { color: inherit }
header svg { width: 19px; height: 19px }
.icon:hover { color: var(--link); background: var(--hover) }
form { margin: 4px 0 8px; padding: 8px; border: 1px solid var(--line); border-radius: 7px; display: grid; grid-template-columns: minmax(0,1fr); gap: 6px }
.group, .connection, .draft { flex-wrap: wrap; gap: 7px }
.group button:hover { background: color-mix(in srgb, currentColor 14%, transparent) }
.group button[aria-pressed=true], .primary { background: var(--gold); color: #302315 }
.primary:hover { background: #edbf82 }
.connection { color: var(--muted); font-size: .93rem; flex-wrap: nowrap }
.connection span, .connection select { flex: 1; min-width: 0 }
.connection span { white-space: nowrap; overflow: hidden; text-overflow: ellipsis }
.directions button { display: flex; gap: 5px; max-width: 100%; white-space: nowrap }
.directions span { overflow: hidden; text-overflow: ellipsis; max-width: 12em }
.ports { display: grid; grid-template-columns: minmax(0,1fr) minmax(0,1fr) auto; gap: 7px; align-items: end }
input, select { width: 100%; min-height: 31px; border: 1px solid var(--line); padding: 4px 7px; font-size: 1rem; color: var(--vscode-editor-foreground, inherit); text-overflow: ellipsis }
input::placeholder { color: color-mix(in srgb,currentColor 52%,transparent) }
input::-webkit-inner-spin-button { appearance: none }
option { background: var(--vscode-editor-background, Canvas); color: var(--vscode-editor-foreground, CanvasText) }
.hint, .blank, .draft, .state { font-size: .9rem; color: var(--muted) }
.draft { padding: 7px; background: color-mix(in srgb,var(--gold) 12%,transparent); border-radius: 5px; margin-top: 5px }
.draft span { flex: 1 1 12em }
p { margin: 0 }
.problem, .failed .state { color: var(--vscode-errorForeground, #c04438); font-size: .93rem }
.problem { padding-block: 4px }
.blank { padding-top: 14px; text-align: center }
article { display: grid; grid-template-columns: 14px minmax(0,1fr) auto; align-items: center; column-gap: 8px; padding: 7px 0; min-height: 55px; border-bottom: 1px solid var(--line) }
article > svg { color: var(--muted); width: 14px; height: 14px }
.path, .summary { min-width: 0 }
.summary { gap: 6px; min-height: 20px; white-space: nowrap }
.summary strong { font-size: 1rem; font-variant-numeric: tabular-nums; font-weight: 600 }
.route { color: var(--muted); overflow: hidden; text-overflow: ellipsis; font-size: .97rem }
.address { display: block; color: var(--link); font-size: 1rem; line-height: 20px; user-select: all; padding: 0; text-align: left; overflow-wrap: anywhere }
button.address:hover { text-decoration: underline; background: transparent }
article .problem, article .traffic { grid-column: 2 / -1 }
article .traffic { margin: 2px 0; overflow-wrap: anywhere; color: var(--muted); font-size: .9rem }
@media(max-width: 365px) {
  .panel { padding-inline: 8px }
  .ports { grid-template-columns: minmax(0,1fr) }
  .summary { gap: 5px }
  .route { flex: 1 }
  article { column-gap: 4px }
}
`
document.head.append(style)

const call = (action, params) => apla.call('ports.' + action, params)
const loopback = '127.0.0.1'
const statusText = {starting: '连接中', running: '映射中', failed: '已失败'}

const Icon = {
  props: ['name'],
  data: () => ({ paths: {
    add: 'M12 3v18M3 12h18', close: 'M4 4l16 16M20 4L4 20',
    left: 'M20 12H4m7-7-7 7 7 7', right: 'M4 12h16m-7-7 7 7-7 7',
    copy: 'M9 5h8q3 0 3 3v11q0 3-3 3H9q-3 0-3-3V8q0-3 3-3ZM3 17V6q0-4 4-4h8',
    check: 'm4 12 5 5L20 6', globe: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM2 12h20M12 2c-5.5 4-5.5 16 0 20 5.5-4 5.5-16 0-20Z',
    refresh: 'M20 4v6h-6m6-1a8.5 8.5 0 1 0 0 6',
  } }),
  template: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path :d="paths[name]"/></svg>',
}

export default {
  components: { Icon },
  data: () => ({
    session: '', host: '', items: [], showForm: false, busy: false,
    saved: [], savedError: '', found: [], reverse: false, service: '', listen: '',
    connections: [], selected: null, remote: null, loadingSSH: false, sshError: '',
    draft: null, reviewing: '', draftError: '', locked: false,
    problem: '', refreshError: '', copied: '', statusText,
  }),
  computed: {
    connection() { return this.connections.find(c => c.id === this.selected?.id) },
    peer() { return this.connection?.name || this.connection?.host || '远程' },
    ready() { return !!this.session && !!this.connection && !this.loadingSSH && !this.busy },
    availableSaved() {
      return this.saved.filter(s => (this.remote === false || this.matchConnection(s)) &&
        !this.items.some(i => this.sameService(i, s)))
    },
  },
  async mounted() {
    let info
    try {
      info = await call('open')
      if (this.disposed) return
      if (!apla.keepAlive) throw new Error('端口映射需要支持页面保活的桌面版本。')
      this.release = await apla.keepAlive('ports.ping', {session: info.session}, 'ports.close')
      if (this.disposed) return
      this.host = info.host
      this.session = info.session
      window.addEventListener('pagehide', this.dispose)
      this.refreshSSH()
      this.readSaved()
      this.takeDraft()
      this.timer = setInterval(this.refresh, 1800)
    } catch (err) {
      this.problem = err.message
    } finally {
      if (!this.session && info) await this.closePanel(info.session)
    }
  },
  beforeUnmount() { this.dispose() },
  methods: {
    async closePanel(session) {
      try {
        await call('close', {session})
        await this.release?.()
      } catch { /* The host retries cleanup on panel close. */ }
    },
    dispose() {
      if (this.disposed) return
      this.disposed = true
      clearInterval(this.timer)
      clearTimeout(this.copyTimer)
      window.removeEventListener('pagehide', this.dispose)
      if (this.session) this.closePanel(this.session)
    },
    toggleForm() {
      this.showForm = !this.showForm
      this.problem = ''
      if (this.showForm) {
        this.refreshSSH()
        this.$nextTick(() => this.$refs.service?.focus())
      } else {
        this.resetForm()
        this.$refs.add.focus()
      }
    },
    resetForm() {
      this.service = this.listen = this.reviewing = ''
      this.found = []
      this.locked = false
    },
    async refreshSSH() {
      if (this.loadingSSH) return
      this.loadingSSH = true
      try {
        const info = await call('sshInfo', {})
        const active = info.connections.filter(c => c.connected)
        if (typeof info.remote !== 'boolean' || (info.remote && active.length > 1)) throw new Error('无法确认工作区所属服务器')
        this.remote = info.remote
        this.connections = active
        // A new login gets a new ID. Never move a pending request to a different server.
        const previous = this.selected
        const match = previous && this.matchConnection({target: this.target(previous), sshPort: previous.port})
        if (match) this.selected = match
        else if (!previous || (!this.locked && !this.service && !this.listen)) this.selected = active.length === 1 ? active[0] : null
        this.sshError = ''
      } catch (err) {
        this.connections = []
        this.remote = null
        this.sshError = err.message
      } finally { this.loadingSSH = false }
    },
    target(c) { return c.user + '@' + c.host },
    serverName(c) {
      const addr = this.target(c) + (c.port === 22 ? '' : ':' + c.port)
      return c.name && c.name !== addr ? c.name + ' · ' + addr : addr
    },
    matchConnection(item) {
      const matches = this.connections.filter(c => this.target(c) === item.target && c.port === item.sshPort)
      return matches.length === 1 ? matches[0] : null
    },
    async readSaved(key) {
      try {
        const state = await call(key ? 'forget' : 'saved', {session: this.session, key})
        this.saved = state.items
        this.savedError = ''
      } catch (err) { this.savedError = err.message }
    },
    sameService(a, b) {
      return a.target === b.target && a.sshPort === b.sshPort && a.reverse === b.reverse &&
        (b.reverse ? a.localPort === b.localPort : a.remotePort === b.remotePort)
    },
    async restore(item, caller = '') {
      if (this.busy || this.loadingSSH || this.reviewing) return
      this.problem = ''
      await this.refreshSSH()
      if (this.disposed || this.sshError) return
      if (item.target) {
        const match = this.matchConnection(item)
        if (!match) {
          this.problem = '请先重新连接 ' + item.target + ':' + item.sshPort + '，再重试。'
          return
        }
        this.selected = match
      }
      this.resetForm()
      this.locked = !!item.target
      this.reviewing = caller
      if (caller) this.draft = null
      this.reverse = !!item.reverse
      this.service = (item.reverse ? item.localPort : item.remotePort) || ''
      this.listen = item.auto ? '' : (item.reverse ? item.remotePort : item.localPort) || ''
      this.showForm = true
      this.$nextTick(() => this.$refs.service?.focus())
    },
    detectPorts(event) {
      if (this.reverse || !event.clipboardData) return
      const text = event.clipboardData.getData('text').replace(/\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))/g, '')
      const matches = text.matchAll(/https?:\/\/(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\]):(\d{2,5})\b/gi)
      const ports = [...new Set(Array.from(matches, m => Number(m[1])).filter(p => p > 0 && p < 65536))]
      if (!ports.length) return
      event.preventDefault()
      this.found = ports.filter(p => !this.items.some(i => !i.reverse && i.connectionId === this.connection?.id && i.remotePort === p && i.status !== 'failed'))
      this.service = this.found[0] || ''
      this.problem = this.found.length ? '' : '这些端口已有映射。'
    },
    async takeDraft() {
      if (this.taking || this.draft || this.reviewing) return
      this.taking = true
      try {
        this.draft = await call('take', {})
        this.draftError = ''
      } catch (err) { this.draftError = err.message }
      finally { this.taking = false }
    },
    async refresh() {
      if (this.busy || this.reading || document.hidden) return
      this.takeDraft()
      if (!this.items.length) return
      this.reading = true
      const items = this.items
      try {
        const state = await call('list', {session: this.session})
        if (!this.busy && items === this.items) {
          this.items = state.items
          this.refreshError = ''
        }
      } catch (err) { if (items === this.items) this.refreshError = err.message }
      finally { this.reading = false }
    },
    async change(action, params) {
      if (this.busy || !this.session) return
      this.busy = true
      this.problem = ''
      try {
        const state = await call(action, {session: this.session, ...params})
        this.items = state.items
        this.refreshError = ''
        if (action === 'stop') await this.readSaved()
        if (action === 'start') {
          this.resetForm()
          this.showForm = false
        }
      } catch (err) {
        this.problem = err.message
        if (params.connectionId) await this.refreshSSH()
      } finally { this.busy = false }
    },
    setDirection(reverse) {
      this.reverse = reverse
      this.found = []
      this.problem = ''
    },
    start(event) {
      if (!this.ready || event.isComposing || event.repeat || !this.$refs.fields.reportValidity()) return
      const c = this.connection
      const target = this.target(c)
      const reverse = this.reverse
      const localPort = Number(reverse ? this.service : this.listen)
      const remotePort = Number(reverse ? this.listen : this.service)
      const service = {operation: 'dial', host: loopback, port: Number(this.service), preferred: 0}
      const listener = {operation: 'listen', host: loopback, port: Number(this.listen), preferred: this.listen ? 0 : service.port}
      const params = {
        connectionId: c.id, target, sshPort: c.port, reverse, localPort, remotePort,
        ssh: {
          id: c.id, server: target, serverPort: c.port,
          local: reverse ? service : listener, remote: reverse ? listener : service,
        },
      }
      const current = this.items.find(i => i.status !== 'failed' && this.sameService(i, params))
      if (current) {
        this.problem = current.status === 'running' ? '该服务已有映射，请使用 ' + this.address(current) + '。更换端口或连接请先停止原映射。' : '该服务正在建立映射。'
        return
      }
      return this.change('start', params)
    },
    listener(item) { return item.reverse ? item.remotePort : item.localPort },
    route(item) {
      const peer = item.target + (item.sshPort !== 22 ? ':' + item.sshPort : '')
      return item.reverse ? '本机 → ' + peer : peer + ' → 本机'
    },
    web(item) {
      return this.remote === false && !item.reverse && item.localPort > 0 && item.status === 'running'
    },
    address(item) {
      if (this.web(item)) return 'http://localhost:' + item.localPort
      const port = this.listener(item)
      return port ? loopback + ':' + port : '等待分配监听端口'
    },
    async browse(item) {
      if (!this.web(item)) return
      this.problem = ''
      try { await call('browse', {session: this.session, id: item.id}) }
      catch (err) { this.problem = err.message }
    },
    async copy(item) {
      const address = this.address(item)
      try {
        await navigator.clipboard.writeText(address)
        this.copied = item.id
        clearTimeout(this.copyTimer)
        this.copyTimer = setTimeout(() => { this.copied = '' }, 1500)
      } catch { this.problem = '无法写入剪贴板，请手动复制 ' + address }
    },
  },
  template: `<section class="panel" @keydown.esc="showForm && !busy && toggleForm()">
    <header>
      <span :title="'内核主机 ' + host + ' · 关闭标签后可从后台任务恢复'">端口</span>
      <button class="icon add" ref="add" type="button" :aria-expanded="showForm" aria-controls="add" :disabled="busy || !session" title="转发端口" aria-label="转发端口" @click="toggleForm"><Icon name="add"/></button>
    </header>
    <div v-if="sshError || (!connections.length && remote !== null)" class="connection">
      <p v-if="sshError" class="problem" role="alert">{{ sshError }}</p>
      <p v-else>请先在「设置 → SSH 服务器」连接{{ remote ? '当前工作区的服务器' : '服务器' }}。</p>
      <button type="button" class="icon refresh-ssh" title="刷新连接" aria-label="刷新连接" :disabled="busy || loadingSSH" @click="refreshSSH"><Icon name="refresh"/></button>
    </div>
    <div v-if="draft" class="draft incoming">
      <span>来自 <b>{{ draft.caller }}</b> 的待确认映射 · {{ draft.params.reverse ? draft.params.localPort : draft.params.remotePort }}</span>
      <button type="button" :disabled="busy || loadingSSH" @click="restore(draft.params, draft.caller)">填入表单</button>
      <button type="button" :disabled="busy || loadingSSH" @click="draft = null; takeDraft()">忽略</button>
    </div>
    <p v-if="draftError || savedError" role="alert" class="problem">{{ draftError || savedError }}</p>
    <div v-for="s in availableSaved" :key="s.key" class="draft saved">
      <span>{{ s.reverse ? s.localPort : s.remotePort }} · {{ route(s) }} · 已保存</span>
      <button type="button" :disabled="busy || loadingSSH || !!reviewing" @click="restore(s)">恢复</button>
      <button type="button" :disabled="busy" @click="readSaved(s.key)">忘记</button>
    </div>
    <form v-show="showForm" id="add" ref="fields" autocomplete="off" @submit.prevent>
      <div v-if="reviewing" class="draft">
        <span>请核对 <b>{{ reviewing }}</b> 提交的参数，再手动启动映射。</span>
        <button type="button" :disabled="busy" @click="resetForm">放弃草稿</button>
      </div>
      <div v-if="connections.length" class="connection">
        <select v-if="!remote && !locked && (connections.length > 1 || !connection)" name="connectionId" aria-label="服务器" :value="connection?.id || ''" :disabled="busy || loadingSSH" @change="selected = connections.find(c => c.id === $event.target.value)">
          <option value="" disabled>选择服务器</option>
          <option v-for="c in connections" :key="c.id" :value="c.id">{{ serverName(c) }}</option>
        </select>
        <span v-else-if="connection" :title="serverName(connection)">{{ serverName(connection) }}</span>
        <button type="button" class="icon refresh-ssh" title="刷新连接" aria-label="刷新连接" :disabled="busy || loadingSSH" @click="refreshSSH"><Icon name="refresh"/></button>
      </div>
      <p v-if="selected && !connection && !loadingSSH" class="problem" role="alert">{{ serverName(selected) }} 已断开，请重新连接。</p>
      <div class="group directions" role="group" aria-label="映射方向">
        <button type="button" :aria-pressed="!reverse" :disabled="busy" title="在本机访问远程服务" @click="setDirection(false)"><span>{{ peer }}</span> → 本机</button>
        <button type="button" :aria-pressed="reverse" :disabled="busy" title="在远程访问本机服务" @click="setDirection(true)">本机 → <span>{{ peer }}</span></button>
      </div>
      <div v-if="found.length > 1" class="group"><button v-for="port in found" type="button" :key="port" :aria-pressed="Number(service) === port" :disabled="busy" @click="service = port">{{ port }}</button></div>
      <div class="ports" @keydown.enter.prevent="!reviewing && start($event)">
        <input ref="service" v-model="service" :name="reverse ? 'localPort' : 'remotePort'" type="number" min="1" max="65535" :placeholder="reverse ? '本机服务端口' : '远程服务端口'" :aria-label="reverse ? '本机服务端口' : '远程服务端口'" :disabled="busy" required @paste="detectPorts">
        <input v-model="listen" :name="reverse ? 'remotePort' : 'localPort'" type="number" min="1" max="65535" placeholder="监听端口（可选）" :aria-label="reverse ? '远程监听端口（可选）' : '本机监听端口（可选）'" :disabled="busy">
        <button type="button" class="primary" :disabled="!ready" @keydown.enter.stop @click="start">转发</button>
      </div>
      <p class="hint">{{ reverse ? '远程' : '本机' }}监听端口留空时优先使用同号端口，占用时自动分配。</p>
    </form>
    <p v-if="problem || refreshError" class="problem" role="alert">{{ problem || refreshError }}</p>
    <p v-if="session && connections.length && !items.length && !showForm && !draft && !availableSaved.length" class="blank">暂无转发的端口，点击右上角的「＋」添加。</p>
    <article v-for="item in items" :key="item.id" :class="item.status">
      <Icon :name="item.reverse ? 'right' : 'left'"/>
      <div class="path" :title="route(item) + ' · ' + statusText[item.status]">
        <div class="summary">
          <strong>{{ item.reverse ? item.localPort : item.remotePort }}</strong>
          <span class="route" :title="route(item)">{{ route(item) }}</span>
          <span v-if="item.status !== 'running'" class="state">{{ statusText[item.status] }}</span>
        </div>
        <button v-if="web(item)" class="address" title="在浏览器中打开" @click="browse(item)">{{ address(item) }}</button>
        <span v-else class="address">{{ address(item) }}</span>
      </div>
      <div class="tools">
        <button v-if="web(item)" class="icon browse" aria-label="在浏览器中打开" title="在浏览器中打开" @click="browse(item)"><Icon name="globe"/></button>
        <button class="icon copy" :disabled="item.status !== 'running' || !listener(item)" :title="copied === item.id ? '已复制' : '复制地址'" aria-label="复制地址" @click="copy(item)"><Icon :name="copied === item.id ? 'check' : 'copy'"/></button>
        <button v-if="item.status === 'failed'" type="button" :disabled="busy || loadingSSH || !!reviewing" @click="restore(item)">重试</button>
        <button class="icon stop" :disabled="busy" :title="item.status === 'failed' ? '移除' : '停止转发'" :aria-label="item.status === 'failed' ? '移除' : '停止转发'" @click="change('stop', {id:item.id})"><Icon name="close"/></button>
      </div>
      <p class="problem" v-if="item.error" role="alert">{{ item.error }}</p>
      <p class="traffic" v-else-if="item.reverse && item.status === 'running'">
        {{ item.traffic === 'reply' ? '已收到服务响应' : item.traffic === 'connected' ? '已连接服务，等待响应' : '已监听，等待远程访问' }} · 本机 127.0.0.1:{{ item.localPort }}
      </p>
    </article>
  </section>`,
}
