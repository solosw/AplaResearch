// Reopening the same mounted page keeps its instance. A fresh document
// (including a duplicate browser tab) gets an independent event stream.
const instance = Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, '0')).join('')
const style = document.createElement('style')
style.textContent = css
if (apla.native) {
  style.textContent += `
    header .placement { min-height: 22px; font-size: inherit; font-weight: inherit }
    .menu.placement-options { top: 32px; bottom: auto; left: 0; width: min(190px,100%) }
    .bar .model { max-width: 52%; justify-content: flex-start }
    .dialog.gateway[open] { display: flex; height: calc(100vh - 16px); overflow: hidden }
    .gateway-body { flex: 1 }
    .permission .request-body { max-height: calc(100vh - 136px) }
    .choosing .choices { max-height: min(340px,calc(100vh - 260px)) }
    @media (max-height: 400px) {
      .menu.session-options.choosing { position: absolute; inset: auto; bottom: 4px; left: 0; margin: 0; max-height: calc(100vh - 22px) }
      .choosing .choices { max-height: calc(100vh - 116px) }
      .permission .request-body { max-height: calc(100vh - 104px) }
    }
    .record-row.expanded { display: block }
    .record-row.expanded .menu.record-menu { position: static; width: 100%; max-height: none; overflow: visible }
    .record-row.expanded .record { width: 100% }
  `
}
document.head.append(style)

function syncPalette() {
  const colors = apla.theme?.()?.colors
  document.documentElement.toggleAttribute('data-default-palette',
    colors?.['sideBar-background'] === '#f0efed' && colors?.['editor-background'] === '#ffffff' &&
    !Object.keys(colors).some(key => key.startsWith('chat-')))
}
syncPalette()
window.addEventListener('apla-theme-change', syncPalette)

let releaseWorker
async function stopHeartbeat() {
  const release = releaseWorker
  releaseWorker = null
  try { await release?.() } catch { /* Bridge already closed. */ }
}
const record = /^acp-workbench-chat-([a-f0-9]{32})$/.exec(windowID)?.[1] || ''
// The bridge allocates a fresh URL per document. Only remember its opaque
// conversation ID on reload, never message text or drafts.
function currentRecord(id) {
  try {
    const key = 'acp:' + location.pathname
    if (id === undefined) return sessionStorage.getItem(key)
    if (id) sessionStorage.setItem(key, id)
    else sessionStorage.removeItem(key)
  } catch { /* Private views may disable session storage. */ }
}
const icons = {
  history: 'M3 12a9 9 0 1 1 3 6.7M3 5v7h6M12 7v5l4 2',
  panel: 'M5 4h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V6q0-2 2-2 M15 4v16',
  window: 'M13 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8 M16 3h5v5 M21 3l-10 10',
  plus: 'M5 12h14 M12 5v14', close: 'M6 6l12 12 M6 18L18 6',
  send: 'M12 19V5 M5 12l7-7 7 7', stop: 'M7 7h10v10H7z',
  down: 'M6 9l6 6 6-6',
  team: 'M3 4h5v5H3z M16 3h5v5h-5z M16 16h5v5h-5z M5.5 9v9.5H16 M8 6h8',
  agent: 'M5 7h14q2 0 2 2v9q0 2-2 2H5q-2 0-2-2V9q0-2 2-2 M12 7V3H9 M8 12v3 M16 12v3 M1 12v3 M23 12v3',
  tune: 'M3 6h4m4 0h10M3 12h10m4 0h4M3 18h5m4 0h9M8 4v4m8 2v4m-6 2v4',
  folder: 'M3 5h7l2 2h9v12H3z',
  tool: 'M3 4h18v16H3z M7 9l3 3-3 3 M13 15h4',
  check: 'M5 12l4 4L19 6',
  copy: 'M8 8h12v13H8z M4 16V4h12',
  more: 'M5 12h.2m6.8 0h.2m6.8 0h.2',
  pin: 'M9 4h6l-1 7 4 4H6l4-4zM12 15v6',
  fork: 'M6 4v12a3 3 0 1 0 2 0M6 13c8 0 11-2 11-9m-4 4 4-4 4 4',
  archive: 'M3 4h18v4H3zM5 8v12h14V8m-9 5h4',
  edit: 'M4 20l4-1L21 6l-3-3L5 16zM14 7l3 3',
  trash: 'M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
  back: 'M14 5l-7 7 7 7',
  connect: 'M6 9h12v3a6 6 0 0 1-12 0zM9 4v5m6-5v5m-3 9v3',
  slash: 'M16 3 8 21',
  changes: 'M4 4h16v16H4zM12 4v16M6 11h4M8 9v4M14 11h4',
  skill: 'M10 3l2.5 6.5L19 12l-6.5 2.5L10 21l-2.5-6.5L1 12l6.5-2.5z M19 2v6m-3-3h6',
  refresh: 'M20 10a8 8 0 1 0-1.5 7M20 4v6h-6',
}
const Icon = {
  props: ['name'], data: () => ({ icons }),
  template: '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path :d="icons[name]"/></svg>',
}

const { h, ref, shallowRef, watch } = Vue
const { MarkdownIt, hljs } = markdownLib
const markdown = new MarkdownIt({ html: false, linkify: false, maxNesting: 24 })

