// Capture the private URL before an HTML application can change its route.
const base = location.href
async function post(route, data) {
  const response = await fetch(new URL(route, base), {
    method: 'POST', mode: 'same-origin', credentials: 'omit', redirect: 'error',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  })
  const reply = await response.json()
  if (!response.ok || reply.error) throw new Error(reply.error || '插件调用失败')
  return reply.result
}
const dragHandlers = new Set()
const region = document.querySelector('meta[name="apla-drag-region"]').content
const embedded = location.pathname.match(/\/embed-([A-Z2-7]+)$/)?.[1]
let dragTarget = null

function dispatchDrag(event) {
  let accepted = false
  for (const subscriber of [...dragHandlers]) {
    if (!dragHandlers.has(subscriber)) continue
    try {
      const result = subscriber.handler(event)
      if (result === true) accepted = true
      else if (result?.then) Promise.resolve(result).catch(showError)
    } catch (error) { showError(error) }
  }
  return accepted
}

function browserDrag(event) {
  if (!dragHandlers.size) return
  const dataTransfer = event.dataTransfer
  const types = Array.from(dataTransfer?.types || [])
  let phase = event.type === 'drop' ? 'drop' : event.type.slice(4)
  if (phase === 'enter' || phase === 'over') {
    // Browsers enter the new child before leaving the previous one.
    if (dragTarget && phase === 'enter') phase = 'over'
    dragTarget = event.target
  } else {
    if (phase === 'leave' && (!dragTarget || dragTarget !== event.target || document.contains(event.relatedTarget))) return
    if (phase === 'end') {
      if (!dragTarget) return
      phase = 'cancel'
    }
    dragTarget = null
  }
  const drag = { phase, region, source: 'browser', x: event.clientX, y: event.clientY, types, dataTransfer }
  if (phase === 'drop') drag.files = Array.from(dataTransfer?.files || [])
  const accepted = dispatchDrag(drag)
  if (phase === 'leave' || phase === 'cancel') return
  // Only synchronous acceptance can override a native edit or drop.
  if (accepted || types.includes('Files') || types.includes('text/uri-list')) event.preventDefault()
  if (accepted && dataTransfer && phase === 'over') dataTransfer.dropEffect = 'copy'
}
for (const name of ['dragenter', 'dragover', 'dragleave', 'dragend', 'drop']) {
  window.addEventListener(name, browserDrag, true)
}

const apla = Object.freeze({
  onDrag(handler) {
    if (typeof handler !== 'function') throw new TypeError('onDrag requires a function')
    const subscriber = { handler }
    dragHandlers.add(subscriber)
    if (embedded && dragHandlers.size === 1) subscribe()
    return () => {
      if (dragHandlers.delete(subscriber) && !dragHandlers.size) {
        dragTarget = null
        if (embedded) subscribe()
      }
    }
  },
  // A detached snapshot for standalone windows. Keys omit the CSS prefix
  // and can be passed directly to vuepage.NewTheme alongside kind.
  theme() {
    const kind = {
      'vscode-light': 'vs', 'vscode-dark': 'vs-dark',
      'vscode-high-contrast': 'hc-black', 'vscode-high-contrast-light': 'hc-light',
    }[styles.dataset.kind || document.body.dataset.vscodeThemeKind]
    const colors = Object.create(null)
    const rule = styles.sheet.cssRules[0].style
    for (const key of Array.from(rule)) {
      const value = rule.getPropertyValue(key).trim()
      if (key.startsWith('--vscode-') && value.startsWith('#')) colors[key.slice(9)] = value
    }
    const root = getComputedStyle(document.documentElement)
    const bold = root.fontWeight === '700', italic = root.fontStyle === 'italic'
    const font = {
      family: root.getPropertyValue('--apla-family').trim().replace(/^"|"$/g, ''),
      size: parseFloat(root.fontSize),
      style: bold ? (italic ? 'bold-italic' : 'bold') : (italic ? 'italic' : ''),
    }
    return { kind, colors, font }
  },
  call(method, params = {}) { return post('./call', { method, params }) },
  async keepAlive(method, params, close) {
    const id = await post('./lease', { method, params, close })
    return () => post('./lease', { release: id })
  },
})

function showError(error) {
  if (styles.dataset.kind) return console.error(error)
  const message = document.getElementById('error')
  message.textContent = '插件页面错误：' + (error?.message || String(error))
  message.hidden = false
}

// The initial style arrives in the HTML. Each subscription starts with the
// current snapshot so updates during load or a reconnect are never lost.
const styles = document.getElementById('workbench-theme')
let stream
function subscribe() {
  stream?.close()
  const route = embedded && dragHandlers.size ? './theme-' + embedded : './theme'
  const events = new EventSource(new URL(route, base))
  stream = events
  // A closed plugin tab permanently retires its private loopback URL.
  let disconnected = false
  events.onerror = () => {
    if (disconnected) events.close()
    disconnected = true
  }
  events.addEventListener('drag', ({ data }) => {
    if (stream === events) dispatchDrag(JSON.parse(data))
  })
  events.onmessage = ({ data }) => {
    if (stream !== events) return
    disconnected = false
    applyTheme(data)
  }
}
function applyTheme(data) {
  const { kind, css } = JSON.parse(data)
  if (kind === document.body?.dataset.vscodeThemeKind && styles.textContent === css) return
  styles.textContent = css
  if (styles.dataset.kind) styles.dataset.kind = kind
  if (!document.body) return
  setBodyKind(kind)
  window.dispatchEvent(new CustomEvent('apla-theme-change', { detail: { kind } }))
}
function setBodyKind(kind) {
  const body = document.body
  const previous = body.dataset.vscodeThemeKind
  if (previous) body.classList.remove(previous)
  body.classList.add(kind)
  body.dataset.vscodeThemeKind = kind
}

// A compiled application can call apla during parsing, before the body exists.
if (styles.dataset.kind) {
  document.addEventListener('readystatechange', () => setBodyKind(styles.dataset.kind), { once: true })
}
globalThis.apla = apla
subscribe()
