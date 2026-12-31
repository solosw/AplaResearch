const style = document.createElement('style')
style.textContent = `
  html, body, #app { height:100%; overflow:hidden }
  .browser {
    --base:var(--vscode-editor-background,#fff);
    --bar:var(--vscode-sideBar-background,var(--base));
    --line:var(--vscode-panel-border,#8884);
    --muted:var(--vscode-descriptionForeground,inherit);
    --focus:var(--vscode-focusBorder,#4086dc);
    --hover:var(--vscode-toolbar-hoverBackground,#8882);
    --warn:var(--vscode-editorWarning-foreground,#ba7710);
    --danger:var(--vscode-errorForeground,#d34e46);
    position:relative; display:flex; flex-direction:column; height:100%;
    font-size:.93rem; background:var(--base); color:var(--vscode-foreground,inherit)
  }
  .browser * { box-sizing:border-box }
  .browser button {
    display:inline-flex; align-items:center; justify-content:center; gap:5px; flex:none;
    height:28px; border:1px solid transparent; border-radius:5px; background:none; color:inherit;
    cursor:pointer; padding:0 8px; white-space:nowrap
  }
  .browser button:hover:not(:disabled), .browser button[aria-expanded=true] { background:var(--hover) }
  .browser button:disabled { opacity:.44; cursor:default }
  .browser button:focus-visible, .browser .address:focus-within, .browser .config:focus { outline:1px solid var(--focus); outline-offset:1px }
  .browser svg { width:16px; height:16px; fill:none; stroke:currentColor; stroke-width:1.7; stroke-linecap:round; stroke-linejoin:round }
  .browser .icon { width:28px; padding:0 }
  .browser .toolbar, .browser .footer, .browser .row, .browser .address { display:flex; align-items:center; gap:4px }
  .browser .toolbar, .browser .footer { flex:none; background:var(--bar); padding:6px 8px; border-bottom:1px solid var(--line) }
  .browser .address { flex:1; min-width:0; border:1px solid var(--line); border-radius:7px; background:var(--vscode-input-background,var(--base)); color:var(--vscode-input-foreground,inherit); padding:0 2px 0 9px; margin:0 3px }
  .browser .address svg { flex:none; opacity:.75 }
  .browser .address input { flex:1; min-width:0; padding:3px; outline:0; border:0; background:none; color:inherit }
  .browser .dot { width:7px; height:7px; border-radius:50%; background:currentColor; opacity:.55 }
  .browser [data-mode=read] .dot { background:var(--focus); opacity:1 }
  .browser [data-mode=control] .dot { background:var(--warn); opacity:1 }
  .browser .revoke { color:var(--danger); border-color:currentColor }
  .browser .primary { background:var(--vscode-button-background,#1764b3); color:var(--vscode-button-foreground,#fff) }
  .browser .primary:hover:not(:disabled) { background:var(--vscode-button-hoverBackground,#175aa1) }
  .browser .viewport { flex:1; min-height:0; position:relative; display:grid; place-items:center; overflow:hidden }
  .browser .frame { position:absolute; inset:0; margin:auto; max-width:100%; max-height:100%; user-select:none; -webkit-user-drag:none }
  .browser .placeholder { position:absolute; pointer-events:none; color:var(--muted); background:var(--bar); border:1px solid var(--line); border-radius:8px; padding:8px 14px }
  .browser .capture { position:absolute; width:1px; height:1px; resize:none; padding:0; border:0; opacity:0; pointer-events:none }
  .browser .state { max-width:min(100%,32rem); max-height:100%; overflow:auto; text-align:center; padding:14px; overflow-wrap:anywhere }
  .browser .state svg { width:34px; height:34px; stroke-width:1.2; color:var(--focus); margin-bottom:6px }
  .browser .state strong { display:block; font-size:1.05rem }
  .browser p { margin:7px 0 12px; color:var(--muted) }
  .browser progress { display:block; height:5px; width:min(200px,90%); margin:14px auto; accent-color:var(--focus) }
  .browser .footer { padding:2px 9px; gap:9px; border:0; border-top:1px solid var(--line); font-size:.83rem; color:var(--muted) }
  .browser .ellipsis { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; min-width:0; flex:1 }
  .browser .notice { display:flex; align-items:center; gap:4px; padding:3px 7px; color:var(--danger); border-bottom:1px solid var(--line) }
  .browser .failed { color:var(--danger) }
  .browser .panel {
    position:absolute; z-index:2; right:6px; top:46px; width:min(340px,calc(100% - 12px));
    max-height:calc(100% - 52px); overflow:auto; padding:14px; background:var(--vscode-editorWidget-background,var(--base));
    border:1px solid var(--line); border-radius:9px; box-shadow:0 5px 18px #0003; overflow-wrap:anywhere
  }
  .browser .choices { margin:10px 0; border-radius:6px; background:var(--base); border:1px solid var(--line); padding:3px }
  .browser .choices button { flex:1; padding:0 4px }
  .browser .choices button[aria-pressed=true] { background:var(--hover); border-color:var(--focus); font-weight:600 }
  .browser .warning { padding:9px; border-left:3px solid var(--warn); background:var(--base); margin-bottom:10px }
  .browser .warning .row { margin-top:8px; justify-content:flex-end }
  .browser .config { display:block; width:100%; height:7.5em; margin-top:6px; resize:vertical; color:inherit; background:var(--base); border:1px solid var(--line); border-radius:4px; font: .84rem/1.4 var(--vscode-editor-font-family,monospace); padding:7px }
  .browser .panel small { display:block; color:var(--muted); margin-top:7px }
  @media (max-width:480px) {
    .browser .wide { display:none }
    .browser .toolbar { padding-inline:3px; gap:0 }
    .browser .address { padding-left:3px }
    .browser .toolbar button:not(.icon) { padding:0 5px }
  }
`
document.head.append(style)