// Match explicit HTTP(S) text only. Fuzzy domain matching steals paths like main.go.
markdown.linkify.set({fuzzyLink:false, fuzzyEmail:false})
function webURL(raw) {
  if (!/^https?:\/\/[^/?#]/i.test(raw) || /^https?:\/\/[^/?#]*@/i.test(raw) || /\s/.test(raw)) return ''
  try {
    if (/[\\\x00-\x1f\x7f-\x9f\u2028-\u202e\u2066-\u2069]/.test(decodeURIComponent(raw))) return ''
    const url = new URL(raw)
    return url.username || url.password ? '' : url.href
  } catch { return '' }
}

function markdownText(text) {
  if (!/https?:\/\//i.test(text)) return linkedText(text)
  const parts = []
  let at = 0
  for (const match of markdown.linkify.match(text) || []) {
    // linkify can stop before the credentials in https://user:pass@host.
    if (/[@:\\%]/.test(text.charAt(match.lastIndex))) continue
    const url = webURL(match.raw)
    if (!url) continue
    if (match.index > at) parts.push(linkedText(text.slice(at,match.index)))
    parts.push(h('button',{type:'button',class:'md-link',title:url},match.raw))
    at = match.lastIndex
    if (parts.length >= 128) break
  }
  if (!at) return linkedText(text)
  if (at < text.length) parts.push(linkedText(text.slice(at)))
  return parts
}

function jumpHeading(root, fragment) {
  let target
  try { target = decodeURIComponent(fragment.slice(1)).toLowerCase().replace(/\s+/g,'-') } catch { return false }
  const used = new Map()
  for (const heading of root.querySelectorAll('h1,h2,h3,h4,h5,h6')) {
    const base = heading.textContent.trim().toLowerCase().replace(/[^\p{L}\p{N}\p{M}\s_-]/gu,'').replace(/\s+/g,'-')
    let slug = base, n = used.get(base) || 0
    while (used.has(slug)) slug = base+'-'+(++n)
    used.set(base,n)
    used.set(slug,0)
    if (!slug || slug !== target) continue
    for (let p=heading.parentElement;p && p!==root;p=p.parentElement) if (p.tagName==='DETAILS') p.open=true
    heading.tabIndex = -1
    heading.focus({preventScroll:true})
    heading.scrollIntoView({block:'start'})
    return true
  }
  return false
}

// Preserve an empty userinfo marker so webURL rejects it before URL normalization.
const normalizeLink = markdown.normalizeLink
markdown.normalizeLink = url => /^https?:\/\/@/i.test(url) ? url : normalizeLink(url)
const validateLink = markdown.validateLink
markdown.validateLink = url => /^file:\/\/(?:localhost)?\//i.test(url) || validateLink(url)
// Only literal, line-delimited disclosures become elements. All other HTML stays text.
markdown.block.ruler.before('paragraph','disclosure',(state,start,end,silent) => {
  const line = i => state.src.slice(state.bMarks[i]+state.tShift[i],state.eMarks[i]).trim()
  if (state.level || !line(start).startsWith('<details>')) return false
  const first = line(start).slice(9).trim()
  const summary = /^<summary>(.*?)<\/summary>$/.exec(first || (start+1<end ? line(start+1) : ''))
  if (!summary) return false
  const body = start + (first ? 1 : 2)
  let last = body
  while (last < end && line(last) !== '</details>') last++
  if (last === end) {
    // Later chunks may close this disclosure. Keep its opening line in the
    // parser's tail, even if the body currently ends in a table or a fence.
    state.env.unclosedDetails ??= start
    return false
  }
  if (!silent) {
    const token = state.push('disclosure','details',0)
    token.info = summary[1]; token.map = [start,last+1]
    token.content = state.getLines(body,last,state.blkIndent,false)
    state.line = last+1
  }
  return true
})

// A pipe inside inline code is common in commands and type signatures. GFM
// expects it escaped. Only repair rows identified by the parser, never fences.
function answerTokens(lines, env) {
  const parse = () => markdown.parse(lines.join('\n'), Object.assign(env,{tableCellBudget:1024}))
  const tokens = parse()
  let repaired = false
  for (const token of tokens) {
    if (token.type !== 'tr_open') continue
    const i = token.map[0], row = lines[i]
    if (!row.includes('\x60')) continue
    lines[i] = row.replace(/(^|[^\\\x60])(\x60+)(?!\x60)(.*?[^\x60])\2(?!\x60)/g,
      (_, before, ticks, content) => before + ticks + content.replace(/\|/g, (pipe, at) => content[at-1] === '\\' ? pipe : '\\|') + ticks)
    if (row !== lines[i]) repaired = true
  }
  return repaired ? parse() : tokens
}

// Keep only the highlighter's text and token scopes. Neither Markdown nor
// highlighted code is interpreted as HTML or compiled as a Vue template.
function highlighted(text, language) {
  if (text.length > 32768 || !hljs.getLanguage(language)) return text
  const result = hljs.highlight(text, { language, ignoreIllegals: true })
  if (result.errorRaised || result.illegal) return text
  function span(node) {
    if (typeof node === 'string') return node
    const kind = node.scope?.split('.')[0]
    return h('span', { class: kind && 'hljs-' + kind }, node.children.map(span))
  }
  return result._emitter.rootNode.children.map(span)
}

function codeBlock(token, lines, cursor) {
  const language = token.info.trim().split(/\s+/,1)[0] || 'text'
  const [start,end] = token.map
  const close = token.markup && new RegExp('^ {0,3}' + token.markup[0] + '{' + token.markup.length + ',}[ \\t]*$')
  const open = close && !token.level && (end === start+1 || !close.test(lines[end-1]))
  // At column zero the next delta can go directly into the code element.
  // Indented and nested fences need markdown-it to remove container prefixes.
  if (open && start < lines.length-1 && lines[start].startsWith(token.markup)) cursor.close = close
  if (close && !open && !token.level && end < lines.length) cursor.closed = end
  const text = open ? token.content : token.content.replace(/\n$/, '')
  return h('div', { class: 'md-code' }, [
    h('div', { class: 'md-bar' }, [h('span', language), h('button', { type: 'button', class: 'md-copy' }, '复制代码')]),
    h('pre', [h('code', { key: open ? 'stream' : 'code' }, open ? text : highlighted(text,language))]),
  ])
}

function mdBlocks(text, previous = {}) {
  let { offset = 0, keep = 0 } = previous
  // Definitions can resolve a link anywhere earlier in the message.
  if (previous.references || text.indexOf(']:',offset) >= 0) { offset = 0; keep = 0; previous = {} }
  const table = previous.table
  const tail = (table?.header || '') + text.slice(offset)
  const raw = tail.split(/\r\n?|\n/), lines = raw.slice(), env = {}, tokens = answerTokens(lines,env)
  const lastStable = env.unclosedDetails ?? Infinity
  const blocks = [], stack = []
  const cursor = { offset, keep, references: tail.includes(']:') }
  let children = blocks, line = table ? 2 : 0, at = offset
  function checkpoint(nextLine) {
    if (nextLine > lastStable) return
    while (line < nextLine) {
      at += raw[line++].length
      at += text.startsWith('\r\n', at) ? 2 : 1
    }
    cursor.offset = at
    cursor.keep = keep + blocks.length
    cursor.table = undefined
  }
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i]
    // Reparse the unfinished block. A partial last line may still belong to
    // the preceding paragraph, e.g. when it starts with a single '#'.
    if (t.level === 0 && t.map && t.map[0] < lines.length-1) checkpoint(t.map[0])
    if (t.hidden) continue
    if (t.type === 'disclosure') {
      const body = mdBlocks(t.content).blocks
      children.push(h(NativeDisclosure,{class:'md-details',title:t.info || '查看详情'},() => body))
    } else if (t.type === 'fence' || t.type === 'code_block') {
      children.push(codeBlock(t, lines, cursor))
      if (cursor.closed) { checkpoint(cursor.closed); cursor.closed = 0 }
    } else if (t.type === 'inline') {
      const item = tokens[i-2]?.type === 'list_item_open' && tokens[i-1].type === 'paragraph_open' &&
        t.children[0]?.type === 'text' && t.content.startsWith('[') &&
        /^\[([ xX])\][ \t]+/.exec(t.children[0].content)
      if (item) {
        const li = stack.at(tokens[i-1].hidden ? -1 : -2)
        li.props.class = 'md-task'
        children.push(h('input', { type:'checkbox', disabled:true, checked:item[1] !== ' ' }))
        t.children[0].content = t.children[0].content.slice(item[0].length)
      }
      let link = false
      for (const part of t.children) {
        if (part.type === 'link_open') link = true
        if (part.type === 'link_close') link = false
        if (part.type === 'code_inline') {
          const target = !link && chatPath(part.content)
          const node = target ? h(PathLink,target,() => part.content) : part.content
          children.push(target && picturePath.test(target.path) ? node : h('code',[node]))
        } else if (part.type === 'hardbreak' || part.type === 'softbreak') children.push(h('br'))
        else if (part.type === 'image') {
          const target = !link && chatPath(part.attrGet('src'),true)
          children.push(target ? h(PathLink,target,() => part.content || target.path) : h('span',{class:'md-image'},part.content))
        } else if (part.nesting) format(part)
        else children.push(link ? part.content : markdownText(part.content))
      }
    } else if (t.type === 'hr') children.push(h('hr'))
    else format(t)
  }
  if (lastStable !== Infinity) {
    cursor.close = cursor.table = undefined
  }
  return { blocks, cursor, keep }

  function format(t) {
    if (t.nesting === 1) {
      const props = {}
      let tag = t.tag
      if (tag === 'a') {
        const href = t.attrGet('href')
        const local = chatPath(href,true)
        const target = href.startsWith('#') && href.length > 1 ? href : webURL(href)
        if (local) { tag = PathLink; Object.assign(props,local) }
        else if (target) { tag = 'button'; props.type = 'button'; props.class = 'md-link'; props.title = target }
        else tag = 'span'
      }
      if (tag === 's') tag = 'del'
      if (tag === 'ol' && t.attrGet('start')) props.start = Number(t.attrGet('start'))
      if (tag === 'td' || tag === 'th') props.style = { textAlign:t.attrGet('style')?.split(':')[1] }
      stack.push({ tag, props, parent:children, map:t.map })
      children = []
    } else if (t.nesting === -1) {
      const { tag, props, parent, map } = stack.pop()
      // Reparse only the header and unfinished row. Keep the completed Vue
      // rows even if the next chunk turns out to be the end of the table.
      if (tag === 'table' && !stack.length) {
        const [start,end] = map
        const prefix = start === 0 && table ? table.rows : []
        const rows = prefix.concat(children[1]?.children || [])
        if (prefix.length) children[1] = h('tbody', rows)
        const until = Math.min(end,lines.length-1)
        if (until <= lastStable && (until > start+2 || prefix.length)) {
          checkpoint(until)
          cursor.table = { header:raw[start]+'\n'+raw[start+1]+'\n', rows:rows.slice(0,rows.length-(end-until)) }
        }
      }
      const content = children
      const node = h(tag,props,tag === PathLink ? () => content : content)
      parent.push(tag === 'table' ? h('div',{ class:'md-table' },[node]) : node)
      children = parent
    }
  }
}

const Answer = {
  props: ['message'],
  emits: ['error'],
  setup(props, { emit }) {
    const root = ref(null), blocks = shallowRef([])
    let cursor, revision = 0
    watch(() => props.message.kind === 'text' ? props.message.text : props.message.detail, (text,previous) => {
      const append = previous && text.startsWith(previous)
      if (!append) revision++
      if (append && cursor.close && !previous.endsWith('\r')) {
        const delta = text.slice(previous.length).replace(/\r\n?/g,'\n').replace(/\0/g,'\ufffd')
        const last = previous.slice(previous.lastIndexOf('\n')+1)
        if (!(last+delta).split('\n').some(line => cursor.close.test(line))) {
          const code = root.value.lastElementChild.querySelector('code'), tail = code.lastChild
          if (tail && tail.length < 8192) tail.appendData(delta)
          else if (delta) code.append(delta)
          return
        }
      }
      const next = mdBlocks(text, append ? cursor : undefined)
      cursor = next.cursor
      blocks.value = blocks.value.slice(0,next.keep).concat(next.blocks)
    }, { immediate:true })
    async function activate(event) {
      const target = event.target.closest('button.md-link')?.title
      if (target) {
        if (target.startsWith('#')) {
          if (!jumpHeading(root.value,target)) emit('error','当前消息中找不到对应的标题。')
        } else {
          try { await apla.call('workspace.openURL',{url:target}) }
          catch (e) { emit('error',e.message) }
        }
        return
      }
      const button = event.target.closest('.md-copy')
      if (!button) return
      try {
        await copyChatText(button.closest('.md-code').querySelector('code').textContent)
        button.textContent = '已复制'
        setTimeout(() => button.textContent = '复制代码',1600)
      } catch { emit('error','无法写入剪贴板，请选中文字复制。') }
    }
    return () => h('div', { class:'answer', ref:root, onClick:activate }, [h(Vue.Fragment, { key:revision }, blocks.value)])
  },
}

const Gateway = {
  components: { Icon },
  props: ['call','idle'],
  emits: ['close','saved'],
  data: () => ({
    protocols: {anthropic:'Anthropic Messages', openai:'OpenAI Chat Completions', responses:'OpenAI Responses'},
    endpoints: {anthropic:'/messages', openai:'/chat/completions', responses:'/responses'},
    roles: {chat:'新会话默认模型', fast:'辅助模型', jev:'Jev', embedding:'嵌入模型', image:'图片生成与编辑'},
    roleHints: {
      fast:'SolCode 会将对话内容发给此模型，用于生成会话摘要和整理记忆。不设置则关闭自动整理。',
      jev:'使用 TypeSafe System One 接口，供 SolCode 判断工具和技能的路由。',
      embedding:'通过 OpenAI /embeddings 接口将文本转为向量。',
      image:'通过 OpenAI Images 接口生成和编辑图片。',
    },
    config:null, tab:'providers', active:'', deleting:false, loading:false, fetching:false, saving:false, error:'',
  }),
  computed: {
    provider() { return this.config.providers.find(p=>p.id===this.active) },
    converting() { return this.provider.client !== this.provider.upstream },
    choices() {
      return this.config.providers.flatMap(p=>p.models.map(m=>({
        key:p.id+':'+m.id, provider:p.id, model:m.id, label:p.name+' / '+m.id, serviceOnly:m.serviceOnly,
      })))
    },
    modelRows() {
      const p=this.provider, query=p.query.trim().toLowerCase()
      const selected=new Map(p.models.map(m=>[m.id,m]))
      const ids=new Set([...(p.catalog || []), ...selected.keys()])
      return [...ids].filter(id=>id.toLowerCase().includes(query)).map(id=>({id, selected:selected.get(id)}))
    },
  },
  mounted() { this.$el.showModal(); this.load() },
  beforeUnmount() { this.$el.close() },
  methods: {
    draft(p) {
      return {...p, models:p.models || [], originalURL:p.baseURL, apiKey:'', clearKey:false, catalog:null, query:'', manual:''}
    },
    async load() {
      this.loading=true; this.error=''
      try {
        const data=await this.call('gateway')
        const providers=(data.providers || []).map(p=>this.draft(p))
        this.config={...data,providers}
        if (!providers.length) this.addProvider()
        else this.active=providers[0].id
      } catch (e) { this.error=e.message }
      finally { this.loading=false }
    },
    addProvider() {
      const id=Array.from(crypto.getRandomValues(new Uint8Array(12)), n=>n.toString(16).padStart(2,'0')).join('')
      let n=1
      while (this.config.providers.some(p=>p.name.trim()==='提供商 '+n)) n++
      this.config.providers.push(this.draft({id,name:'提供商 '+n,initialName:'提供商 '+n,client:'anthropic',upstream:'anthropic',baseURL:'',hasKey:false}))
      this.active=id; this.deleting=false; this.error=''
    },
    removeProvider() {
      const list=this.config.providers, i=list.findIndex(p=>p.id===this.active)
      list.splice(i,1)
      this.active=(list[i] || list.at(-1))?.id || ''
      this.deleting=false; this.error=''; this.checkRoles()
    },
    mode(convert) {
      if (this.converting===convert) return
      const p=this.provider
      p.upstream=convert ? (p.client==='openai' ? 'anthropic' : 'openai') : p.client
      p.catalog=null; this.error=''
    },
    clientChanged(value) {
      const p=this.provider
      if (!this.converting) p.upstream=value
      else if (value===p.upstream) p.upstream=p.client
      p.client=value; p.catalog=null
    },
    roleValue(role) {
      const r=this.config[role]
      return r?.provider ? r.provider+':'+r.model : ''
    },
    setRole(role,key) {
      const choice=this.choices.find(c=>c.key===key)
      this.config[role]=choice ? {provider:choice.provider,model:choice.model} : {}
    },
    checkRoles() {
      for (const role of Object.keys(this.roles)) {
        if (!this.choices.some(c=>c.key===this.roleValue(role) && (role!=='chat' || !c.serviceOnly))) this.config[role]={}
      }
      if (!this.roleValue('chat')) this.setRole('chat',this.choices.find(c=>!c.serviceOnly)?.key)
    },
    toggleModel(id,checked) {
      const p=this.provider
      if (checked) p.models.push({id,serviceOnly:false})
      else p.models=p.models.filter(m=>m.id!==id)
      this.checkRoles()
    },
    addModel() {
      const p=this.provider, id=p.manual.trim()
      if (!id || /[\s\x00-\x1f\x7f]/.test(id) || id.startsWith('-')) { this.error='请填写有效的模型 ID。'; return }
      if (!p.models.some(m=>m.id===id)) this.toggleModel(id,true)
      p.query=''; p.manual=''; this.error=''
      this.$nextTick(()=>{
        const input=[...this.$el.querySelectorAll('[name=selectedModel]')].find(el=>el.value===id)
        input?.scrollIntoView({block:'nearest'})
      })
    },
    needsKey(p) {
      return p.hasKey && p.baseURL.trim().replace(/\/+$/,'')!==p.originalURL && !p.apiKey.trim() && !p.clearKey
    },
    validate(p,fetching=false) {
      const baseURL=p.baseURL.trim().replace(/\/+$/,'')
      if (!p.name.trim()) return '请填写提供商名称。'
      if (this.config.providers.some(other=>other.id!==p.id && other.name.trim().toLowerCase()===p.name.trim().toLowerCase())) return '提供商名称不能重复。'
      if (!baseURL && (fetching || this.config.enabled || p.models.length || p.apiKey.trim())) return '请填写上游 Base URL。'
      if (baseURL) {
        let url
        try { url=new URL(baseURL) } catch {}
        if (!url || !/^https?:\/\/[^/]/i.test(baseURL) || /[\s\\?#%]/.test(baseURL) || baseURL.split('/')[2].includes('@')) {
          return '请使用 HTTP 或 HTTPS 地址，不含凭据、查询或片段。'
        }
        // Older native desktops expose only a subset of URL properties.
        const path=baseURL.replace(/^https?:\/\/[^/]+/i,'')
        const endpoint=Object.values(this.endpoints).find(s=>path.endsWith(s))
        if (endpoint && endpoint!==this.endpoints[p.upstream]) return '地址与上游协议不符，请改用根地址、/v1 或对应端点。'
      }
      if (this.needsKey(p)) return '地址已更改，请重新填写或明确清除已保存的密钥。'
      if (!fetching && p.manual.trim()) return '请先添加手动填写的模型 ID，或清空输入框。'
      if (!fetching && this.config.enabled && !p.models.length) return '请勾选可用模型，或手动添加模型 ID。'
      return ''
    },
    payload(p) {
      const {id,client,upstream,models,clearKey}=p
      return {id,name:p.name.trim(),baseURL:p.baseURL.trim().replace(/\/+$/,''),client,upstream,models,clearKey,apiKey:clearKey ? '' : p.apiKey.trim()}
    },
    showError(e) {
      let message=e.message
      for (const p of this.config.providers) if (p.apiKey.trim()) message=message.replaceAll(p.apiKey.trim(),'***')
      this.error=message
    },
    async fetchModels() {
      if (this.fetching || this.saving) return
      const p=this.provider
      this.error=this.validate(p,true)
      if (this.error) return
      this.fetching=true
      try {
        const value=JSON.stringify({revision:this.config.revision,provider:this.payload(p)})
        const result=await this.call('gatewayModels',{value})
        p.catalog=result.models || []; p.query=''
      } catch (e) { this.showError(e) }
      finally { this.fetching=false }
    },
    async save() {
      if (this.saving || this.fetching || this.deleting || !this.idle || !this.config) return
      const {enabled,revision,providers}=this.config
      // An untouched new row (including the automatic first row) is only a placeholder.
      const configured=providers.filter(p=>p.name!==p.initialName || p.baseURL.trim() || p.apiKey.trim() || p.models.length || p.manual.trim())
      if (enabled && !configured.length) { this.tab='providers'; this.error='请添加提供商并填写上游 Base URL。'; return }
      const active=this.provider
      const validationOrder=configured.includes(active) ? new Set([active, ...configured]) : configured
      for (const p of validationOrder) {
        this.error=this.validate(p)
        if (this.error) { this.active=p.id; this.tab='providers'; return }
      }
      if (enabled && !this.roleValue('chat')) { this.tab='providers'; this.error='请至少选择一个用于聊天的模型。'; return }
      this.saving=true
      try {
        const data={enabled,revision,providers:configured.map(p=>this.payload(p))}
        for (const role of Object.keys(this.roles)) data[role]=this.config[role] || {}
        const saved=await this.call('saveGateway',{value:JSON.stringify(data)})
        for (const p of providers) p.apiKey=''
        this.$emit('saved',saved)
      } catch (e) { this.showError(e) }
      finally { this.saving=false }
    },
  },
  template: `<dialog class="dialog card gateway" aria-labelledby="gateway-title" @cancel.prevent="!saving && $emit('close')" @keydown.esc.stop.prevent="!saving && !$event.isComposing && $emit('close')" @click.stop>
    <h2 id="gateway-title">模型网关<button class="icon-btn" title="关闭模型网关" :disabled="saving" @click="$emit('close')"><Icon name="close"/></button></h2>
    <small v-if="loading" role="status">正在读取网关设置…</small>
    <div v-else-if="config" class="gateway-body" @input="error=''" @change="error=''">
      <fieldset :disabled="saving || fetching">
        <label class="gateway-check"><input type="checkbox" name="enabled" aria-label="启用模型网关" v-model="config.enabled">启用模型网关</label>
        <small>适用于当前内核的全部工作区。本机和 SSH 服务器分别配置。启用并保存聊天模型后，SolCode 启动时自动连接本地网关。未配置或已关闭时沿用 SolCode 自身设置。</small>
        <div class="tabs" role="group" aria-label="网关设置">
          <button :aria-pressed="tab==='providers'" @click="tab='providers'; error=''">提供商</button>
          <button :aria-pressed="tab==='roles'" :disabled="deleting" @click="tab='roles'; error=''">模型用途</button>
        </div>
        <template v-if="tab==='providers'">
          <div class="gateway-row">
            <select name="provider" aria-label="切换提供商" v-model="active" :disabled="deleting || !provider">
              <option v-for="p in config.providers" :value="p.id" :key="p.id">{{ p.name || '未命名' }}</option>
            </select>
            <button class="icon-btn add-provider" title="添加提供商" :disabled="deleting" @click="addProvider"><Icon name="plus"/></button>
            <button class="icon-btn delete-provider" title="删除提供商" :disabled="deleting || !provider" @click="deleting=true; error=''"><Icon name="trash"/></button>
          </div>
          <div v-if="deleting" class="gateway-delete">
            <p>删除「{{ provider.name }}」及其模型和密钥？保存后生效。</p>
            <button @click="deleting=false">取消</button><button class="failed" @click="removeProvider">确认删除</button>
          </div>
          <div v-else-if="provider" :key="provider.id">
            <label>提供商名称<input name="providerName" aria-label="提供商名称" autocomplete="off" v-model="provider.name" required></label>
            <div class="gateway-modes" role="group" aria-label="转发方式">
              <button :aria-pressed="!converting" @click="mode(false)">直通</button>
              <button :aria-pressed="converting" @click="mode(true)">协议转换</button>
            </div>
            <div class="gateway-protocols">
              <label>{{ converting ? 'SolCode 协议' : 'SolCode 与上游协议' }}
                <select name="client" :value="provider.client" @change="clientChanged($event.target.value)">
                  <option v-for="(name,id) in protocols" :value="id">{{ name }}</option>
                </select>
              </label>
              <label v-if="converting">上游协议
                <select name="upstream" v-model="provider.upstream" @change="provider.catalog=null">
                  <option v-for="(name,id) in protocols" :value="id" :disabled="id===provider.client">{{ name }}</option>
                </select>
              </label>
            </div>
            <label>上游 Base URL<input name="baseURL" aria-label="上游 Base URL" v-model="provider.baseURL" @input="provider.catalog=null" inputmode="url" autocomplete="off" spellcheck="false" :required="config.enabled" placeholder="http:// 或 https://"/></label>
            <small>支持 HTTP 和 HTTPS，可填根地址、/v1 或完整端点 /v1{{ endpoints[provider.upstream] }}。</small>
            <small v-if="provider.baseURL.trim().toLowerCase().startsWith('http://')">HTTP 会明文传输密钥和对话内容，请仅在可信网络中使用。</small>
            <label>上游密钥（可选）<input type="password" name="apiKey" aria-label="上游密钥" autocomplete="new-password" v-model="provider.apiKey" @input="provider.catalog=null" :disabled="provider.clearKey" :placeholder="provider.hasKey ? '已保存，留空保留' : '无需认证时留空'"/></label>
            <label v-if="provider.hasKey" class="gateway-check"><input type="checkbox" name="clearKey" v-model="provider.clearKey" @change="provider.apiKey=''; provider.catalog=null">清除已保存的密钥</label>
            <small v-if="needsKey(provider)" class="gateway-warning">地址已变更，请重新填写或清除密钥。</small>
            <small>上游密钥明文保存在内核私有目录。SolCode 仅收到临时本机密钥。</small>
            <div class="gateway-row gateway-caption">
              <strong>模型 · 已选 {{ provider.models.length }}</strong>
              <button class="fetch-models" @click="fetchModels"><Icon name="refresh"/>{{ fetching ? '拉取中…' : '拉取模型' }}</button>
            </div>
            <small v-if="provider.catalog && !provider.catalog.length" role="status">未返回模型，可手动添加。</small>
            <div v-if="provider.catalog?.length || provider.models.length" class="gateway-models">
              <input name="search" aria-label="搜索模型" type="search" placeholder="搜索模型" autocomplete="off" v-model="provider.query"/>
              <div class="gateway-list">
                <div v-for="row in modelRows" :key="row.id" class="gateway-model">
                  <label class="gateway-check"><input type="checkbox" name="selectedModel" :aria-label="row.id" :value="row.id" :checked="!!row.selected" @change="toggleModel(row.id,$event.target.checked)">{{ row.id }}</label>
                  <label v-if="row.selected" class="gateway-check model-chat"><input type="checkbox" name="forChat" :checked="!row.selected.serviceOnly" :aria-label="row.id+' 用于聊天'" @change="row.selected.serviceOnly=!$event.target.checked; checkRoles()">聊天</label>
                </div>
                <small v-if="!modelRows.length">没有匹配的模型</small>
              </div>
            </div>
            <div class="gateway-row">
              <input name="model" v-model="provider.manual" autocomplete="off" spellcheck="false" aria-label="手动添加模型 ID" placeholder="手动添加模型 ID" @keydown.enter.prevent="!$event.isComposing && addModel()"/>
              <button class="add-model" :disabled="!provider.manual.trim()" @click="addModel">添加</button>
            </div>
            <small>可多选。取消「聊天」后，模型仅用于辅助、Jev、嵌入或图片生成。到「模型用途」分配。</small>
          </div>
          <button v-else class="quiet" @click="addProvider"><Icon name="plus"/>添加提供商</button>
        </template>
        <template v-else>
          <small>从各提供商已选的模型中分配用途。只有勾选「聊天」的模型可设为新会话默认模型。</small>
          <label v-for="(title,role) in roles" :key="role"><strong>{{ title }}</strong>
            <select :name="role" :value="roleValue(role)" @change="setRole(role,$event.target.value)">
              <option value="" :disabled="role==='chat'">{{ role==='chat' ? '请先选择聊天模型' : '不设置' }}</option>
              <option v-for="c in choices.filter(c=>role!=='chat' || !c.serviceOnly)" :key="c.key" :value="c.key">{{ c.label }}</option>
            </select>
            <small v-if="roleHints[role]">{{ roleHints[role] }}</small>
          </label>
        </template>
        <small>保存后本页 SolCode 自动重连，其他对话下次连接时生效。其他 Agent 不受影响。</small>
      </fieldset>
    </div>
    <div v-if="error" role="alert">{{ error }}</div>
    <small v-if="!idle && !saving" role="status">请等当前操作结束后再保存。</small>
    <div class="actions">
      <button :disabled="saving" @click="$emit('close')">取消</button>
      <button v-if="config" class="primary" :disabled="saving || fetching || deleting || !idle" @click="save">{{ saving ? '保存中…' : '保存' }}</button>
      <button v-else-if="!loading" class="primary" @click="load">重新加载</button>
    </div>
  </dialog>`,
}

const Extensions = {
  components: { Icon },
  props: ['agent','options','call'],
  emits: ['close','saved'],
  data() {
    return {
      tab: '提示词', prompt: this.options.prompt || '', override: !!this.options.override, skillCatalog: !!this.options.skillCatalog,
      commands: (this.options.commands || []).map(c => ({name:c.name, description:c.description || '', text:c.text})),
      servers: (this.options.mcpServers || []).map(s => ({type:s.type || 'stdio', name:s.name, url:s.url || '', command:s.command || '', args:(s.args || []).join('\n')})),
      saving: false, error: '', trusted: false,
    }
  },
  computed: {
    mcpServers() {
      return this.servers.map(s => s.type === 'stdio'
        ? {name:s.name.trim(), command:s.command.trim(), args:s.args.split('\n').filter(Boolean)}
        : {name:s.name.trim(), type:s.type, url:s.url.trim()})
    },
    needsTrust() {
      return this.mcpServers.some(s => !(this.options.mcpServers || []).some(o =>
        o.name === s.name && (o.type || 'stdio') === (s.type || 'stdio') &&
        (s.type ? s.url === o.url : o.command === s.command && JSON.stringify(o.args || []) === JSON.stringify(s.args))))
    },
  },
  mounted() { this.$el.querySelector('textarea').focus() },
  methods: {
    async save() {
      if (this.saving || (this.needsTrust && !this.trusted)) return
      this.error = ''
      const names = new Set()
      for (const cmd of this.commands) {
        if (!cmd.name || /[\s/]/.test(cmd.name) || names.has(cmd.name) || !cmd.text.trim()) {
          this.tab = '/ 命令'; this.error = '请填写不重复的命令名和模板，名称不含空格或 /。'; return
        }
        names.add(cmd.name)
      }
      for (const server of this.mcpServers) {
        if (!server.type) continue
        let url
        try { url = new URL(server.url) } catch {}
        if (!url || url.username || url.password || url.hash ||
            !(url.protocol === 'https:' || url.protocol === 'http:' && ['127.0.0.1','localhost','[::1]'].includes(url.hostname))) {
          this.tab = 'MCP'; this.error = '请使用 HTTPS 或本机 HTTP 地址，不含凭据或片段。'; return
        }
      }
      this.saving = true
      try {
        const value = JSON.stringify({prompt:this.prompt, override:this.override, skillCatalog:this.skillCatalog, commands:this.commands, mcpServers:this.mcpServers})
        this.$emit('saved', await this.call('saveExtensions', {agent:{name:this.agent}, value}))
      } catch (e) { this.error = e.message }
      finally { this.saving = false }
    },
  },
  template: `<div class="shade" @keydown.esc.stop="!saving && $emit('close')">
    <div class="dialog card extensions">
      <h2>扩展 · {{ agent }}<button type="button" class="icon-btn" title="关闭扩展" :disabled="saving" @click="$emit('close')"><Icon name="close"/></button></h2>
      <div class="tabs"><button type="button" v-for="name in ['提示词','/ 命令','MCP']" :key="name" :aria-pressed="name===tab" @click="tab=name">{{ name }}</button></div>
      <fieldset :disabled="saving">
        <template v-if="tab==='提示词'">
          <label>{{ override ? '替换系统提示词' : '附加提示词' }}<textarea name="prompt" v-model="prompt" rows="6" placeholder="例如，使用中文回复，修改后运行测试。"></textarea></label>
          <small>仅此工作区的当前 Agent 使用。重新连接生效。请勿填写密钥。</small>
          <label class="prompt-option"><input name="override" type="checkbox" v-model="override"/>替换 Agent 默认系统提示词</label>
          <small>不支持替换时改为追加。没有系统提示词接口时随普通消息发送。</small>
          <label class="prompt-option"><input name="skillCatalog" type="checkbox" v-model="skillCatalog"/>注入可用 Skill 目录</label>
          <small>将工作区和用户目录中可用 Skill 的名称、说明和路径发给 Agent，供其按需读取。仅在信任这些来源时开启。</small>
        </template>
        <template v-else-if="tab==='/ 命令'">
          <small>输入 / 选择命令。模板中的 $ARGUMENTS 会替换为命令后的文本。</small>
          <div v-for="(cmd,i) in commands" :key="i" class="extension-row">
            <div><input name="command-name" v-model.trim="cmd.name" aria-label="命令名称" placeholder="命令名称，不含 /"/><button type="button" class="icon-btn" title="移除命令" @click="commands.splice(i,1)"><Icon name="trash"/></button></div>
            <input name="description" v-model="cmd.description" aria-label="命令说明" placeholder="说明（可选）"/>
            <textarea name="template" v-model="cmd.text" aria-label="命令模板" placeholder="审查 $ARGUMENTS 的改动" rows="3"></textarea>
          </div>
          <button type="button" class="quiet" @click="commands.push({name:'',description:'',text:''})"><Icon name="plus"/>添加命令</button>
        </template>
        <template v-else>
          <small>仅添加可信程序或服务。MCP 在新连接生效，不自动运行工作区配置。参数明文保存，请勿填写密钥。</small>
          <div v-for="(server,i) in servers" :key="i" class="extension-row" @input="trusted=false">
            <div><input name="server-name" v-model="server.name" aria-label="服务名称" placeholder="服务名称"/><button type="button" class="icon-btn" title="移除服务" @click="servers.splice(i,1)"><Icon name="trash"/></button></div>
            <select name="transport" aria-label="传输方式" v-model="server.type" @change="trusted=false"><option value="stdio">本地程序 · stdio</option><option value="http">HTTP</option><option value="sse">SSE</option></select>
            <template v-if="server.type==='stdio'">
              <input name="command" v-model="server.command" aria-label="启动程序" placeholder="程序绝对路径或命令名"/>
              <textarea name="args" v-model="server.args" aria-label="启动参数" placeholder="启动参数，每行一个" rows="3"></textarea>
            </template>
            <input v-else name="url" v-model="server.url" aria-label="服务地址" placeholder="HTTPS 或本机 HTTP，不含凭据"/>
          </div>
          <button type="button" class="quiet" @click="servers.push({type:'stdio',name:'',command:'',args:'',url:''}); trusted=false"><Icon name="plus"/>添加服务</button>
        </template>
      </fieldset>
      <label v-if="needsTrust" class="trust"><input type="checkbox" v-model="trusted"/>我已核对并信任新增或修改的 MCP 程序、参数和服务地址。</label>
      <p v-if="error" role="alert">{{ error }}</p>
      <div class="actions"><button type="button" :disabled="saving" @click="$emit('close')">取消</button><button class="primary" :disabled="saving || (needsTrust && !trusted)" @click="save">{{ saving ? '保存中…' : '保存' }}</button></div>
    </div>
  </div>`,
}

const ChangeTree = {
  components: { Icon },
  props: ['snapshot','loading'],
  emits: ['open','batch'],
  data: () => ({ expanded:true, folded:new Set() }),
  computed: {
    canReview() { return !this.loading && this.snapshot.files?.length === this.snapshot.count },
    tree() {
      const root = { dirs:new Map(), files:[] }
      for (const file of this.snapshot.files || []) {
        const parts = file.path.split('/'), name = parts.pop()
        let parent = root, path = ''
        for (const part of parts) {
          path += part + '/'
          if (!parent.dirs.has(part)) parent.dirs.set(part,{ name:part, path, dirs:new Map(), files:[] })
          parent = parent.dirs.get(part)
        }
        const ext = name.split('.').pop().toLowerCase()
        const type = ({mjs:'js',cjs:'js',jsx:'js',tsx:'ts',mts:'ts',cts:'ts',py:'py',go:'go',rs:'rs',js:'js',ts:'ts',vue:'v',html:'<>',css:'#',json:'{}',md:'md'})[ext]
        parent.files.push({ ...file, name, type:typeof type === 'string' ? type : '' })
      }
      return root
    },
    rows() {
      const rows = []
      const visit = (node, depth) => {
        for (const dir of node.dirs.values()) {
          const open = !this.folded.has(dir.path)
          rows.push({ path:dir.path,name:dir.name,depth,dir:true,open,tests:/^(__)?tests?(__)?$/i.test(dir.name) })
          if (open) visit(dir, depth+1)
        }
        for (const file of node.files) rows.push({ ...file,depth })
      }
      visit(this.tree,0)
      return rows
    },
  },
  methods: {
    select(row) {
      if (!row.dir) this.$emit('open',row.path)
      else if (row.open) this.folded.add(row.path)
      else this.folded.delete(row.path)
    },
  },
  template: `<section class="change-tree" aria-label="文件变更">
    <div class="tree-bar">
      <button class="review-bar" :aria-expanded="expanded" @click="expanded=!expanded">
        <Icon name="down"/><span>已更改 {{ snapshot.count }} 个文件</span>
        <b v-if="snapshot.added" class="added">+{{ snapshot.added }}</b><b v-if="snapshot.removed" class="deleted">−{{ snapshot.removed }}</b>
        <small v-if="snapshot.truncated" title="部分文件或差异未统计">部分</small>
      </button>
      <div class="tree-actions">
        <button class="undo-all" :disabled="!canReview || !snapshot.canUndoAll" :title="!snapshot.canUndoAll ? '部分文件无法安全撤销，请逐个检查' : '撤销全部文件变更'" @click="$emit('batch','undo')">全部撤销</button>
        <button class="keep-all" :disabled="!canReview" @click="$emit('batch','keep')">全部保留</button>
      </div>
    </div>
    <div class="tree-rows" v-if="expanded">
      <button v-for="row in rows" :key="row.path" class="tree-row" :class="row.dir ? 'directory' : 'file'"
        :style="{'--depth':row.depth}" :aria-expanded="row.dir ? row.open : undefined" :title="row.path" :disabled="loading && !row.dir" @click="select(row)">
        <template v-if="row.dir">
          <Icon name="down"/>
          <svg class="tree-folder" :class="{tests:row.tests}" aria-hidden="true" viewBox="0 0 24 20" fill="currentColor">
            <path d="M1 18V3q0-1 1-1h7l2 2h10v2H5L1 18Z"/><path :d="row.open ? 'M6 7h18l-4 11H2Z' : 'M1 5h20v13H1Z'"/>
            <path v-if="row.tests" d="M10 7h6m-5 0v4l-3 5h10l-3-5V7m-5 6h6" fill="none" stroke="white" stroke-width="1.3"/>
          </svg>
        </template>
        <span v-else-if="row.type" class="tree-type" :data-type="row.type" aria-hidden="true">{{ row.type }}</span>
        <svg v-else class="tree-doc" aria-hidden="true" viewBox="0 0 16 16" stroke="currentColor" fill="none"><path d="M3 1h6l4 4v10H3Z M9 1v4h4M5 8h6m-6 3h5"/></svg>
        <span class="tree-name" dir="auto">{{ row.name }}</span>
        <template v-if="!row.dir">
          <small v-if="row.binary">二进制</small>
          <small v-if="row.added" class="added">+{{ row.added }}</small><small v-if="row.removed" class="deleted">−{{ row.removed }}</small>
          <small :class="row.status" :aria-label="({added:'新增',modified:'修改',deleted:'删除'})[row.status]">{{ ({added:'A',modified:'M',deleted:'D'})[row.status] }}</small>
        </template>
      </button>
      <small v-if="snapshot.skipped">已跳过 {{ snapshot.skipped }} 项。</small>
      <small v-if="snapshot.truncated">仅显示部分变更或统计。</small>
    </div>
  </section>`,
}

const Changes = {
  components: { Icon, ChangeTree },
  props: ['call','revision','thread','active'],
  emits: ['close','summary'],
  data: () => ({ snapshot:null, loading:false, error:'', timer:null, confirming:false, reviewing:false, closed:false, batch:false, completed:0 }),
  mounted() {
    this.$refs.close.focus()
    this.load()
  },
  beforeUnmount() { this.closed = true; clearTimeout(this.timer) },
  watch: {
    active() { if (!this.confirming && !this.file) this.load() },
    confirming(value) { if (!value && !this.reviewing && !this.file) this.scheduleRefresh() },
  },
  computed: {
    file() { return this.snapshot?.detail },
    entry() { return this.snapshot?.files?.find(f => f.path === this.file?.path) },
    lines() {
      return (this.file?.diff || '').split('\n').map(text => ({text,
        kind: text.startsWith('@@') ? 'hunk' : text.startsWith('+') ? 'added' : text.startsWith('-') ? 'deleted' : '',
      }))
    },
  },
  methods: {
    startBatch(action) {
      this.batch = true
      if (action === 'undo') this.confirming = true
      else this.review(action)
    },
    async review(action) {
      const snapshot = this.snapshot
      if (this.reviewing || this.loading || snapshot.thread !== this.thread || snapshot.revision !== this.revision) return
      if (this.batch ? snapshot.files?.length !== snapshot.count : !this.entry) return
      if (action === 'undo' && (!this.confirming || !(this.batch ? snapshot.canUndoAll : this.entry.canUndo))) return
      this.reviewing = true; this.confirming = false; this.error = ''; this.completed = 0
      const files = this.batch ? snapshot.files : [this.entry]
      let failure = ''
      try {
        // Pin the displayed list and revision. Every write revalidates the disk state.
        for (const file of files) {
          if (this.closed) return
          await this.call('reviewChange',{kind:'conversation',thread:snapshot.thread,revision:snapshot.revision,value:file.path,token:file.token,action})
          this.completed++
        }
      } catch (e) {
        failure = this.batch ? '已处理 '+this.completed+' 个文件，停止于「'+files[this.completed].path+'」。'+e.message : e.message
      } finally { this.reviewing = false }
      const batch = this.batch
      this.snapshot = null
      await this.load()
      if (failure) this.error = [failure,this.error].filter(Boolean).join(' ')
      else if (batch && !this.error && !this.snapshot?.count) this.$emit('close')
    },
    back() {
      if (this.reviewing) return
      if (this.confirming) this.confirming = this.batch = false
      else if (this.file) this.load()
      else this.$emit('close')
    },
    scheduleRefresh() {
      clearTimeout(this.timer)
      if (!this.closed && !this.file && (this.active || this.snapshot?.pending)) {
        this.timer = setTimeout(() => { if (!this.confirming) this.load() }, 3000)
      }
    },
    async load(path = '', preview = false) {
      if (this.loading || this.reviewing || this.closed) return
      clearTimeout(this.timer)
      this.batch = false; this.confirming = false; this.loading = true; this.error = ''
      try {
        const result = await this.call('changes', {kind:'conversation', value:path, action:preview ? 'preview' : ''})
        if (this.closed) return
        if (result.thread !== this.thread || result.revision !== this.revision) throw Error('对话已更新，请重新打开文件变更。')
        this.snapshot = result
        this.$emit('summary',result)
      } catch (e) { this.error = e.message }
      finally {
        this.loading = false
        this.scheduleRefresh()
      }
    },
  },
  template: `<div class="shade" @click.self="!reviewing && $emit('close')" @keydown.esc.stop="back">
    <div class="dialog card changes">
      <h2 class="changes-total">文件变更
        <small v-if="active || snapshot?.pending" role="status">跟踪中</small>
        <button class="icon-btn" title="刷新文件变更" :disabled="loading || reviewing || confirming" @click="load(file?.path, !!file?.opened)"><Icon name="refresh"/></button>
        <button ref="close" type="button" class="icon-btn" title="关闭文件变更" :disabled="reviewing" @click="$emit('close')"><Icon name="close"/></button>
      </h2>
      <p v-if="error" role="alert">{{ error }}</p>
      <p v-if="batch && reviewing" role="status">已处理 {{ completed }} / {{ snapshot.count }} 个文件…</p>
      <template v-else-if="batch && confirming">
        <p>确认撤销全部 {{ snapshot.count }} 个文件的变更？新增文件将被删除。遇到冲突时会停止，已撤销的文件不会自动恢复。</p>
        <div class="actions"><button @click="back">取消</button><button class="failed undo-all-confirm" @click="review('undo')">确认全部撤销</button></div>
      </template>
      <p v-else-if="loading && !snapshot" role="status">正在读取变更…</p>
      <template v-else-if="file">
        <button class="diff-path" :disabled="reviewing || loading" @click="back"><Icon name="back"/>{{ file.path }}</button>
        <p v-if="file.opened" role="status">已在「文件」中打开只读快照。<button :disabled="reviewing || loading || confirming" @click="load(file.path)">在此查看</button></p>
        <p v-else-if="file.binary">二进制文件，无文本差异。</p>
        <pre v-else-if="file.diff" class="diff"><span v-for="(line,i) in lines" :key="i" :class="line.kind">{{ line.text }}</span></pre>
        <p v-else>没有可显示的文本差异。</p>
        <small v-if="file.truncated">差异过长，仅显示部分内容。</small>
        <small v-if="active || snapshot.pending">正在跟踪。刷新可查看最新修改。</small>
        <template v-if="entry">
          <template v-if="confirming">
            <p>确认撤销「{{ file.path }}」的全部待审阅变更？{{ entry.status==='added' ? '这会删除新增的文件。' : '这会将文件恢复至这些变更之前。' }}</p>
            <div class="actions"><button @click="confirming=false">取消</button><button class="failed undo-confirm" @click="review('undo')">确认撤销</button></div>
          </template>
          <template v-else>
            <small v-if="!entry.canUndo">无法安全恢复此文件，请手动检查。</small>
            <div class="actions">
              <button v-if="entry.canUndo" :disabled="reviewing || loading" class="failed undo" @click="confirming=true">撤销</button>
              <button class="primary keep" :disabled="reviewing || loading" @click="review('keep')">接受</button>
            </div>
          </template>
        </template>
      </template>
      <template v-else-if="snapshot">
        <p v-if="!snapshot.count">暂无待审阅的文件变更。</p>
        <ChangeTree v-else :snapshot="snapshot" :loading="loading || reviewing" @open="load($event, true)" @batch="startBatch"/>
      </template>
    </div>
  </div>`,
}

// Session updates are deltas. Merge the same way for the live feed and history.
function appendActivity(rows, e) {
  if (e.kind === 'plan') {
    const current = rows.findLast(m => m.kind === 'plan' || m.kind === 'user')
    if (current?.kind === 'plan') current.entries = e.entries || []
    else if (e.entries?.length) rows.push({ ...e, text: '' })
    return
  }
  if ((e.kind === 'tool' || e.kind === 'subagent') && e.id) {
    for (let i = rows.length-1; i >= 0 && rows[i].kind !== 'user'; i--) {
      const m = rows[i]
      if (m.kind !== e.kind || m.id !== e.id) continue
      if (e.text) m.text = e.text
      if (e.status) {
        if (e.kind === 'subagent' && e.started != null) {
          if (['completed','failed','cancelled'].includes(e.status)) m.duration = e.started - m.started
          else if (m.duration != null) { m.started = e.started; m.duration = null }
        }
        m.status = e.status
      }
      if (e.parentId) m.parentId = e.parentId
      if (e.detail) m.detail = e.kind === 'subagent' ? (m.detail || '') + e.detail : e.detail
      return
    }
  }
  const last = rows.at(-1)
  if (['text','thought'].includes(e.kind) && last?.kind === e.kind) last.text += e.text || ''
  else rows.push({ text:'', ...e })
}

const Todo = {
  components: { Icon, NativeDisclosure },
  props: ['entries','elapsed'],
  computed: {
    done() { return this.entries.filter(t => t.status === 'completed').length },
    step() {
      const i = this.entries.findIndex(t => t.status === 'in_progress')
      return i < 0 ? this.entries.findIndex(t => t.status !== 'completed') : i
    },
  },
  template: `<NativeDisclosure v-if="entries?.length" title="计划">
    <template #summary>
      <b class="step" :class="{completed:step<0}"><Icon v-if="step<0" name="check"/><template v-else>{{ step+1 }}</template></b>
      <strong>计划 {{ done }}/{{ entries.length }}</strong>
      <span :title="entries[step]?.content">{{ step<0 ? '全部完成' : entries[step].content }}</span>
      <small v-if="elapsed!=null">{{ elapsed }}秒</small><Icon v-if="!apla.native" name="down"/>
    </template>
    <ol><li v-for="(task,j) in entries" :key="j" :class="task.status" :title="({low:'低优先级',medium:'中优先级',high:'高优先级'})[task.priority]">
      <b class="step"><Icon v-if="task.status==='completed'" name="check"/><template v-else>{{ j+1 }}</template></b>{{ task.content }}
    </li></ol>
  </NativeDisclosure>`,
}

const Permission = {
  components: { Icon, NativeDisclosure },
  props: ['request','count','error'],
  emits: ['answer'],
  data: () => ({ choice: null }),
  mounted() { this.$el.showModal() },
  beforeUnmount() { this.$el.close() },
  template: `<dialog class="dialog card permission" aria-labelledby="question" @cancel.prevent="$emit('answer',request,'')">
    <h2 tabindex="-1" autofocus><Icon name="tool"/>{{ request.options?.some(o => o.kind?.startsWith('allow_')) ? '工具授权' : '请选择' }}<small v-if="count>1">还有 {{ count-1 }} 项</small></h2>
    <div class="request-body">
      <strong id="question">{{ request.text || 'Agent 请求确认' }}</strong>
      <NativeDisclosure v-if="request.detail" title="操作详情" :initial="request.detail.length<240"><pre>{{ request.detail }}</pre></NativeDisclosure>
      <label v-for="o in request.options" :key="o.id" :class="{chosen:choice===o.id}" @click="!request.pending && (choice=o.id)">
        <input type="radio" name="decision" :aria-label="o.name || o.id" v-model="choice" :value="o.id" :disabled="request.pending"/>
        <span>{{ o.name || o.id }}<small v-if="o.kind==='allow_always'">此选择可能持续生效</small></span>
      </label>
      <div v-if="error" role="alert">{{ error }}</div>
    </div>
    <div class="actions">
      <button :disabled="request.pending" @click="$emit('answer',request,'')">取消</button>
      <button class="primary" :disabled="request.pending || !choice" @click="$emit('answer',request,choice)">{{ request.pending ? '提交中…' : '确认' }}</button>
    </div>
  </dialog>`,
}

// Keep typing, elapsed time and streaming text updates out of the full message loop.
const Transcript = {
  components: { Icon, Answer, Todo, PathLink, Resource, Picture, Gallery, Bubble, LinkedText, NativeDisclosure },
  data: () => ({ enlarged:null, expanded:new Set() }),
  provide() { return {gallery: image => this.enlarged=image} },
  computed: {
    groups() {
      const groups = []
      for (let i=0;i<this.messages.length;) {
        const start = i
        while (this.messages[i]?.kind==='tool' && this.messages[i].status==='completed') i++
        if (i-start > 1) {
          const group = {start, count:i-start, key:this.base+start}
          for (let j=start;j<i;j++) groups[j]=group
        }
        if (start===i) i++
      }
      return groups
    },
  },
  props: ['messages','base','copied'],
  emits: ['copy','error'],
  methods: {
    lineage(index) {
      const item = this.messages[index]
      let id = item.parentId
      const names = []
      const seen = new Set([item.id])
      while (id && !seen.has(id)) {
        seen.add(id)
        let parent
        for (let i = index - 1; i >= 0 && this.messages[i].kind !== 'user'; i--) {
          const m = this.messages[i]
          if (m.kind === 'subagent' && m.id === id) { parent = m; break }
        }
        names.unshift(parent?.text || id); id = parent?.parentId
      }
      return names.join(' › ')
    },
  },
  template: `
  <template v-for="(m,i) in messages" :key="base + i">
  <button v-if="groups[i]?.start===i" class="step-group" :aria-label="'已完成 '+groups[i].count+' 个工具步骤'" :aria-expanded="expanded.has(base+i)" @click="expanded.has(base+i) ? expanded.delete(base+i) : expanded.add(base+i)"><Icon name="tool"/><span>已完成 {{groups[i].count}} 个工具步骤</span><span v-if="apla.native" class="fold-arrow">{{ expanded.has(base+i) ? "⌃" : "⌄" }}</span><Icon v-else name="down"/></button>
  <article v-if="!apla.native || !groups[i] || expanded.has(groups[i].key)" :class="m.kind" :data-message="i" v-show="!groups[i] || expanded.has(groups[i].key)">
    <template v-if="m.kind === 'user' || m.kind === 'text'">
      <Answer v-if="m.kind === 'text'" :message="m" @error="$emit('error',$event)"/><Bubble v-else :text="m.text"/>
      <small v-if="m.references?.length || m.images?.length" class="sent-attachments">
        <PathLink v-for="path in m.references" :key="path" :path="path">@{{ path }}</PathLink>
        <Picture v-for="pic in m.images" :key="pic.id" :item="pic"/>
      </small>
      <button class="icon-btn copy" title="复制" @click="$emit('copy',m)"><Icon :name="copied === m ? 'check' : 'copy'"/></button>
    </template>
    <Resource v-else-if="m.kind === 'media' && m.media" :item="m.media"/>
    <NativeDisclosure v-else-if="m.kind === 'thought'" title="思考过程"><LinkedText :text="m.text"/></NativeDisclosure>
    <NativeDisclosure v-else-if="m.kind === 'tool'" :title="m.text || m.id" :plain="!m.detail">
      <template #summary><Icon name="tool"/><span :title="m.text">{{ m.text || m.id }}</span><small :class="m.status">{{ ({pending:'等待中',in_progress:'运行中',completed:'已完成',failed:'失败'})[m.status] || m.status }}</small><Icon v-if="m.detail && !apla.native" name="down"/></template>
      <pre v-if="m.detail"><span><LinkedText :text="m.detail"/></span></pre>
    </NativeDisclosure>
    <NativeDisclosure v-else-if="m.kind === 'subagent'" :class="{child:m.parentId}" :data-agent-index="i" :title="m.text || m.id">
      <template #summary><Icon name="team"/><small v-if="m.parentId" class="lineage">{{ lineage(i) }} ›</small><span :title="m.text || m.id">{{ m.text || '子代理' }}</span><small :class="m.status">{{ ({pending:'等待中',in_progress:'运行中',running:'运行中',completed:'已完成',failed:'失败',cancelled:'已停止'})[m.status] || '子代理' }}{{ m.duration>=0 && m.duration!=null ? ' · '+m.duration+'秒' : '' }}</small><Icon v-if="!apla.native" name="down"/></template>
      <div class="nested"><strong>{{ m.text }}</strong><small>子代理 · {{ m.id }}</small><Answer v-if="m.detail" :message="m" @error="$emit('error',$event)"/></div>
    </NativeDisclosure>
    <Todo v-else-if="m.kind === 'plan'" :entries="m.entries"/>
    <template v-else>{{ m.text }}</template>
  </article>
  </template>
  <Gallery v-if="enlarged" :current="enlarged" @change="enlarged=$event" @dismiss="enlarged=null"/>`,
}

export default {
  mixins: [attachments, chatEditing],
  components: { Icon, Transcript, Extensions, Gateway, Changes, Todo, Permission, AgentRemoval },
  data: () => ({
    agents: [], removing: null, selected: '', workspace: '', draft: '', messages: [], permissions: [], queue: [], autoSend: false, queueSeq: 0, queueWriting: false,
    thread: '', revision: 0, before: 0, messageBase: 0, savedTitle: '', reading: false,
    history: null, archived: false, action: null, offset: 0, more: false, watching: false, watcher: null, drafts: new Map(),
    editor: null, menu: false, error: '', connected: '', busy: false, stopping: false, pollError: '', installStatus: '',
    operation: '', autoApprove: true, selection: null, retired: false, retried: false, reconnectTimer: null, config: [], configId: '', commands: [], commandIndex: 0, usage: null, usageSaved: false, optionTimer: null, recordMenu: null,
    extensions: null, extensionError: '', editingExtensions: false, editingGateway: false, skillIds: [], showChanges: false,
    dead: false, after: 0, epoch: 0, copied: null, pending: false,
    start: 0, elapsed: 0, timer: null, follow: true, changeSummary: null, summaryTimer: null, summaryRequest: 0,
    nativePanel: apla.native === true, region, positions: { right: '右侧', bottom: '底部', tab: '中间' }, opening: false,
  }),
  computed: {
    title() { return this.savedTitle || this.messages[0]?.text || '新对话' },
    folder() { return this.workspace.split(/[\\/]/).filter(Boolean).pop() || this.workspace },
    customAgents() { return this.agents.filter(a => !a.builtin) },
    profile() { return this.agents.find(a => a.name === this.selected) },
    // An existing worker keeps its launch profile until it disconnects.
    hasAgent() { return !!this.profile || !!this.connected && !this.dead },
    locked() { return this.busy || !!this.thread },
    gatewayIdle() { return !this.retired && !this.busy && !this.pending && !this.reading && !this.watching && !this.attaching && !this.operation },
    settings() {
      const names = { mode: '模式', model: '模型', thought_level: '推理强度' }
      return this.config.filter(c => c.options?.length).map(c => ({ ...c,
        label: names[c.category] || c.name || c.id,
        current: c.options.find(opt => opt.value === c.currentValue)?.name || c.currentValue,
      }))
    },
    setting() { return this.settings.find(c => c.id === this.configId) },
    mode() { return this.settings.find(c => c.category === 'mode' || c.id === 'mode') },
    model() { return this.settings.find(c => c.category === 'model' || c.id === 'model') },
    modelLabel() {
      const value = this.model?.current
      if (this.dead || !value) return '模型'
      return this.connected === 'solcode' ? value.split(' / ').at(-1).split(' · ')[0] : value
    },
    sessionOpen() { return this.menu === 'agent' || this.menu === 'config' },
    // Native panels show actions in place of the history list, without DOM coordinates.
    recordView() { return this.nativePanel && this.recordMenu?.row },
    canChoose() { return this.hasAgent && !this.pending && !this.busy && !this.reading && !this.watching },
    percent() { return this.usage ? Math.round(this.usage.used * 100 / this.usage.size) : null },
    usageTitle() {
      if (!this.usage) return !this.connected || this.dead ? '连接后查看上下文占用' : 'Agent 尚未上报上下文占用'
      const {used,size} = this.usage
      return (this.usageSaved || this.dead ? '上次记录' : '已用上下文') + ' ' + used.toLocaleString() + ' / ' + size.toLocaleString() + ' tokens'
    },
    trackingChanges() { return !!(this.busy && !this.operation || this.watching) },
    summaryKey() { return this.thread && !this.showChanges ? [this.thread,this.revision,this.trackingChanges].join('/') : '' },
    allCommands() {
      const commands = new Map(this.commands.map(c => [c.name, c]))
      for (const c of this.extensions?.commands || []) if (!commands.has(c.name)) commands.set(c.name,{name:c.name,description:c.description,hint:'自定义'})
      for (const s of this.extensions?.skills || []) if (!commands.has(s.name)) commands.set(s.name,{name:s.name,description:s.description,hint:'Skill'})
      return [...commands.values()]
    },
    currentPlan() {
      if (!this.busy || this.operation) return null
      const last = this.messages.findLast(m => m.kind === 'plan' || m.kind === 'user')
      return last?.entries?.length ? last : null
    },
    activeAgents() {
      if (!this.busy || this.operation) return []
      const start = this.messages.findLastIndex(m => m.kind === 'user')
      return this.messages.slice(start + 1).filter(m => m.kind === 'subagent' && !['completed','failed','cancelled'].includes(m.status))
    },
    selectedSkills() { return (this.extensions?.skills || []).filter(s => this.skillIds.includes(s.id)) },
    suggestions() {
      if (!/^\/[^\s]*$/.test(this.draft)) return []
      const prefix = this.draft.slice(1).toLowerCase()
      return this.allCommands.filter(c => c.name.toLowerCase().startsWith(prefix))
    },
    tools() { return this.messages.filter(m => m.kind === 'tool').length },
  },
  watch: {
    summaryKey(key) {
      clearTimeout(this.summaryTimer)
      this.summaryRequest++
      if (this.changeSummary?.thread !== this.thread) this.changeSummary = null
      if (key) this.refreshSummary(key, this.summaryRequest)
    },
    selected() {
      this.skillIds = []; this.extensions = null; this.editingExtensions = false
      this.readExtensions()
    },
  },
  async mounted() {
    window.addEventListener('pagehide', this.retire)
    window.addEventListener('focus', this.syncTitle)
    // The desktop lease stops silently when a worker exits. Probe visible
    // idle pages even after the initial capability notifications have settled.
    this.idleProbe = setInterval(() => {
      if (!document.hidden) this.refreshOptions()
    }, 5000)
    window.addEventListener('apla-theme-change', this.reflow)
    document.fonts.addEventListener('loadingdone', this.reflow)
    this.pending = true
    let data
    try {
      data = await this.call('info')
      this.workspace = data.workspace
      this.agents = data.agents
      this.selected = data.preferred || this.agents[0].name
      if (record) {
        const page = await this.call('state', { id: record })
        if (page.title) await this.load(record)
        else if (page.showList) await this.list()
      } else if (currentRecord()) await this.load(currentRecord())
      this.$refs.input?.focus()
    } catch (e) { this.error = e.message; this.dead = !!record } finally { this.pending = false }
    if (this.thread || data?.preferred) this.autoConnect()
    else if (!this.error && !this.history && this.profile?.problem) this.error = this.profile.problem
  },
  beforeUnmount() {
    window.removeEventListener('pagehide', this.retire)
    window.removeEventListener('focus', this.syncTitle)
    window.removeEventListener('apla-theme-change', this.reflow)
    document.fonts.removeEventListener('loadingdone', this.reflow)
    this.retire()
  },
  methods: {
    openEditor(target) { return apla.call('workspace.openEditor', target) },
    async call(name, data = {}) {
      const epoch = this.epoch
      const owner = { window: windowID, instance, folder: this.workspace }
      const result = await apla.call('chat.' + name, { ...owner, thread: this.thread, revision: this.revision, ...data })
      // A suspended page cannot run a JavaScript heartbeat. The desktop
      // owns this lease until reset or page close. Older hosts have no lease.
      if (epoch !== this.epoch) return result
      if (name === 'reset' || name === 'poll' && result.expired || name === 'send' && data.after && !result.after) {
        await stopHeartbeat()
      }
      if ((name === 'connect' || name === 'send') && !releaseWorker && !this.retired) {
        try {
          const release = await apla.keepAlive?.('chat.ping', owner, 'chat.reset')
          if (this.retired || releaseWorker || epoch !== this.epoch) await release?.()
          else releaseWorker = release
        } catch { /* A failed heartbeat registration must not replay a send. */ }
      }
      return result
    },
    setSummary(s) {
      if (s.thread !== this.thread || s.revision !== this.revision) return
      const appeared = !this.changeSummary && s.count
      this.changeSummary = s.count ? s : null
      if (appeared) this.scroll()
    },
    async refreshSummary(key, request) {
      const current = () => !this.retired && this.summaryKey === key && this.summaryRequest === request
      try {
        const s = await this.call('changes', {kind:'conversation', action:'summary'})
        if (current()) this.setSummary(s)
      } catch { /* Older conversations may have no snapshots. Manual review remains available. */ }
      if (current() && this.trackingChanges) {
        this.summaryTimer = setTimeout(() => this.refreshSummary(key, request), 3000)
      }
    },
    revealAgent(agent) {
      const i = this.messages.indexOf(agent)
      const details = this.$refs.feed.querySelector('[data-agent-index="'+i+'"]')
      if (!details) return
      this.follow = false
      if (apla.native) details.dispatchEvent(new Event('reveal'))
      else {
        details.open = true
        details.querySelector('summary').focus({preventScroll:true})
      }
      details.scrollIntoView({block:'start'})
    },
    async readExtensions() {
      const name = this.selected
      this.extensionError = ''
      try {
        const result = await this.call('extensions', {agent:{name}})
        if (name === this.selected) {
          this.extensions = result
          this.skillIds = this.selectedSkills.map(s => s.id)
        }
      } catch (e) { if (name === this.selected) this.extensionError = e.message }
    },
    closeGateway() {
      this.editingGateway=false
      this.$nextTick(()=>this.$refs.input?.focus())
    },
    async savedGateway(saved) {
      this.closeGateway()
      const agent=this.profile
      const solCode=/^solcode(?:\.exe)?$/i.test(agent?.command?.split(/[\\/]/).pop()) &&
        agent.args?.some(arg=>['--acp','-acp','acp'].includes(arg))
      this.notifyEdit(saved.enabled ? '模型网关已保存' : '模型网关已停用')
      if (!solCode || !this.gatewayIdle) return
      const autoApprove=this.autoApprove
      if (this.connected || this.dead) await this.disconnect()
      this.autoApprove=autoApprove
      if (!this.dead && this.gatewayIdle) await this.control('connect',{agent:{name:this.selected}})
    },
    async savedExtensions(options) {
      this.extensions = options; this.editingExtensions = false
      this.skillIds = this.selectedSkills.map(s => s.id)
      this.$refs.input.focus()
      if (!this.locked && this.connected) {
        await this.disconnect()
        this.autoConnect()
      }
    },
    toggleSkill(id) {
      const i = this.skillIds.indexOf(id)
      if (i < 0) this.skillIds.push(id)
      else this.skillIds.splice(i,1)
    },
    escape() {
      if (this.sessionOpen) this.closeSettings()
      else if (this.recordMenu) this.recordMenu = null
      else if (this.editingExtensions || this.showChanges) return
      else if (this.action) this.action = null
      else { this.editor = null; this.menu = false; this.history = null }
    },
    selectOption(value) {
      this.selection = value
      if (this.setting === this.mode) this.configure()
    },
    autoConnect() {
      if (this.retired || this.error || !this.canChoose || this.connected || this.dead || this.history || this.editor) return
      this.retried = false
      this.control('connect', {agent:{name:this.selected}})
    },
    reconnect(expired = false) {
      if (!this.connected || !this.dead || this.retired || (this.retried && !expired)) return
      clearTimeout(this.reconnectTimer)
      const epoch = this.epoch
      this.reconnectTimer = setTimeout(() => {
        if (epoch === this.epoch && !this.retired && this.dead && this.canChoose && !this.history && !this.editor) {
          // Stopping the whole worker is independent of the CLI crash budget.
          this.retried = !expired
          this.control('connect', {agent:{name:this.selected}})
        }
      }, 1200)
    },
    async syncTitle() {
      if (this.dead) this.reconnect()
      else this.refreshOptions()
      const id = this.thread
      if (!id || this.pending || this.reading) return
      try {
        const page = await this.call('state', { id })
        if (this.thread === id) this.savedTitle = page.title
      } catch (e) { if (this.thread === id) this.error = e.message }
    },
    async clearDeleted() {
      this.epoch++; clearTimeout(this.watcher)
      this.watching = this.reading = false
      currentRecord('')
      this.messages = []; this.thread = ''; this.revision = this.before = this.after = 0
      this.savedTitle = ''; this.skillIds = []; this.queue = []; this.clearAttachments(); this.clearConnection()
      // A dedicated page may outlive an old host's failed unregister call.
      this.dead = !!record
      await this.call('reset')
    },
    async change(row, action, value = '') {
      if (this.pending || this.reading) return
      this.pending = true; this.error = ''
      try {
        const result = await this.call('action', { id: row.id, action, value })
        this.action = null; this.recordMenu = null
        if (action === 'fork') {
          this.pending = false
          return await this.choose(result.id)
        }
        if (action === 'delete') {
          this.drafts.delete(row.id)
          if (this.thread === row.id) await this.clearDeleted()
        } else if (this.thread === row.id) this.savedTitle = result.title
        if (this.history) await this.list(action === 'rename' ? this.offset : 0)
      } catch (e) { this.error = e.message }
      finally { this.pending = false }
    },
    async list(offset = 0, archived = this.archived) {
      if (this.busy || this.reading) return
      this.reading = true; this.menu = false; this.recordMenu = null; this.error = ''; this.action = null
      try {
        const rows = await this.call('history', { offset, archived })
        this.archived = archived
        this.history = rows.slice(0, 20); this.offset = offset; this.more = rows.length > 20
      } catch (e) { this.history = null; this.error = e.message }
      finally { this.reading = false }
    },
    showRecordMenu(row, event) {
      if (this.recordMenu?.row === row) { this.recordMenu = null; return }
      if (this.nativePanel) { this.recordMenu = { row }; return }
      const b = event.currentTarget.getBoundingClientRect()
      this.recordMenu = { row, right: innerWidth - b.right, top: Math.max(4, Math.min(b.bottom + 2, innerHeight - 180)) }
    },
    async choose(id) {
      if (this.pending || this.busy || this.reading) return
      this.history = null
      if (id === this.thread && !this.dead) return
      this.pending = true; this.error = ''
      try {
        if (id !== this.thread) {
          await this.call('open', { id })
          return
        }
        if (this.thread || this.connected || this.dead) await this.call('reset')
        await this.load(id)
      } catch (e) { this.error = e.message }
      finally { this.pending = false }
      this.autoConnect()
    },
    rememberDraft() {
      const text=this.recall && this.recall.items[this.recall.index]===this.draft ? this.recall.items.at(-1) : this.draft
      if (text || this.skillIds.length || this.queue.length || this.hasAttachments) {
        this.drafts.set(this.thread, {text, skills:[...this.skillIds], agent:this.selected, queue:this.queue, files:this.attachmentPayload()})
      } else this.drafts.delete(this.thread)
    },
    restoreDraft(id,agent) {
      const saved = this.drafts.get(id)
      this.draft = saved?.text || ''
      this.queue = saved?.queue || []; this.autoSend = false
      this.restoreAttachments(saved?.files)
      this.skillIds = saved?.agent === agent && this.selected === agent ? [...saved.skills] : []
      this.resize()
    },
    async load(id, older = false) {
      clearTimeout(this.watcher)
      const epoch = ++this.epoch
      this.reading = true
      try {
        const data = await this.call('read', { thread: id, before: older ? this.before : 0 })
        if (epoch !== this.epoch) return
        const rows = []
        for (const m of data.messages) appendActivity(rows,m)
        if (older) {
          const feed = this.$refs.feed, height = feed.scrollHeight
          for (const m of this.messages) appendActivity(rows,m)
          this.messageBase -= rows.length - this.messages.length
          this.messages = rows; this.before = data.before
          await this.$nextTick(); feed.scrollTop += feed.scrollHeight - height
          return
        }
        if (id !== this.thread) {
          this.rememberDraft(); this.restoreDraft(id,data.agent)
        }
        currentRecord(id)
        this.thread = id; this.revision = data.revision; this.selected = data.agent
        if (!this.profile) this.error = '此对话缺少 Agent 配置。请在 Agent 设置中恢复同名配置，或新建对话。'
        this.savedTitle = data.title; this.before = data.before; this.messages = rows
        this.clearConnection(); this.elapsed = 0
        this.usage = data.usage || null; this.usageSaved = !!this.usage
        if (!this.watching) this.follow = true
        this.watching = data.busy; this.scroll()
        if (data.busy) this.watcher = setTimeout(() => this.load(id), 1800)
      } catch (e) { this.error = e.message; if (!older) this.dead = true }
      finally { if (epoch === this.epoch) this.reading = false }
      if (epoch === this.epoch && !older) this.autoConnect()
    },
    retire(event) {
      if (event?.persisted || this.retired) return
      this.retired = true
      clearTimeout(this.summaryTimer)
      clearTimeout(this.reconnectTimer)
      clearInterval(this.idleProbe)
      this.epoch++
      clearTimeout(this.watcher)
      clearTimeout(this.optionTimer)
      clearInterval(this.timer)
      // The host may already have closed its RPC bridge. The worker also
      // expires on its own when the document can no longer call it.
      if (releaseWorker || this.busy || this.connected || this.dead || this.pending) this.call('reset').catch(() => {})
    },
    async openAgents() {
      this.menu = 'agent'
      this.focusSession()
      const previous = this.agents
      try {
        const data = await this.call('info')
        if (this.agents === previous) this.updateAgents(data)
      } catch (e) { this.error = e.message }
    },
    updateAgents({agents, preferred}) {
      this.agents = agents
      if (!this.hasAgent && !this.locked && !this.pending) this.selected = preferred || agents[0].name
    },
    removedAgents(data) {
      this.removing = null
      this.updateAgents(data)
      this.notifyEdit('已删除 Agent 配置')
    },
    clearConnection() {
      this.connected = ''; this.after = 0; this.dead = false; this.autoApprove = true
      clearTimeout(this.reconnectTimer)
      clearTimeout(this.optionTimer)
      this.config = []; this.commands = []; this.usage = null; this.usageSaved = false; this.configId = ''
    },
    async disconnect() {
      this.epoch++; this.pending = true
      try {
        await this.call('reset')
        this.clearConnection(); this.error = ''
      } catch (e) { this.dead = true; this.error = e.message }
      finally { this.finish(); this.pending = false }
    },
    async selectAgent(name) {
      this.menu = false
      if (this.locked || this.pending || (name === this.selected && this.connected && !this.dead)) return
      if (this.connected || this.dead) await this.disconnect()
      if (!this.dead) { this.selected = name; this.error = ''; this.autoConnect() }
    },
    openSettings(id = '') {
      this.configId = id; this.selection = null; this.menu = 'config'
      this.focusSession()
      if (!id) this.refreshOptions()
    },
    focusSession(step = 1) {
      this.$nextTick(() => {
        const buttons = [...this.$refs.session?.querySelectorAll('button:enabled') || []]
        const i = buttons.indexOf(document.activeElement)
        buttons[i < 0 ? (step > 0 ? 0 : buttons.length-1) : (i+step+buttons.length)%buttons.length]?.focus()
      })
    },
    closeSettings() {
      this.menu = false
      this.$refs.model.focus()
    },
    async control(operation, data) {
      if (this.operation || this.busy || this.pending || this.reading || this.watching) return
      if (operation === 'connect' && this.dead) {
        await this.disconnect()
        if (this.dead) return
      }
      if (this.retired) return
      const epoch = ++this.epoch
      this.menu = false; this.pending = true; this.error = ''; this.operation = operation
      try {
        const result = await this.call(operation, data)
        if (epoch !== this.epoch) return
        if (operation === 'connect') this.after = result.after
        this.busy = true
        await this.poll(epoch)
      } catch (e) {
        if (epoch !== this.epoch) return
        this.operation = ''; this.error = e.message
        if (operation === 'connect') this.dead = true
      } finally { if (epoch === this.epoch) this.pending = false }
    },
    configure() {
      if (!this.setting || !this.setting.options.some(o => o.value === this.selection)) return
      if (this.setting.currentValue === this.selection) { this.closeSettings(); return }
      this.control('configure', { id: this.setting.id, value: this.selection, after: this.after })
    },
    async openWindow(target = '') {
      if (this.opening) return
      this.menu = false
      this.opening = true
      try {
        await this.call('open', { region: target })
      }
      catch (e) { this.error = e.message }
      finally { this.opening = false }
    },
    edit(a) {
      this.menu = false
      this.error = ''
      this.editor = { name: a?.name || '', command: a?.command || '', args: a?.args?.join('\n') || '' }
    },
    async save() {
      if (this.pending) return
      this.pending = true
      try {
        const a = this.editor
        const agent = { name: a.name.trim(), command: a.command.trim(), args: a.args.split('\n').filter(Boolean) }
        const result = await this.call('save', { agent })
        this.agents = result.agents
        const problem = this.agents.find(a => a.name === agent.name)?.problem
        if (!this.locked && !(problem && this.connected)) {
          if (this.connected || this.dead) await this.disconnect()
          if (this.dead) return
          this.selected = agent.name
        }
        this.editor = null
        this.error = problem ? '配置已保存。' + problem : ''
      } catch (e) { this.error = e.message } finally { this.pending = false }
      this.autoConnect()
    },
    reset() { return this.openWindow(region || 'tab') },
    finish() {
      clearInterval(this.timer)
      this.busy = this.stopping = this.autoSend = false; this.operation = ''; this.pollError = ''; this.installStatus = ''
      this.permissions = []
      for (const item of this.queue) item.id = 0
    },
    async removeQueued(index, edit = false) {
      if (this.pending || this.stopping) return
      const item = this.queue[index], epoch = this.epoch
      if (this.busy && item.id) {
        this.pending = true
        try {
          await this.call('queue', {action:'remove',queueId:item.id})
        } catch (e) {
          if (epoch === this.epoch) this.error = e.message
          return
        } finally { if (epoch === this.epoch) this.pending = false }
      }
      if (epoch !== this.epoch || !this.queue.includes(item)) return
      if (edit && (this.draft || this.skillIds.length || this.hasAttachments || this.attaching)) {
        item.id = 0; this.autoSend = false
        this.error = '消息已撤回。请清空草稿后再移回输入框。'
        return
      }
      this.queue.splice(this.queue.indexOf(item),1)
      if (edit) {
        this.draft = item.text; this.skillIds = item.skills; this.restoreAttachments(item.files)
        this.resize(); this.$refs.input.focus()
      }
    },
    async enqueue(items, epoch) {
      this.queueWriting = this.pending = true
      this.autoSend = true
      try {
        for (const item of items) {
          if (this.stopping || this.retired || epoch !== this.epoch) return
          item.id = ++this.queueSeq
          await this.call('queue', {action:'add',queueId:item.id, text:item.text, skills:item.skills,
            autoApprove:this.autoApprove && item.autoApprove, ...item.files, agent:{name:this.selected}})
        }
      } catch (e) {
        // A lost reply does not prove rejection. Keep the local copy until
        // the worker reports the committed turn. Never retry a queue write.
        if (epoch === this.epoch) { this.autoSend = false; this.error = e.message }
      } finally {
        this.queueWriting = false
        if (epoch === this.epoch) this.pending = false
      }
    },
    async send(queued = false) {
      if (this.operation || this.editingExtensions || this.editingGateway || this.showChanges || this.watching || this.reading || this.pending || !this.hasAgent) return
      const text = queued ? this.queue[0]?.text : this.draft.trim()
      if (!text) return
      if (this.dead || (this.profile?.managed && !this.connected && !this.busy)) {
        await this.control('connect', {agent:{name:this.selected}})
        if (this.dead || !this.connected || this.busy || this.retired || text !== (queued ? this.queue[0]?.text : this.draft.trim())) return
      }
      const skills = queued ? this.queue[0].skills : this.selectedSkills.map(s => s.id)
      const files = queued ? this.queue[0].files : this.attachmentPayload()
      if (!files) return
      if (this.busy) {
        if (this.stopping || queued) return
        if (this.queue.length >= 16) { this.error = '队列最多 16 条'; return }
        const paused = this.queue.length && !this.autoSend
        this.queue.push({text,skills,files,autoApprove:this.autoApprove})
        this.clearAttachments(); this.skillIds = []; this.draft = ''; this.menu = false; this.resize()
        if (!paused) await this.enqueue([this.queue.at(-1)], this.epoch)
        return
      }
      const epoch = ++this.epoch
      this.error = ''; this.menu = false; this.pending = true
      try {
        const sent = await this.call('send', { text, skills, autoApprove: this.autoApprove && (!queued || this.queue[0].autoApprove), ...files, draft: this.thread ? '' : record, after: this.after, agent: { name: this.selected }, refresh: true })
        if (epoch !== this.epoch) return
        if (queued) { this.queue.shift(); this.autoSend = !!this.queue.length }
        else {
          this.skillIds = []; this.clearAttachments()
          if (this.draft.trim() === text) this.draft = ''
        }
        if (!this.thread) this.drafts.delete('')
        this.thread = sent.thread; this.revision = sent.revision; this.after = sent.after
        if (sent.title) this.savedTitle = sent.title
        currentRecord(this.thread)
        this.busy = true; this.retried = false
        this.start = Date.now(); this.elapsed = 0
        this.timer = setInterval(() => { this.elapsed = Math.floor((Date.now()-this.start)/1000) }, 1000)
        this.messages.push({ kind: 'user', text, references:files.references, images:sent.images })
        this.follow = true; this.scroll(); this.resize()
        if (queued && this.queue.length) await this.enqueue([...this.queue], epoch)
        this.poll(epoch)
      } catch (e) {
        this.error = e.message
        if (this.thread || this.connected) this.dead = true
        if (this.connected) {
          // An unacknowledged send may have reached a live worker. Only a
          // confirmed exit permits automatic recovery. Never retry the send.
          try {
            const state = await this.call('poll', {after:this.after})
            if (epoch === this.epoch && state.dead) this.reconnect(state.expired)
          } catch { /* Keep manual recovery available on a lost connection. */ }
        }
      } finally { this.pending = false }
    },
    async poll(epoch) {
      let delay = 300
      try {
        while (this.busy && epoch === this.epoch) {
          // The document may resume with an aborted HTTP request. Retry only
          // the read, using the last acknowledged cursor. Never reset a live
          // worker or replay a prompt because the bridge was unavailable.
          const writing = this.queueWriting, seq = this.queueSeq
          let r
          try {
            r = await this.call('poll', { after: this.after, refresh: true })
          } catch (e) {
            if (epoch !== this.epoch) return
            this.pollError = e.message
            await new Promise(resolve => setTimeout(resolve, delay))
            delay = Math.min(delay * 2, 5000)
            continue
          }
          if (epoch !== this.epoch) return
          delay = 300; this.pollError = ''
          if (r.expired && this.thread && !this.operation) {
            this.error = ''
            this.finish()
            await this.load(this.thread)
            return
          }
          this.after = r.after ?? this.after
          if (r.stopping) { this.stopping = true; this.autoSend = false }
          for (const e of r.events) this.receive(e)
          if (r.events.length || !r.busy) this.scroll()
          this.dead = r.dead
          // A prompt can finish before the enqueue request reaches the worker.
          // Only trust an idle read started after the last queue write settled.
          if (!r.busy && (r.dead || !writing && !this.queueWriting && seq === this.queueSeq)) {
            const canReconnect = this.operation !== 'connect'
            this.finish()
            if (r.dead && canReconnect) this.reconnect(r.expired)
            else if (!r.dead) {
              // Some agents send usage and commands just after the response.
              clearTimeout(this.optionTimer)
              this.optionTimer = setTimeout(async () => {
                await this.refreshOptions()
                if (epoch === this.epoch && (!this.usage || this.usageSaved)) {
                  this.optionTimer = setTimeout(() => this.refreshOptions(), 2000)
                }
              }, 400)
            }
            return
          }
          await new Promise(resolve => setTimeout(resolve, 45))
        }
      } catch (e) {
        if (epoch === this.epoch) {
          this.dead = true; this.error = e.message
          if (this.operation !== 'connect') this.reconnect()
          this.finish()
        }
      }
    },
    receive(e) {
      if (e.kind === 'queued') {
        if (e.revision <= this.revision) return
        this.revision = e.revision; this.start = Date.now(); this.elapsed = 0
        this.stopping = false; this.permissions = []
        const i = this.queue.findIndex(item => item.id === e.queueId)
        if (i >= 0) {
          const [item] = this.queue.splice(i,1)
          this.messages.push({kind:'user',text:item.text,references:item.files.references,images:e.images})
        }
        return
      }
      if (e.kind === 'install') { this.installStatus = e.text; return }
      if (e.kind === 'ready') { this.installStatus = ''; this.connected = e.text || this.selected; return }
      if (e.kind === 'config') {
        this.config = e.config || []; this.selection = null
        return
      }
      if (e.kind === 'commands') { this.commands = e.commands || []; this.commandIndex = 0; return }
      if (e.kind === 'usage') {
        if (e.size > 0 && e.used >= 0) { this.usage = e; this.usageSaved = false }
        return
      }
      if (e.kind === 'config_error' || (e.kind === 'error' && this.operation)) { this.error = e.text; return }
      if (e.kind === 'permission') { this.permissions.push(e); this.showChanges = false; this.menu = false; return }
      if (e.kind === 'done' || e.kind === 'error') this.permissions = []
      if (e.kind === 'done') {
        if (e.text === 'end_turn') return
        e.text = ({ cancelled: '已停止', max_tokens: '已达到输出上限', refused: 'Agent 拒绝了请求' })[e.text] || e.text
      }
      if (e.kind === 'subagent') e.started = this.elapsed
      appendActivity(this.messages,e)
    },
    async cancel() {
      if (!this.busy || this.operation || this.stopping) return
      const {epoch, revision} = this
      this.stopping = true; this.autoSend = false
      try { await this.call('cancel') } catch (e) {
        if (epoch !== this.epoch || revision !== this.revision || !this.busy) return
        this.stopping = false; this.error = e.message
      }
    },
    async answer(p, text) {
      if (p.pending || p !== this.permissions[0]) return
      p.pending = true; this.error = ''
      try {
        await this.call('permission', { id: p.id, text })
        this.permissions = this.permissions.filter(x => x !== p)
      } catch (e) {
        if (p === this.permissions[0]) { this.error = e.message; p.pending = false }
      }
    },
    scroll() {
      if (this.follow) this.$nextTick(() => {
        const el = this.$refs.feed
        if (el && this.follow) el.scrollTop = el.scrollHeight
      })
    },
    reflow() {
      this.resize()
      this.scroll()
    },
    resize() {
      this.$nextTick(() => {
        const el = this.$refs.input
        if (!el?.clientWidth) return
        el.style.height = 'auto'
        el.style.height = el.scrollHeight + 'px'
      })
    },
    async refreshOptions() {
      if (!this.connected || this.dead || this.busy || this.pending || this.reading) return
      const {epoch, after} = this
      try {
        // Agents can announce commands after session/new, while the chat is idle.
        const r = await this.call('poll', {after})
        if (epoch !== this.epoch || after !== this.after) return
        this.after = r.after ?? this.after
        for (const event of r.events) this.receive(event)
        this.dead = r.dead
        if (this.dead) this.reconnect(r.expired)
        // Re-arm after a healthy idle poll, not merely a ready notification.
        // An agent that exits as soon as it connects must not loop forever.
        else this.retried = false
      } catch { /* An optional background probe cannot establish that the worker exited. */ }
    },
    suggest() {
      this.resize(); this.commandIndex = 0
      this.menu = /^\/[^\s]*$/.test(this.draft) && 'commands'
      if (this.draft === '/') this.refreshOptions()
    },
    insertCommand(command) {
      this.draft = '/' + command.name + ' '; this.menu = false
      this.resize(); this.$refs.input.focus()
    },
    key(e) {
      if (e.shiftKey || e.isComposing || e.keyCode === 229) return
      if (this.menu === 'commands' && this.suggestions.length) {
        if (['ArrowUp','ArrowDown'].includes(e.key)) {
          e.preventDefault()
          const n = this.suggestions.length
          this.commandIndex = (this.commandIndex + (e.key === 'ArrowUp' ? -1 : 1) + n) % n
          this.$nextTick(() => this.$refs.commands?.querySelector('[aria-selected=true]')?.scrollIntoView({block:'nearest'}))
          return
        }
        if (e.key === 'Tab' || e.key === 'Enter') {
          e.preventDefault(); this.insertCommand(this.suggestions[this.commandIndex] || this.suggestions[0]); return
        }
      }
      if (e.key === 'Enter') { e.preventDefault(); this.send() }
    },
    async copy(m) {
      try { await copyChatText(m.text); this.copied = m; setTimeout(() => this.copied = null, 1600) }
      catch { this.error = '无法写入剪贴板，请选中文字复制。' }
    },
  },
  template: `
  <main @click="menu = false; recordMenu = null" @keydown.esc="escape" @mousedown.right="keepEditSelection" @contextmenu.prevent="openEditMenu">
    <header>
      <button v-if="region && nativePanel" class="placement" title="在指定位置新建独立对话" aria-label="打开独立对话的位置"
        :disabled="opening" :aria-expanded="menu==='placement'" @click.stop="menu=menu!=='placement' && 'placement'">
        <Icon name="panel"/><span>{{ positions[region] }}</span><Icon name="down"/>
      </button>
      <label v-else-if="region" class="placement" title="在指定位置新建独立对话">
        <Icon name="panel"/><span>{{ positions[region] }}</span><Icon name="down"/>
        <select aria-label="打开独立对话的位置" :disabled="opening"
          @change="openWindow($event.target.value); $event.target.value = ''">
          <option value="" disabled selected>新建对话</option>
          <option v-for="(label, key) in positions" :key="key" :value="key">在{{ label }}新建对话</option>
        </select>
      </label>
      <Icon v-else name="panel"/>
      <span class="title" :title="savedTitle || null">{{ title }}</span>
      <button class="icon-btn top-toggle" title="对话操作" :aria-expanded="menu==='header'" @click.stop="menu=menu!=='header' && 'header'"><Icon name="more"/></button>
      <div class="top-actions" :class="{expanded:menu==='header'}">
        <button class="icon-btn" title="对话历史" :disabled="pending || busy || reading || attaching" @click="list(0,false)"><Icon name="history"/><span>对话历史</span></button>
        <button class="icon-btn" title="新对话" :disabled="pending || reading || opening || attaching" @click="reset"><Icon name="plus"/><span>新对话</span></button>
        <button class="icon-btn" title="新窗口" :disabled="opening" @click="openWindow()"><Icon name="window"/><span>新窗口</span></button>
        <button :disabled="pending" class="icon-btn" title="Agent 设置" @click="edit(profile)"><Icon name="tune"/><span>Agent 设置</span></button>
      </div>
    </header>
    <div class="chat-find card" v-if="finding" @keydown.esc.stop.prevent="closeFind()">
      <input ref="findInput" v-model="findText" aria-label="查找当前对话" placeholder="查找已加载消息" @keydown.enter.prevent="!$event.isComposing && searchChat($event.shiftKey ? -1 : 1)">
      <small role="status">{{ findCount ? (findIndex+1)+'/'+findCount : findText ? '无匹配' : '' }}</small>
      <button class="icon-btn" title="上一条 · Shift+Enter" :disabled="!findCount" @click="searchChat(-1)"><Icon name="down"/></button>
      <button class="icon-btn" title="下一条 · Enter" :disabled="!findCount" @click="searchChat(1)"><Icon name="down"/></button>
      <button class="icon-btn" title="关闭查找 · Esc" @click="closeFind()"><Icon name="close"/></button>
    </div>
    <section class="feed" ref="feed" data-scroll-to-end @scroll="follow = $event.target.scrollHeight - $event.target.scrollTop - $event.target.clientHeight < 48">
      <button v-if="before && !watching" class="quiet" :disabled="busy || reading || pending" @click="load(thread, true)">查看更早的消息</button>
      <div v-if="!messages.length" class="empty">
        <Icon name="agent"/>
        <h1>新对话</h1>
        <div class="folder" :title="workspace"><Icon name="folder"/>{{ folder }}</div>
        <small v-if="connected && !dead" class="connected"><Icon name="check"/>已连接 {{ selected }}</small>
        <button v-if="!busy && (!connected || dead)" :disabled="pending" class="quiet" @click="edit(profile)">配置 Agent</button>
      </div>
      <Transcript :key="thread" :messages="messages" :base="messageBase" :copied="copied" @copy="copy" @error="error=$event"/>
      <div v-if="busy && installStatus" class="progress" role="status"><i></i>{{ installStatus }}</div>
      <div v-else-if="busy && !operation" class="progress" role="status"><i></i>{{ stopping ? '取消中，等待 Agent 收尾' : permissions.length ? '等待确认' : connected ? '正在回复' : '正在连接' }} · {{ elapsed }}秒</div>
      <div v-else-if="watching" class="meta">其他页面正在回复，自动更新中…</div>
      <div v-else-if="messages.length" class="meta"><span v-if="tools">调用 {{ tools }} 个工具</span><span v-if="elapsed"><Icon name="history"/>{{ elapsed }}秒</span><button class="open-changes" v-if="thread" :class="{compact:changeSummary}" @click="showChanges=true"><Icon name="changes"/>文件变更</button></div>
    </section>
    <div v-if="!follow && messages.length" class="jump"><button class="icon-btn" title="回到最新消息" @click="follow=true; scroll()"><Icon name="down"/></button></div>
    <button v-if="changeSummary && !showChanges" class="review-bar change-summary" title="审阅文件变更" @click="showChanges=true">
      <Icon name="changes"/><span>已更改 {{ changeSummary.count }} 个文件</span>
      <b v-if="changeSummary.added" class="added">+{{ changeSummary.added }}</b><b v-if="changeSummary.removed" class="deleted">−{{ changeSummary.removed }}</b>
      <small v-if="changeSummary.truncated">部分</small><Icon name="down"/>
    </button>
    <aside class="activity" v-if="(currentPlan || activeAgents.length) && !permissions.length" aria-label="本轮进度">
      <div v-if="currentPlan" class="plan"><Todo :entries="currentPlan.entries" :elapsed="elapsed"/></div>
      <button v-for="m in activeAgents" class="worker" :key="m.id" :title="'查看子代理 · '+m.text" @click="revealAgent(m)">
        <Icon name="team"/><strong>子代理</strong><span>{{ m.text || m.id }}</span><small>{{ m.status==='pending' ? '等待中' : '运行中' }} · {{ elapsed-m.started }}秒</small><Icon name="down"/>
      </button>
    </aside>
    <aside v-if="queue.length" class="card dock queue">
      <small>{{ autoSend && !stopping ? '当前回复结束后依次发送' : '待发送' }} · {{ queue.length }}</small>
      <div v-for="(item,i) in queue" :key="i">
        <span :title="item.text">{{ item.text }}</span>
        <button class="icon-btn" v-if="!busy && i===0" title="继续发送队列" :disabled="pending || watching" @click="send(true)"><Icon name="send"/></button>
        <button class="icon-btn" title="移回输入框" :disabled="pending || stopping || !!draft || !!skillIds.length || hasAttachments || attaching" @click="removeQueued(i,true)"><Icon name="edit"/></button>
        <button class="icon-btn" title="移除待发送消息" :disabled="pending || stopping" @click="removeQueued(i)"><Icon name="close"/></button>
      </div>
    </aside>
    <Permission v-if="permissions.length && !stopping" :key="revision+':'+permissions[0].id" :request="permissions[0]" :count="permissions.length" :error="error" @answer="answer"/>
    <aside v-if="pollError" class="alert" role="status">正在重试读取回复 · {{ pollError }}</aside>
    <aside v-if="error && !editor && !history" class="alert" role="alert">{{ error }}<button class="icon-btn" title="关闭" @click="error = ''"><Icon name="close"/></button></aside>
    <aside v-if="dead && thread" class="alert">连接已断开<button @click="choose(thread)">重新加载</button><button @click="reset">新对话</button></aside>
    <div class="composer card">
      <AttachmentChips/>
      <div class="skill-chips" v-if="selectedSkills.length">
        <button v-for="skill in selectedSkills" :key="skill.id" :title="'移除 '+skill.name" :disabled="pending" @click="toggleSkill(skill.id)"><Icon name="skill"/><span>{{ skill.name }}</span><Icon name="close"/></button>
      </div>
      <textarea ref="input" v-model="draft" rows="2" :placeholder="stopping ? '取消中，可以继续编辑草稿' : busy && !operation ? '输入消息，回车加入队列' : nativePanel ? '输入消息 · @ 引用文件或文件夹' : '输入消息 · @ 引用文件或文件夹，粘贴图片'" aria-label="消息" @input="suggest" @keydown="key"></textarea>
      <div class="bar">
        <button ref="model" class="model" :title="'会话设置 · '+selected+' · '+modelLabel" :aria-label="modelLabel+'，会话设置'" :disabled="pending || !!operation || reading" :aria-expanded="sessionOpen" @click.stop="sessionOpen ? closeSettings() : openSettings()" @keydown.down.prevent="openSettings()"><span>{{ modelLabel }}</span><Icon name="down"/></button>
        <div class="agent-actions">
          <button v-if="operation==='connect'" class="icon-btn connect" title="取消连接" aria-label="连接中，取消连接" @click="disconnect"><Icon name="stop"/></button>
          <button v-else-if="!busy && (!connected || dead)" class="icon-btn connect" :disabled="!canChoose" :title="(dead ? '重连' : '连接')+' · '+selected" @click="control('connect',{agent:{name:selected}})"><Icon name="connect"/></button>
          <button class="usage" :class="{full:percent>=90}" :title="usageTitle" :aria-label="'上下文窗口 · ' + usageTitle" :aria-expanded="menu==='usage'" @click.stop="menu=menu!=='usage' && 'usage'; if (menu) refreshOptions()">
            <svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="8" opacity=".25"/><circle v-if="usage" cx="10" cy="10" r="8" pathLength="100" :stroke-dasharray="Math.min(percent,100)+' 100'"/></svg>
          </button>
          <button class="icon-btn extras" title="工具与扩展" :disabled="pending || reading" :aria-expanded="menu==='tools' || menu==='skills'" @click.stop="menu=menu!=='tools' && 'tools'; if (menu) refreshOptions()"><Icon name="skill"/></button>
          <button v-if="busy && !operation && draft.trim()" class="icon-btn enqueue" title="加入队列 · Enter" :disabled="pending || stopping || attaching" @click="send()"><Icon name="send"/></button>
          <button v-if="busy && !operation" class="send" :title="stopping ? '取消中' : '停止'" :disabled="stopping" @click="cancel"><Icon name="stop"/></button>
          <button v-else class="send" title="发送 · Enter" :disabled="!draft.trim() || pending || busy || reading || watching || attaching || !hasAgent" @click="send()"><Icon name="send"/></button>
        </div>
      </div>
      <div v-if="menu==='usage'" class="menu card context-detail" @click.stop>
        <strong>上下文窗口<span v-if="usage">{{ percent }}%</span></strong>
        <template v-if="usage">
          <progress :value="usage.used" :max="usage.size" aria-label="上下文占用"></progress>
          <div>已用<span>{{ usage.used.toLocaleString() }} / {{ usage.size.toLocaleString() }} tokens</span></div>
          <div>剩余<span>{{ Math.max(0,usage.size-usage.used).toLocaleString() }} tokens</span></div>
          <small>{{ usageSaved || dead ? '上次记录，等待 Agent 更新' : '按 Agent 最近一次上报计算' }}</small>
        </template>
        <small v-else>{{ usageTitle }}</small>
      </div>
      <div class="menu card tools-menu" v-if="menu==='tools'" @click.stop>
        <button @click.stop="menu='skills'" :disabled="!extensions"><Icon name="skill"/>选择 Skill<span>{{ selectedSkills.length || '' }}</span><Icon name="down"/></button>
        <AttachmentPicker/>
        <button v-if="allCommands.length" :disabled="!!draft" @click.stop="draft='/'; suggest(); $refs.input.focus()"><Icon name="slash"/>命令<span>/</span></button>
        <button v-if="thread" @click="menu=false; showChanges=true"><Icon name="changes"/>文件变更</button>
        <button class="extensions-link" :disabled="!extensions || busy || watching" @click="menu=false; editingExtensions=true"><Icon name="tune"/>提示词、命令与 MCP</button>
        <button class="gateway-link" aria-label="模型网关" :disabled="!gatewayIdle" @click="menu=false; editingGateway=true"><Icon name="connect"/>模型网关</button>
        <template v-if="extensionError"><small role="alert">{{ extensionError }}</small><button @click="readExtensions">重新加载</button></template>
      </div>
      <div v-else-if="menu==='skills'" class="menu card session-options skills" @click.stop>
        <button class="menu-title" @click.stop="menu='tools'"><Icon name="back"/>Skill · 仅下次发送</button>
        <button @click="readExtensions" title="重新读取可用 Skill"><Icon name="refresh"/>刷新 Skill</button>
        <small v-if="extensionError" role="alert">{{ extensionError }}</small>
        <small v-if="skillIds.length>=8">每轮最多选择 8 个 Skill</small>
        <small v-if="!extensions.skills?.length">当前没有可用的 Skill</small>
        <button v-for="s in extensions.skills" :key="s.id" :disabled="skillIds.length>=8 && !skillIds.includes(s.id)" :aria-pressed="skillIds.includes(s.id)" :title="s.id" @click="toggleSkill(s.id)">
          <span>{{ s.name }}<small>{{ s.description }}</small></span><Icon v-if="skillIds.includes(s.id)" name="check"/>
        </button>
      </div>
      <div v-else-if="sessionOpen" ref="session" class="menu card session-options" :class="{choosing:menu==='config' && setting && !dead}" @click.stop @keydown.down.prevent="focusSession()" @keydown.up.prevent="focusSession(-1)">
        <template v-if="menu==='agent'">
          <button class="menu-title" @click="openSettings()"><Icon name="back"/>Agent</button>
          <small v-if="locked">请在新对话或新窗口切换 Agent</small>
          <div v-for="a in agents" :key="a.name" class="item">
            <button :disabled="locked" @click="selectAgent(a.name)"><Icon name="agent"/><span>{{ a.name }}</span><Icon v-if="selected===a.name" name="check"/></button>
            <button class="icon-btn" :title="'编辑 '+a.name" @click="edit(a)"><Icon name="tune"/></button>
            <button v-if="!a.builtin" class="icon-btn failed remove-agent" :title="'删除 '+a.name" @click="removing=[a]"><Icon name="trash"/></button>
          </div>
          <button @click="edit(null)"><Icon name="plus"/>添加 Agent</button>
          <button v-if="customAgents.length" class="failed clear-agents" @click="removing=customAgents"><Icon name="trash"/>清空自定义 Agent</button>
          <button :disabled="opening" @click="openWindow()"><Icon name="window"/>新窗口</button>
        </template>
        <template v-else-if="setting && !dead">
          <button class="menu-title" @click="openSettings()"><Icon name="back"/>{{ setting.label }}</button>
          <div class="choices">
            <small v-if="setting.description">{{ setting.description }}</small>
            <button v-for="opt in setting.options" :key="opt.value" :aria-pressed="opt.value===(selection ?? setting.currentValue)" @click="selectOption(opt.value)">
              <span>{{ opt.name || opt.value }}<small v-if="opt.description">{{ opt.description }}</small></span>
              <Icon v-if="opt.value===(selection ?? setting.currentValue)" name="check"/>
            </button>
          </div>
          <div v-if="setting!==mode" class="actions"><button @click="closeSettings">取消</button><button class="primary" :disabled="selection===null" @click="configure">确认</button></div>
        </template>
        <template v-else>
          <button class="selector" @click="openAgents"><b>Agent</b><span>{{ selected || '选择 Agent' }}</span><Icon name="down"/></button>
          <template v-if="connected && !dead">
            <button v-for="c in settings" :key="c.id" class="setting" :title="c.name" :disabled="!canChoose" @click="openSettings(c.id)"><b>{{ c.label }}</b><span>{{ c.current }}</span><Icon name="down"/></button>
            <small v-if="!model">当前 Agent 暂未提供模型选项</small>
            <button class="approval" role="switch" :aria-checked="autoApprove" :disabled="!canChoose" @click="autoApprove=!autoApprove">免审批<span>{{ autoApprove ? '已开启' : '已关闭' }}</span></button>
            <small>仅本次连接，开启后自动批准工具请求，包括子代理、删除和危险命令。</small>
          </template>
          <button v-else :disabled="!canChoose" @click="control('connect',{agent:{name:selected}})"><Icon name="connect"/>{{ dead ? '重连' : '连接' }}</button>
        </template>
      </div>
      <div v-else-if="menu==='commands' && suggestions.length" class="menu card commands" ref="commands" @click.stop>
        <button v-for="(c,i) in suggestions" :key="c.name" :title="c.description" :aria-selected="i===commandIndex" @click="insertCommand(c)">
          <Icon :name="c.hint==='Skill' ? 'skill' : 'slash'"/><b>/{{ c.name }}</b><span>{{ c.description || c.hint }}</span><small v-if="c.hint && c.description">{{ c.hint }}</small>
        </button>
      </div>
    </div>
    <Changes v-if="showChanges" :key="thread+revision" :call="call" :thread="thread" :revision="revision" :active="trackingChanges" @summary="setSummary" @close="showChanges=false"/>
    <Gateway v-if="editingGateway" :idle="gatewayIdle" :call="call" @close="closeGateway" @saved="savedGateway"/>
    <Extensions v-if="editingExtensions" :agent="selected" :options="extensions" :call="call" @close="editingExtensions=false" @saved="savedExtensions"/>
    <div class="shade" v-if="history" @click.self="history=null">
      <div class="dialog card records" :key="recordView?.id || 'list'" @scroll="!nativePanel && (recordMenu=null)">
        <h2>{{ archived ? '已归档' : '对话历史' }}<button v-if="!action" class="history-filter" :disabled="pending || reading" @click="list(0,!archived)">{{ archived ? '返回历史' : '查看归档' }}</button><button class="icon-btn" title="关闭历史" @click="history=null"><Icon name="close"/></button></h2>
        <p v-if="error" role="alert">{{ error }}</p>
        <div v-if="action">
          <label v-if="action.name==='rename'">重命名<input required v-model="action.value" aria-label="对话标题" @keydown.enter.prevent="!$event.isComposing && change(action.row, action.name, action.value)" /></label>
          <p v-else>删除「{{ action.row.title }}」和全部消息？此操作无法撤销。</p>
          <div class="actions">
            <button type="button" :disabled="pending" @click="action=null; error=''">取消</button>
            <button class="primary" :disabled="pending" @click="change(action.row, action.name, action.value)">{{ action.name==='rename' ? '保存' : '确认删除' }}</button>
          </div>
        </div>
        <template v-else>
          <p v-if="!history.length">{{ archived ? '暂无归档对话' : '暂无更多对话' }}</p>
          <div class="record-row" v-for="row in recordView ? [recordView] : history" :key="row.id" :class="{expanded:recordView}">
            <button v-if="recordView" class="record" title="返回对话列表" @click="recordMenu=null"><Icon name="back"/>{{ row.title }}</button>
            <button v-else class="record" @click="choose(row.id)" :disabled="reading || pending">
              <strong>{{ row.pinned ? '[置顶] ' : '' }}{{ row.title }}</strong><small>{{ row.agent }} · {{ new Date(row.updated).toLocaleString() }}</small>
            </button>
            <button v-if="!recordView" class="icon-btn record-more" title="对话操作" :aria-expanded="recordMenu?.row===row" :disabled="reading || pending" @click.stop="showRecordMenu(row,$event)"><Icon name="more"/></button>
            <div v-if="recordMenu?.row===row" class="menu card record-menu" :style="nativePanel ? null : {top:recordMenu.top+'px',right:recordMenu.right+'px'}">
              <button @click="change(row, row.pinned ? 'unpin' : 'pin')"><Icon name="pin"/>{{ row.pinned ? '取消置顶' : '置顶' }}</button>
              <button @click="action={row,name:'rename',value:row.title}; error=''"><Icon name="edit"/>重命名</button>
              <button @click="change(row,'fork')"><Icon name="fork"/>创建分支</button>
              <button @click="change(row, archived ? 'unarchive' : 'archive')"><Icon name="archive"/>{{ archived ? '恢复归档' : '归档' }}</button>
              <button class="failed" @click="action={row,name:'delete'}; error=''"><Icon name="trash"/>删除</button>
            </div>
          </div>
          <div v-if="!recordView" class="actions"><button v-if="offset" :disabled="pending" @click="list(offset - 20)">上一页</button><button v-if="more" :disabled="pending" @click="list(offset + 20)">下一页</button></div>
        </template>
      </div>
    </div>
    <AgentRemoval v-if="removing" :workspace="workspace" :targets="removing" @close="removing=null" @removed="removedAgents"/>
    <div class="shade" v-if="editor" @click.self="editor=null">
      <div class="dialog card">
        <h2>Agent 设置<button type="button" class="icon-btn" title="关闭设置" @click="editor=null"><Icon name="close"/></button></h2>
        <label>名称<input required v-model="editor.name" placeholder="我的 Agent"></label>
        <label>ACP 程序<input required v-model="editor.command" placeholder="命令名或可执行文件的绝对路径"></label>
        <label>启动参数 · 每行一个<textarea v-model="editor.args" rows="3" placeholder="acp"></textarea></label>
        <small>仅运行可信程序。配置按名称保存并在窗口间共享，参数以明文保存，请勿填写密钥。已有连接保持不变。</small>
        <p v-if="error" role="alert">{{ error }}</p>
        <div class="actions"><button type="button" @click="editor=null">取消</button><button class="primary" :disabled="pending || !editor.name.trim() || !editor.command.trim()" @click="save">保存</button></div>
      </div>
    </div>
    <div v-if="nativePanel && menu==='placement'" class="menu card placement-options" @click.stop>
      <button v-for="(label,key) in positions" :key="key" :disabled="opening" @click="openWindow(key)">在{{ label }}新建对话</button>
    </div>
    <div v-if="editMenu" ref="editMenu" class="menu card chat-edit" role="menu" aria-label="编辑操作"
         :style="{left:editMenu.x+'px',top:editMenu.y+'px'}" @mousedown.prevent @click.stop>
      <button v-for="item in editMenu.items" :key="item.label" role="menuitem" tabindex="-1" :class="{divider:item.divider}"
              :disabled="item.disabled" @click="runEdit(item)">{{ item.label }}<kbd v-if="item.keys">{{ item.keys }}</kbd></button>
    </div>
    <div v-if="editNotice" class="chat-edit-notice card" role="status">{{ editNotice }}</div>
  </main>`,
}
