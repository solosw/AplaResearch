const style = document.createElement('style')
style.textContent = xtermCSS + `
  html, body, #app { height:100%; overflow:hidden }
  .panel { height:100%; display:flex; flex-direction:column; background:var(--vscode-terminal-background,var(--vscode-editor-background,#fff)) }
  .status { flex:none; display:flex; align-items:center; justify-content:center; gap:10px; font-size:calc(12rem / 14); padding:4px; overflow-wrap:anywhere }
  .status:empty { display:none }
  .status.error { color:var(--vscode-errorForeground,#c33) }
  .actions { position:fixed; z-index:20; width:max-content; max-width:100%; max-height:100%; box-sizing:border-box; overflow:auto; min-width:min(140px,100%); padding:4px; border:1px solid var(--vscode-menu-border,#8886); border-radius:6px; background:var(--vscode-menu-background,var(--vscode-editor-background,#fff)); color:var(--vscode-menu-foreground,inherit); box-shadow:0 3px 12px #0003 }
  .actions small { display:block; padding:4px 8px; overflow-wrap:anywhere; color:var(--vscode-descriptionForeground,inherit) }
  .actions button { display:block; width:100%; text-align:left }
  .panel button { font:inherit; background:none; color:inherit; border:0; border-radius:4px; padding:4px 8px; cursor:pointer; white-space:nowrap }
  .panel button:hover, .panel button:focus-visible { background:var(--vscode-menu-selectionBackground,#8882); color:var(--vscode-menu-selectionForeground,inherit) }
  .panel button:focus-visible { outline:1px solid var(--vscode-focusBorder,currentColor) }
  .screen { flex:1; min-height:0; margin:6px 4px 2px 10px }
`
document.head.append(style)

function terminalFont() {
  const root = getComputedStyle(document.documentElement)
  return {
    fontSize: parseFloat(root.getPropertyValue('--vscode-editor-font-size')) || 14,
    fontFamily: root.getPropertyValue('--vscode-editor-font-family').trim() || 'Menlo, Consolas, monospace',
    fontWeight: Number(root.getPropertyValue('--vscode-editor-font-weight')) || 400,
  }
}

function palette() {
  const {kind, colors} = apla.theme()
  const dark = kind === 'vs-dark' || kind === 'hc-black'
  const foreground = colors['terminal-foreground'] || colors['editor-foreground'] || (dark ? '#e0e0e0' : '#25272b')
  const theme = {
    foreground,
    background: colors['terminal-background'] || colors['editor-background'] || (dark ? '#1e1e1e' : '#ffffff'),
    cursor: colors['terminalCursor-foreground'] || colors['editorCursor-foreground'] || foreground,
    selectionBackground: colors['terminal-selectionBackground'] || colors['editor-selectionBackground'] || '#7899ce66',
  }
  for (const variant of ['', 'Bright']) {
    for (const color of ['Black','Red','Green','Yellow','Blue','Magenta','Cyan','White']) {
      const value = colors['terminal-ansi' + variant + color]
      if (value) theme[variant ? 'bright' + color : color.toLowerCase()] = value
    }
  }
  return theme
}

const call = (action, params) => apla.call('terminal.' + action, params)
const closeSession = session => call('close', {session}).catch(() => {})
const releaseLease = release => release?.().catch(() => {})
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))

