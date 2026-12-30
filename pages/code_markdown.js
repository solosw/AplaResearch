const styles = document.createElement('style')
styles.textContent = `
  body { --rule: var(--vscode-panel-border, rgba(128,128,128,.32));
    --panel: var(--vscode-textCodeBlock-background, rgba(128,128,128,.10)); }
  body.vscode-dark, body.vscode-high-contrast { color-scheme: dark; }
  article { max-width: 860px; margin: auto; padding: 1.2rem clamp(.9rem,5vw,2.4rem) 4rem;
    font-size: calc(15rem / 14); line-height: 1.7; overflow-wrap: anywhere; }
  article > :first-child { margin-top: 0; }
  h1,h2,h3,h4,h5,h6 { margin: 1.4em 0 .5em; line-height: 1.3; font-weight: max(600, var(--vscode-font-weight)); }
  h1,h2 { padding-bottom: .25em; border-bottom: 1px solid var(--rule); }
  p,pre,ol,ul,blockquote,table { margin: .75em 0; }
  ul,ol { padding-left: 1.65em; }
  li ul,li ol { margin: 0; }
  input[type=checkbox] { vertical-align: middle; margin: 0 .4em 0 0; }
  .link { cursor: pointer; color: var(--vscode-textLink-foreground, var(--vscode-editor-foreground)); text-decoration: underline; text-underline-offset: .15em; }
  .link:hover { color: var(--vscode-textLink-activeForeground, var(--vscode-textLink-foreground)); }
  .link:focus-visible { outline: 1px solid currentColor; outline-offset: 2px; }
  article :is(h1,h2,h3,h4,h5,h6) { scroll-margin-top: 1rem; }
  .notice { position: fixed; bottom: .6rem; left: .6rem; right: .6rem; padding: .5rem .8rem; overflow-wrap: anywhere;
    color: var(--vscode-errorForeground, currentColor); background: var(--vscode-editor-background, Canvas); border: 1px solid var(--rule); }
  .image { font-style: italic; opacity: .8; }
  hr { border: 0; border-top: 2px solid var(--rule); margin: 1.6em 0; }
  blockquote { padding: .25em 1em; border-left: 3px solid var(--vscode-textBlockQuote-border, var(--rule));
    background: var(--vscode-textBlockQuote-background, var(--panel)); }
  blockquote > :first-child { margin-top: .25em; }
  blockquote > :last-child { margin-bottom: .25em; }
  code { padding: .1em .3em; background: var(--panel); border-radius: 4px;
    font-size: .92em; line-height: 1.55; }
  pre { overflow: auto; background: var(--panel); padding: .85em 1em; border-radius: 6px; tab-size: 4; }
  pre code { padding: 0; background: none; }
  table { display: block; overflow-x: auto; border-collapse: collapse; }
  article :is(pre,table)::-webkit-scrollbar { width: 12px; height: 12px }
  article :is(pre,table)::-webkit-scrollbar-track { background: color-mix(in srgb, currentColor 6%, transparent) }
  article :is(pre,table)::-webkit-scrollbar-thumb { background: var(--vscode-scrollbarSlider-background, color-mix(in srgb, currentColor 42%, transparent)); border: 2px solid transparent; background-clip: padding-box; border-radius: 6px; min-width: 24px }
  article :is(pre,table)::-webkit-scrollbar-thumb:hover { background-color: var(--vscode-scrollbarSlider-hoverBackground, color-mix(in srgb, currentColor 62%, transparent)) }
  th,td { border: 1px solid var(--rule); padding: .35em .8em; }
  th,tbody tr:nth-child(even) { background: var(--panel); }
`
document.head.append(styles)

export default {
  template: '<article ref="article"></article><div class="notice" v-if="error" role="alert">{{error}}</div>',
  data: () => ({ error: '', opening: false }),
  methods: {
    jump(anchor) {
      this.error = ''
      if (!anchor) { window.scrollTo(0, 0); return }
      const target = this.headings.get(anchor) || this.headings.get(anchor.toLowerCase())
      if (!target) { this.error = '找不到章节 #' + anchor; return }
      target.scrollIntoView({block: 'start'})
      target.focus({preventScroll: true})
    },
    async follow(link) {
      if (this.opening) return
      this.error = ''
      if (link.hasAttribute('data-anchor')) { this.jump(link.dataset.anchor); return }
      this.opening = true
      try { await apla.call('markdown.open', {index: Number(link.dataset.jump)}) }
      catch (e) { this.error = e.message }
      finally { this.opening = false }
    },
  },
  async mounted() {
    // The template is static. Markdown is never compiled as a Vue expression.
    const {html: markup, anchor} = await apla.call('markdown.preview')
    const fragment = document.createElement('template')
    fragment.innerHTML = markup
    // Only formatting and host-issued link indices enter the live document.
    // Keep all navigation and resource-loading attributes out of the DOM.
    const tags = new Set('h1 h2 h3 h4 h5 h6 p strong em del br hr span pre code blockquote ol ul li table thead tbody tr th td input'.split(' '))
    for (const el of fragment.content.querySelectorAll('*')) {
      if (!tags.has(el.localName)) {
        el.remove()
        continue
      }
      const cls = el.className
      const title = el.title
      const jump = el.dataset.jump
      const localAnchor = el.dataset.anchor
      const start = el.getAttribute('start')
      const checked = el.hasAttribute('checked')
      const align = el.style.textAlign
      for (const attr of Array.from(el.attributes)) el.removeAttribute(attr.name)
      if (el.localName === 'span' && cls === 'image') el.className = cls
      if (el.localName === 'span' && (localAnchor !== undefined || /^[1-9]\d*$/.test(jump))) {
        el.className = 'link'
        el.title = title
        el.setAttribute('role', 'link')
        el.tabIndex = 0
        if (localAnchor !== undefined) el.dataset.anchor = localAnchor
        else el.dataset.jump = jump
        el.onclick = () => this.follow(el)
        el.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); this.follow(el) } }
      }
      if (el.localName === 'ol' && start) el.start = Number(start)
      if (el.localName === 'td' || el.localName === 'th') el.style.textAlign = align
      if (el.localName === 'input') {
        el.type = 'checkbox'
        el.disabled = true
        el.checked = checked
      }
    }
    for (const block of fragment.content.querySelectorAll('pre, table')) block.tabIndex = 0
    this.headings = new Map()
    const counts = new Map()
    for (const heading of fragment.content.querySelectorAll('h1,h2,h3,h4,h5,h6')) {
      const label = heading.textContent.trim()
      const base = label.toLowerCase().replace(/[^\p{L}\p{M}\p{N}\s_-]/gu, '').replace(/\s/g, '-')
      let index = counts.get(base) || 0
      let slug = index ? base + '-' + index : base
      while (this.headings.has(slug)) slug = base + '-' + (++index)
      counts.set(base, index + 1)
      this.headings.set(slug, heading)
      if (!this.headings.has(label)) this.headings.set(label, heading)
      heading.tabIndex = -1
    }
    this.$refs.article.replaceChildren(fragment.content)
    if (anchor) this.jump(anchor)
  },
}
