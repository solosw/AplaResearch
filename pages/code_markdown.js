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
  .link { color: var(--vscode-textLink-foreground, var(--vscode-editor-foreground)); text-decoration: underline; }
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
  th,td { border: 1px solid var(--rule); padding: .35em .8em; }
  th,tbody tr:nth-child(even) { background: var(--panel); }
`
document.head.append(styles)

export default {
  template: '<article ref="article"></article>',
  async mounted() {
    // The template is static. Markdown is never compiled as a Vue expression.
    const markup = await apla.call('markdown.preview')
    const fragment = document.createElement('template')
    fragment.innerHTML = markup
    // Only passive formatting may enter the live document. A template's
    // contents are inert while we check the tags and remove attributes.
    const tags = new Set('h1 h2 h3 h4 h5 h6 p strong em del br hr span pre code blockquote ol ul li table thead tbody tr th td input'.split(' '))
    for (const el of fragment.content.querySelectorAll('*')) {
      if (!tags.has(el.localName)) {
        el.remove()
        continue
      }
      const cls = el.className
      const start = el.getAttribute('start')
      const checked = el.hasAttribute('checked')
      const align = el.style.textAlign
      for (const attr of Array.from(el.attributes)) el.removeAttribute(attr.name)
      if (el.localName === 'span' && (cls === 'link' || cls === 'image')) el.className = cls
      if (el.localName === 'ol' && start) el.start = Number(start)
      if (el.localName === 'td' || el.localName === 'th') el.style.textAlign = align
      if (el.localName === 'input') {
        el.type = 'checkbox'
        el.disabled = true
        el.checked = checked
      }
    }
    this.$refs.article.replaceChildren(fragment.content)
  },
}
