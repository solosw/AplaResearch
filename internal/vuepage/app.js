const endpoint = new URL('./call', import.meta.url)
const apla = Object.freeze({
  // A detached snapshot for standalone windows. Keys omit the CSS prefix
  // and can be passed directly to vuepage.NewTheme alongside kind.
  theme() {
    const kind = {
      'vscode-light': 'vs', 'vscode-dark': 'vs-dark',
      'vscode-high-contrast': 'hc-black', 'vscode-high-contrast-light': 'hc-light',
    }[document.body.dataset.vscodeThemeKind]
    const colors = Object.create(null)
    const rule = styles.sheet.cssRules[0].style
    for (const key of Array.from(rule)) {
      if (key.startsWith('--vscode-')) colors[key.slice(9)] = rule.getPropertyValue(key).trim()
    }
    return { kind, colors }
  },
  async call(method, params = {}) {
    const response = await fetch(endpoint, {
      method: 'POST', mode: 'same-origin', credentials: 'omit', redirect: 'error',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ method, params }),
    })
    const reply = await response.json()
    if (!response.ok || reply.error) throw new Error(reply.error || '插件调用失败')
    return reply.result
  },
})

function showError(error) {
  const message = document.getElementById('error')
  message.textContent = '插件页面错误：' + (error?.message || String(error))
  message.hidden = false
}

async function mount() {
  globalThis.apla = apla
  const { default: component } = await import('./page.js')
  if (!component || (typeof component.template !== 'string' && typeof component.render !== 'function')) {
    throw new Error('请默认导出带有 template 或 render 的 Vue 组件')
  }
  const app = Vue.createApp(component)
  app.config.errorHandler = showError
  app.config.globalProperties.apla = apla
  app.mount('#app')
}

// The initial style arrives in the HTML. Each subscription starts with the
// current snapshot so updates during load or a reconnect are never lost.
const styles = document.getElementById('workbench-theme')
const themes = new EventSource(new URL('./theme', import.meta.url))
// A closed plugin tab permanently retires its private loopback URL.
let disconnected = false
themes.onerror = () => {
  if (disconnected) themes.close()
  disconnected = true
}
themes.onmessage = ({ data }) => {
  disconnected = false
  const { kind, css } = JSON.parse(data)
  const body = document.body
  const previous = body.dataset.vscodeThemeKind
  if (kind === previous && styles.textContent === css) return
  styles.textContent = css
  body.classList.remove(previous)
  body.classList.add(kind)
  body.dataset.vscodeThemeKind = kind
  window.dispatchEvent(new CustomEvent('apla-theme-change', { detail: { kind } }))
}

mount().catch(showError)