const modes = { off:'关闭', read:'只读', control:'控制' }
const keys = new Set(['Enter','Escape','Backspace','Tab','ArrowUp','ArrowDown','ArrowLeft','ArrowRight','Home','End','Delete','PageUp','PageDown'])
const clamp = (n, min, max) => Math.max(min, Math.min(max, Math.round(n)))
const call = (method, params) => apla.call('browser.' + method, params)

// Keep the host's close hook registered if the explicit close loses its reply.
async function closeSession(session, release) {
  if (!session) return
  try {
    await call('close', { session })
    await release?.()
  } catch { /* The host also closes outstanding leases on page destruction. */ }
}

export default {
  data: () => ({
    native: apla.native === true, keyboard:'',
    session:'', config:'', mode:'off', modes, panel:false, confirmControl:false, changing:false,
    status:'正在启动…', failure:'', notice:'', canceled:false, frame:'', title:'', url:'', draft:'', editing:false,
    generation:0, revision:0, retries:0, polling:false, visible:false, disposed:false, composing:false,
  }),
  mounted() {
    this.onHide = event => { if (!event.persisted) this.dispose() }
    window.addEventListener('pagehide', this.onHide)
    document.addEventListener('visibilitychange', this.schedule)
    if (this.native) {
      this.visible = true // Native panels receive visibilitychange directly from the host.
    } else {
      this.observer = new IntersectionObserver(([entry]) => {
        this.visible = entry.isIntersecting && entry.intersectionRect.width > 0 && entry.intersectionRect.height > 0
        this.schedule()
      })
      this.observer.observe(this.$refs.view)
    }
    this.start()
  },
  beforeUnmount() { this.dispose() },
  methods: {
    dispose() {
      if (this.disposed) return
      this.disposed = true
      this.observer?.disconnect()
      document.removeEventListener('visibilitychange', this.schedule)
      window.removeEventListener('pagehide', this.onHide)
      this.stop()
    },
    stop() {
      this.generation++
      clearTimeout(this.timer)
      clearTimeout(this.imeTimer)
      this.pending = []
      this.composing = false
      this.panel = this.confirmControl = this.changing = false
      this.canceled = true
      closeSession(this.session, this.release)
      this.release = null
      this.session = this.frame = this.keyboard = this.config = this.notice = this.failure = ''
      this.mode = 'off'
    },
    async start() {
      this.stop()
      const generation = this.generation
      this.retries = 0
      this.canceled = this.editing = false
      this.url = this.draft = this.title = ''
      this.status = '正在启动浏览器…'
      try {
        const {session, command, binding} = await call('start', {})
        if (!session) throw new Error('未取得浏览器会话')
        if (generation !== this.generation) return closeSession(session)
        let release
        try {
          release = await apla.keepAlive('browser.ping', {session}, 'browser.close')
        } catch (error) {
          closeSession(session)
          throw error
        }
        if (generation !== this.generation) return closeSession(session, release)
        this.release = release
        this.session = session
        this.config = JSON.stringify({name:'apla-browser', command, args:['--mcp', binding]}, null, 2)
        this.schedule()
      } catch (error) {
        if (generation === this.generation) this.failure = error.message
      }
    },
    schedule() {
      clearTimeout(this.timer)
      if (this.session && !this.polling && !this.failure && this.visible && !document.hidden) {
        this.timer = setTimeout(this.poll, 0)
      }
    },
    async poll() {
      if (this.polling || !this.session || !this.visible || document.hidden || this.failure) return
      const {session, generation, revision} = this
      const width = clamp(this.native ? window.innerWidth : this.$refs.view.clientWidth, 320, 1440)
      const height = clamp(this.native ? window.innerHeight - 104 : this.$refs.view.clientHeight, 200, 1000)
      this.polling = true
      const began = Date.now()
      try {
        const result = await call('poll', {session, width, height})
        if (generation !== this.generation) return
        if (result.frame) this.retries = 0
        this.status = result.status || ''
        if (!this.changing && revision === this.revision && Object.prototype.hasOwnProperty.call(modes, result.mode)) this.mode = result.mode
        if (result.error) {
          this.failure = result.error
          return
        }
        if (result.frame) {
          this.frame = 'data:image/jpeg;base64,' + result.frame
          this.frameWidth = width
          this.frameHeight = height
        }
        if (result.title != null) this.title = result.title
        if (result.url != null) {
          this.url = result.url === 'about:blank' ? '' : result.url
          if (!this.editing) this.draft = this.url
        }
      } catch (error) {
        if (generation !== this.generation) return
        if (++this.retries > 3) this.failure = error.message
        else this.status = '正在重新连接原页面…'
      } finally {
        this.polling = false
        if (generation !== this.generation) this.schedule()
        else if (this.visible && !document.hidden && !this.failure) {
          const delay = this.retries ? 250 * 2 ** (this.retries - 1) : Math.max(0, 250 - (Date.now() - began))
          this.timer = setTimeout(this.poll, delay)
        }
      }
    },
    async access(mode) {
      if (!this.session || this.changing) return
      const {session, generation} = this
      this.confirmControl = false
      this.changing = true
      this.revision++
      this.notice = ''
      try {
        const result = await call('action', {session, action:'access', mode})
        if (!result?.ok) throw new Error('授权状态未确认')
        if (generation === this.generation) this.mode = mode
      } catch (error) {
        if (generation === this.generation) this.notice = '权限更改失败 · ' + error.message
      } finally {
        if (generation === this.generation) {
          this.changing = false
          this.revision++
        }
      }
    },
    // Serialize human input. Fold trackpad bursts while a previous action is in flight.
    async send(action, params = {}) {
      if (!this.session || !this.frame || this.failure) return
      const queue = this.pending
      const last = queue[queue.length-1]
      if (action === 'scroll' && last?.action === action) {
        params.dx += last.dx
        params.dy += last.dy
        queue.pop()
      }
      queue.push({action, ...params})
      if (this.sending === queue) return
      this.sending = queue
      try {
        while (queue === this.pending && queue.length) {
          const result = await call('action', {session:this.session, ...queue.shift()})
          if (!result?.ok) throw new Error('操作未确认')
        }
      } catch (error) {
        queue.length = 0
        if (queue === this.pending) this.notice = error.message
      } finally {
        if (this.sending === queue) this.sending = null
      }
    },
    navigate() {
      let url = this.draft.trim()
      if (!url) return
      if (/^(localhost|127\.0\.0\.1|\[::1\])([:/?#]|$)/i.test(url)) url = 'http://' + url
      else if (!/^[a-z][\w+.-]*:\/\//i.test(url)) url = 'https://' + url
      try {
        const dest = new URL(url)
        if (!['http:', 'https:'].includes(dest.protocol) || dest.username || dest.password) throw new Error()
        this.notice = ''
        this.editing = false
        if (!this.native) this.$refs.address.blur()
        this.send('navigate', {url:dest.href})
      } catch {
        this.notice = '请输入有效的 HTTP 或 HTTPS 地址，地址中不能包含账号和密码。'
      }
    },
    pointer(event) {
      if (this.native) {
        const {normalizedX, normalizedY} = event
        if (!Number.isFinite(normalizedX) || !Number.isFinite(normalizedY)) return
        this.send('click', {
          x:clamp(normalizedX * this.frameWidth, 0, this.frameWidth - 1),
          y:clamp(normalizedY * this.frameHeight, 0, this.frameHeight - 1),
        })
        return
      }
      const image = event.currentTarget
      const rect = image.getBoundingClientRect()
      if (!rect.width || !rect.height || !image.naturalWidth || !image.naturalHeight) return
      const sx = image.naturalWidth / rect.width, sy = image.naturalHeight / rect.height
      const x = clamp((event.clientX - rect.left) * sx, 0, image.naturalWidth - 1)
      const y = clamp((event.clientY - rect.top) * sy, 0, image.naturalHeight - 1)
      if (event.type === 'wheel') {
        const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? rect.height : 1
        const dx = Math.round(event.deltaX * unit * sx), dy = Math.round(event.deltaY * unit * sy)
        if (dx || dy) this.send('scroll', {x, y, dx, dy})
        return
      }
      const input = this.$refs.capture
      input.style.left = (image.offsetLeft + x / sx) + 'px'
      input.style.top = (image.offsetTop + y / sy) + 'px'
      input.focus({preventScroll:true})
      this.send('click', {x, y})
    },
    key(event) {
      if (this.composing || event.isComposing || event.keyCode === 229) return
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'l') {
        event.preventDefault()
        this.$refs.address.focus()
        return
      }
      if (!keys.has(event.key) || event.metaKey || event.ctrlKey || event.altKey) return
      event.preventDefault()
      this.insert()
      this.send('key', {key:event.key})
    },
    insert() {
      if (this.native) {
        if (this.keyboard) this.send('insert', {text:this.keyboard})
        this.keyboard = ''
        return
      }
      const input = this.$refs.capture
      if (this.composing || !input?.value) return
      const text = input.value
      input.value = ''
      this.send('insert', {text})
    },
    commit() {
      this.composing = false
      // WebKit and Chromium may deliver the final input on different sides of compositionend.
      clearTimeout(this.imeTimer)
      this.imeTimer = setTimeout(this.insert, 0)
    },
  },
  template: `
    <main class="browser" @keydown.esc="panel = false; confirmControl = false">
      <header class="toolbar" aria-label="浏览器导航">
        <button class="icon" title="后退" aria-label="后退" :disabled="!frame || !!failure" @click="send('back')">
          <svg viewBox="0 0 24 24"><path d="M10 5l-7 7 7 7M3 12h17"/></svg>
        </button>
        <button class="icon" title="前进" aria-label="前进" :disabled="!frame || !!failure" @click="send('forward')">
          <svg viewBox="0 0 24 24"><path d="M14 5l7 7-7 7M21 12H4"/></svg>
        </button>
        <button class="icon" title="重新加载" aria-label="重新加载" :disabled="!frame || !!failure" @click="send('reload')">
          <svg viewBox="0 0 24 24"><path d="M20 10a8 8 0 1 0-1.2 6M20 4v6h-6"/></svg>
        </button>
        <form class="address" @submit.prevent="navigate">
          <svg class="wide" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/></svg>
          <input ref="address" v-model="draft" placeholder="输入网址" aria-label="网址" spellcheck="false" autocomplete="off" autocapitalize="off" inputmode="url"
            :disabled="!frame || !!failure" :title="url" @focus="editing = true; panel = false; !native && $event.target.select()"
            @input="editing = true" @blur="editing = false" @keydown.enter="native && ($event.preventDefault(), navigate())" @keydown.esc="draft = url; editing = false; !native && $event.target.blur()">
          <button class="icon" :type="native ? 'button' : 'submit'" @click="native && navigate()" aria-label="前往" title="前往" :disabled="!frame || !!failure || !draft.trim()">
            <svg viewBox="0 0 24 24"><path d="M5 12h14m-6-6 6 6-6 6"/></svg>
          </button>
        </form>
        <button :disabled="!session" :aria-expanded="panel" :data-mode="mode" :title="'MCP 访问 · ' + modes[mode]"
          @click="panel = !panel; confirmControl = false">
          <span class="dot"></span>MCP <span class="wide">{{ modes[mode] }}</span>
        </button>
        <button v-if="mode !== 'off'" class="revoke" :disabled="changing" @click="access('off')" title="撤销当前标签的 MCP 权限">撤销</button>
      </header>
      <div class="notice" role="alert" v-if="notice">
        <span class="ellipsis" :title="notice">{{ notice }}</span>
        <button class="icon" aria-label="关闭提示" @click="notice = ''">×</button>
      </div>
      <section v-if="!native || !panel" class="viewport" ref="view" @pointerdown="panel = false; confirmControl = false">
        <div v-if="failure || canceled || !frame" class="state" role="status">
          <svg viewBox="0 0 24 24"><rect x="2" y="3.5" width="20" height="17" rx="3"/><path d="M2 9h20M6 6.25h.1m3 0h.1M8 15h8m-3-3 3 3-3 3"/></svg>
          <template v-if="failure || canceled">
            <strong>{{ failure ? '浏览器暂时不可用' : '已取消启动' }}</strong>
            <p :class="{failed:failure}">{{ failure || '重新启动将检查已安装的内核。' }}</p>
            <p v-if="mode !== 'off'">当前标签仍有 MCP 授权，请先撤销访问。</p>
            <button class="primary" :disabled="changing || mode !== 'off'" @click="start">重试</button>
            <button v-if="mode !== 'off'" :disabled="changing" @click="stop">结束会话</button>
          </template>
          <template v-else>
            <strong>正在准备浏览器</strong>
            <p>{{ status || '等待首帧…' }}</p>
            <progress aria-label="浏览器准备进度"></progress>
            <p>首次使用会自动下载专用内核。</p>
            <button @click="stop">取消</button>
          </template>
        </div>
        <template v-else>
          <img class="frame" :src="frame" :alt="title || '浏览器画面'" draggable="false"
            @click="pointer" @wheel.prevent="pointer" @contextmenu.prevent @error="failure = '无法显示浏览器画面'">
          <span v-if="!url && !title" class="placeholder">在上方输入网址，按回车访问</span>
          <textarea v-if="!native" class="capture" ref="capture" aria-label="网页键盘输入" tabindex="-1" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false"
            @keydown="key" @compositionstart="composing = true" @compositionend="commit" @input="insert"></textarea>
        </template>
      </section>
      <div v-if="native && frame && !failure && !panel" class="row">
        <input v-model="keyboard" style="flex:1" placeholder="在网页焦点处输入文字" @keydown.enter.prevent="insert">
        <button :disabled="!keyboard" @click="insert">输入</button>
        <button @click="send('key',{key:'Enter'})">回车</button>
        <button @click="send('key',{key:'PageUp'})">上翻</button>
        <button @click="send('key',{key:'PageDown'})">下翻</button>
      </div>
      <footer class="footer" v-if="frame && !failure">
        <span class="ellipsis" :title="title || url">{{ title || url || '新标签页' }}</span>
        <span v-if="changing">正在更改权限…</span>
        <span v-else-if="mode !== 'off'">AI {{ mode === 'control' ? '可操作' : '只读' }}</span>
        <span v-else class="wide">{{ status || '已连接' }}</span>
      </footer>
      <aside v-if="panel" class="panel" aria-label="MCP 访问设置">
        <div class="row">
          <strong class="ellipsis">当前标签的 MCP 访问</strong>
          <button class="icon" aria-label="关闭设置" @click="panel = false">×</button>
        </div>
        <div class="row choices" role="group" aria-label="访问权限">
          <button v-for="(label, value) in modes" :key="value" :aria-pressed="mode === value"
            :disabled="changing || (value !== 'off' && (!frame || !!failure))"
            @click="value === 'control' ? confirmControl = mode !== 'control' : access(value)">{{ label }}</button>
        </div>
        <div v-if="confirmControl" class="warning" role="alert">
          AI 可以读取网页、点击、输入和提交表单，可能使用已登录的账号执行操作。仅向可信的 Agent 开放。
          <div class="row">
            <button @click="confirmControl = false">取消</button>
            <button class="primary" :disabled="changing || !!failure" @click="access('control')">允许控制</button>
          </div>
        </div>
        <p v-else-if="mode === 'off'">已关闭。开启只读后，AI 可以读取网页内容和截图，其中可能包含隐私信息。</p>
        <p v-else-if="mode === 'read'">AI 可以读取网页内容和截图。点击「撤销」可关闭访问。</p>
        <p v-else>AI 可以操作网页并提交表单。点击「撤销」可关闭访问。</p>
        <label>stdio 配置
          <textarea class="config" readonly spellcheck="false" :value="config" @focus="!native && $event.target.select()"></textarea>
        </label>
        <small>在 AI 对话的 MCP 设置中填写 command 和 args。绑定仅用于本次会话，请勿公开分享。</small>
      </aside>
    </main>
  `,
}