export default {
  data: () => ({ name:'终端', host:'', menu:false, status:'正在启动…', error:false, running:false, starting:false }),
  mounted() {
    const term = new globalThis.Terminal({
      cols:80, rows:24, theme:palette(), cursorBlink:true, scrollback:5000,
      ...terminalFont(), lineHeight:1.15,
      disableStdin:true,
    })
    const fit = new globalThis.FitAddon.FitAddon()
    term.loadAddon(fit)
    term.open(this.$refs.screen)
    term.textarea.setAttribute('aria-label', '交互式终端，按 Shift+F10 打开终端操作')
    term.textarea.setAttribute('aria-keyshortcuts', 'Shift+F10')
    let session = '', release, disposed = false, resizeTimer, pending = '', writing = false
    const size = () => ({cols:term.cols, rows:term.rows})
    const announce = (message, error = false) => { this.status = message; this.error = error }
    // Serialize badge updates so late output cannot overwrite a restart.
    let badges = Promise.resolve()
    const badge = change => {
      badges = badges.then(() => call('badge', change)).catch(() => {})
    }
    const finish = (message, error = false) => {
      const id = session
      session = ''; pending = ''; this.running = false; this.menu = false
      term.options.disableStdin = true
      clearTimeout(resizeTimer)
      if (id) closeSession(id)
      releaseLease(release)
      release = undefined
      if (!disposed) badge({state:error ? 'failed' : 'done'})
      announce(message, error)
    }
    const poll = async id => {
      let after = 0, failures = 0
      while (session === id) {
        try {
          const result = await call('poll', {session:id, after})
          if (session !== id) return
          if (failures) announce('')
          failures = 0
          if (result.data) {
            const bytes = Uint8Array.from(atob(result.data), c => c.charCodeAt(0))
            let lines = 0
            for (const byte of bytes) if (byte === 10 && ++lines === 100) break
            if (lines) badge({increment:lines})
            await new Promise(resolve => term.write(bytes, resolve))
            if (session !== id) return
            after += bytes.length
          }
          if (result.done) {
            session = ''
            finish(result.status || '已退出', !!result.status)
            return
          }
        } catch (e) {
          if (session !== id) return
          // An idle or suspended view may outlive several failed HTTP requests.
          if (/终端已关闭|终端进程已断开/.test(e.message) || ++failures >= 180 && !release) return finish(e.message, true)
          announce('等待工作区连接…')
          await wait(2000)
        }
      }
    }
    const flush = async () => {
      if (writing || !session) return
      writing = true
      const id = session
      try {
        while (pending && session === id) {
          const chunk = pending.slice(0, 16384)
          pending = pending.slice(chunk.length)
          await call('input', {session:id, data:btoa(chunk)})
        }
      } catch (e) {
        // A lost acknowledgement must never replay keystrokes or pasted commands.
        if (session === id) { pending = ''; announce('输入中断 · ' + e.message, true) }
      } finally {
        writing = false
        if (pending) flush()
      }
    }
    const input = data => {
      if (!session) return
      pending += data
      flush()
    }
    term.onData(text => {
      const bytes = new TextEncoder().encode(text)
      for (let i = 0; i < bytes.length; i += 16384) input(String.fromCharCode(...bytes.subarray(i,i+16384)))
    })
    term.onBinary(input)
    const resize = () => {
      if (disposed || !this.$refs.screen.clientWidth || !this.$refs.screen.clientHeight) return
      fit.fit()
    }
    term.onResize(() => {
      clearTimeout(resizeTimer)
      const id = session
      if (id) resizeTimer = setTimeout(() => {
        if (session === id) call('resize', {session:id, ...size()}).catch(e => {
          if (session === id) announce(e.message, true)
        })
      }, 70)
    })
    term.attachCustomKeyEventHandler(event => {
      if (event.ctrlKey && event.shiftKey && event.code === 'KeyC' && term.hasSelection()) {
        if (event.type === 'keydown') document.execCommand('copy')
        return false
      }
      return true
    })
    const observer = new ResizeObserver(resize)
    observer.observe(this.$refs.screen)
    const theme = () => {
      term.options.theme = palette()
      Object.assign(term.options, terminalFont())
      resize()
    }
    document.fonts.addEventListener('loadingdone', resize)
    const dispose = event => {
      if (disposed || event?.persisted) return
      disposed = true
      clearTimeout(resizeTimer)
      observer.disconnect()
      document.fonts.removeEventListener('loadingdone', resize)
      window.removeEventListener('apla-theme-change', theme)
      window.removeEventListener('pagehide', dispose)
      finish('已关闭')
      term.dispose()
    }
    window.addEventListener('apla-theme-change', theme)
    window.addEventListener('pagehide', dispose)
    this.dispose = dispose
    this.showMenu = async event => {
      if (!this.running) return
      event.preventDefault()
      event.stopPropagation()
      this.menu = true
      await this.$nextTick()
      const menu = this.$refs.actions
      if (!menu) return
      const {width, height} = menu.getBoundingClientRect()
      menu.style.left = Math.min(event.clientX ?? 8, innerWidth - width) + 'px'
      menu.style.top = Math.min(event.clientY ?? 8, innerHeight - height) + 'px'
      this.$refs.clear.focus()
    }
    this.dismiss = () => { this.menu = false; term.focus() }
    this.clear = () => { term.clear(); this.dismiss() }
    this.stop = () => { finish('已关闭'); this.$nextTick(() => this.$refs.restart?.focus()) }
    this.start = async () => {
      if (session || this.starting || disposed) return
      this.starting = true
      badge({reset:true, state:'running'})
      announce('正在启动…')
      this.host = ''; this.name = '终端'
      term.reset(); term.clear(); resize()
      const initial = size()
      try {
        const result = await call('start', initial)
        if (disposed) return closeSession(result.session)
        const id = result.session
        session = id
        const stop = await apla.keepAlive?.('terminal.ping', {session:id}, 'terminal.close')
        if (session !== id) return releaseLease(stop)
        release = stop
        this.name = result.name; this.host = result.host || ''; this.running = true
        term.options.disableStdin = false
        if (term.cols !== initial.cols || term.rows !== initial.rows) await call('resize', {session, ...size()})
        if (!session) return
        announce(''); term.focus(); poll(session)
      } catch (e) { if (!disposed) finish(e.message, true) }
      finally { this.starting = false }
    }
    this.start()
  },
  beforeUnmount() { this.dispose?.() },
  template: `<section class="panel">
    <div ref="screen" class="screen" aria-label="交互式终端" aria-haspopup="menu"
         @contextmenu.capture="showMenu($event)" @keydown.shift.f10.capture="showMenu($event)" @pointerdown="menu = false"></div>
    <div v-if="menu" ref="actions" class="actions" role="menu" aria-label="终端操作"
         @mousedown.prevent @keydown.esc.prevent="dismiss()" @focusout="menu = $event.currentTarget.contains($event.relatedTarget)"
         @keydown.up.prevent="$refs.clear.focus()" @keydown.down.prevent="$refs.stop.focus()">
      <small role="presentation">{{ name }}{{ host ? ' · ' + host : '' }}</small>
      <button role="menuitem" ref="clear" title="清除屏幕和滚动历史" @click="clear()">清屏</button>
      <button role="menuitem" ref="stop" title="终止当前 shell" @click="stop()">结束</button>
    </div>
    <div class="status" :class="{error}"><span v-if="status" role="status">{{ status }}</span><button v-if="!running && !starting" ref="restart" @click="start()">新建终端</button></div>
  </section>`,
}
