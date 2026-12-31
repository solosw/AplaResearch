// Match whole path tokens. Never reinterpret parts of web URLs as local files.
const positionSuffix = /(?::(\d+)(?::(\d+))?|#L(\d+)(?:-L?\d+)?)$/i
const picturePath = /\.(?:png|jpe?g|webp|gif)$/i
const documentPath = /\.(?:txt|md|markdown|rst|csv|tsv|jsonl?|ya?ml|toml|xml|go|rs|c|cpp|h|hpp|java|kt|swift|vue|css|sql|diff|patch|pdf|docx|xlsx|pptx|[mc]?jsx?|tsx?|py|rb)$/i
function chatPath(raw, explicit = false) {
  if (!raw || raw.length > 3072) return
  const position = positionSuffix.exec(raw)
  let path = position ? raw.slice(0,position.index) : raw
  const localURI = /^file:\/\/(?:localhost)?\//i.test(path)
  let name = path
  if (explicit || localURI) {
    try { name = decodeURIComponent(path) } catch { return }
    if (!localURI) path = name
  }
  if (localURI) name = name.replace(/^file:\/\/(?:localhost)?/i,'')
  name = name.replace(/^\/?[a-z]:([\\/])/i,'$1')
  if (!name || /^[\\/]$|[\\/]{2}|(?:^|[\\/])\.[^\\/]|[\x00-\x1f\x7f-\x9f<>"|?*#:\u202a-\u202e\u2066-\u2069]/.test(name)) return
  if (!explicit && !localURI) {
    if (/\s[\\/]|[\\/]\s|^(?:[\w-]+\.)+[a-z]{2,}\//i.test(name)) return
    if (/^(?:\d+\/\d+|and\/or|i\/o|读\/写|输入\/输出)$/i.test(name)) return
    if (!picturePath.test(name) && !documentPath.test(name) && !/[\\/]/.test(name)) return
  }
  const target = {path}
  if (position) {
    const line = Number(position[1] || position[3]), column = Number(position[2])
    if (Number.isSafeInteger(line) && line > 0) {
      target.line = line
      if (Number.isSafeInteger(column) && column > 0) target.column = column
    }
  }
  return target
}

function linkedText(text) {
  if (!/[./@\\]/.test(text)) return text
  const parts = []
  let at = 0
  // Consume URLs intact, even when their paths contain parentheses or brackets.
  for (const m of text.matchAll(/(?:[a-z][a-z0-9+.-]*:)?\/\/[^\s<>"'，。；！、（）【】“”‘’：]+|[^\s<>()\[\]{}"'，。；！、（）【】“”‘’：]+/giu)) {
    const label = m[0].replace(/[.,;:!]+$/, '')
    if (label.startsWith('/') && text[m.index-1] === '<') continue
    const token = label.replace(/^@/, '')
    if (/[=,@]/.test(token)) continue
    const target = chatPath(token, label.startsWith('@'))
    if (!target) continue
    if (m.index > at) parts.push(text.slice(at,m.index))
    parts.push(h(PathLink,target,() => label))
    at = m.index + label.length
    if (parts.length >= 128) break
  }
  if (!at) return text
  if (at < text.length) parts.push(text.slice(at))
  return parts
}

const PathLink = {
  inject:['composerHost'], props:['path','line','column'],
  data:() => ({copied:false}),
  methods:{
    async copyPath(e) {
      if (window.getSelection()?.toString()) return
      e.preventDefault(); e.stopPropagation()
      try {
        await copyChatText(this.path)
        this.copied=true
        clearTimeout(this.copyTimer)
        this.copyTimer=setTimeout(()=>this.copied=false,1300)
      } catch { this.composerHost.error='无法复制路径，请选中文字复制。' }
    },
  },
  beforeUnmount() { clearTimeout(this.copyTimer) },
  render() {
    const {path,line,column} = this
    if (picturePath.test(path)) {
      return h(Picture,{key:path,item:{uri:path,name:path},onContextmenu:this.copyPath},this.$slots.default)
    }
    const directory = /[\\/]$/.test(path)
    return h('button',{type:'button',class:['path-link',{directory,copied:this.copied}],title:(directory ? '在文件树中定位' : '在文件编辑器中打开')+' · 右键复制路径\n'+path,
      onContextmenu:this.copyPath,
      onClick:() => this.composerHost.openEditor({path,line,column}).catch(e => this.composerHost.error=e.message)},
      this.$slots.default?.() || path)
  },
}
const LinkedText = { props:['text'], render() { return linkedText(this.text) } }

const Bubble = {
  components:{LinkedText}, props:['text'],
  data:() => ({long:false, expanded:false}),
  mounted() {
    const el = this.$refs.text
    this.observer = new ResizeObserver(() => {
      if (el.clientWidth) this.long = el.clientHeight > 4.25 * parseFloat(getComputedStyle(el).lineHeight)
    })
    this.observer.observe(el)
  },
  beforeUnmount() { this.observer.disconnect() },
  template:'<div :class="{clipped:long && !expanded}"><div ref="text"><LinkedText :text="text"/></div></div>' +
    '<button v-if="long" class="fold-user" :aria-expanded="expanded" @click="expanded=!expanded">{{ expanded ? "收起" : "展开全文" }}<span></span></button>',
}

// Keep image requests out of polling and limit concurrent decodes on long histories.
let loadingPictures = 0
const pendingPictures = new Set()
function fetchPictures() {
  while (loadingPictures < 2 && pendingPictures.size) {
    const view = pendingPictures.values().next().value
    pendingPictures.delete(view)
    loadingPictures++
    view.load().finally(() => { loadingPictures--; fetchPictures() })
  }
}
const Picture = {
  inject:['composerHost','gallery'], props:['item'],
  data:() => ({src:'',failure:''}),
  mounted() {
    this.observer = new IntersectionObserver(entries => {
      if (!entries[0].isIntersecting) { pendingPictures.delete(this); return }
      pendingPictures.add(this); fetchPictures()
    }, {rootMargin:'240px'})
    this.observer.observe(this.$el)
  },
  beforeUnmount() { this.observer.disconnect(); pendingPictures.delete(this) },
  methods:{
    async load() {
      this.observer.disconnect()
      const {uri,id} = this.item
      try {
        const pic = id ? await this.composerHost.call('media',{id}) : await this.composerHost.call('path',{action:'preview',value:uri})
        if (!/^image\/(png|jpeg)$/.test(pic?.mimeType) || !pic.data) throw Error('无法显示图片')
        this.src = 'data:'+pic.mimeType+';base64,'+pic.data
      } catch(e) { this.failure = e.message }
    },
  },
  template:`<span class="picture"><button v-if="src" type="button" title="放大查看" @click="gallery($event.currentTarget.firstElementChild)">
      <img :src="src" :alt="item.name || '图片'" @load="composerHost.scroll"/>
      <span v-if="item.uri" class="picture-caption" :title="item.uri"><slot>{{item.name || item.uri}}</slot></span>
    </button><span v-else class="image-state" :title="failure">{{ failure ? (item.name || "图片") + " · 预览不可用" : "加载图片…" }}</span></span>`,
}

// Gio has no built-in details interaction. Mount the body only on expansion
// so hidden agent output cannot occupy layout space or receive clicks.
const NativeDisclosure = {
  props:['title','initial','plain'],
  data() { return {opened:!!this.initial} },
  render() {
    const label = this.$slots.summary?.() || this.title
    if (!apla.native) return h('details',{open:this.initial},[
      h('summary',{class:{plain:this.plain}},label), this.$slots.default?.(),
    ])
    const toggle = this.plain ? h('div',{class:'fold-label'},label) : h('button',{
      class:'fold-label', type:'button', 'aria-label':this.title, 'aria-expanded':this.opened,
      onClick:() => this.opened=!this.opened,
    },[label,h('span',{class:'fold-arrow'},this.opened ? '⌃' : '⌄')])
    return h('div',{class:'native-disclosure',onReveal:() => this.opened=true},[
      toggle, this.opened && !this.plain ? this.$slots.default?.() : null,
    ])
  },
}

const Resource = {
  components:{PathLink,Picture,LinkedText,NativeDisclosure}, props:['item'],
  computed:{
    path() { return this.item.uri || '' },
    image() { return this.item.id || picturePath.test(this.path) },
    size() { const n = this.item.size; return n ? n < 1024 ? n+' B' : (n/1024).toFixed(1)+' KiB' : this.item.mimeType },
  },
  template:'<span class="resource"><Picture v-if="image" :key="item.id || path" :item="item"/>' +
    '<span v-if="!image" class="resource-name"><PathLink v-if="path" :path="path">{{item.name || path}}</PathLink><span v-else>{{ item.name }}</span><small>{{size}}</small></span></span>' +
    '<NativeDisclosure v-if="item.text" class="resource-text" title="文件内容"><pre><LinkedText :text="item.text"/></pre></NativeDisclosure>',
}

const Gallery = {
  props:['current'], emits:['dismiss','change'],
  data:() => ({note:''}),
  mounted() { this.$refs.viewer.showModal() },
  methods:{
    move(by) {
      const images = [...document.querySelectorAll('.feed .picture img')].filter(i=>i.getClientRects().length)
      const i = images.indexOf(this.current)
      if (i >= 0 && images.length > 1) { this.note=''; this.$emit('change',images[(i+images.length+by)%images.length]) }
    },
    async copy() {
      try {
        const img = this.current, canvas = document.createElement('canvas')
        canvas.width = img.naturalWidth; canvas.height = img.naturalHeight
        canvas.getContext('2d').drawImage(img,0,0)
        const blob = new Promise(resolve => canvas.toBlob(resolve))
        await navigator.clipboard.write([new ClipboardItem({'image/png':blob})])
        this.note='已复制'
      } catch { this.note='复制失败' }
    },
    keys(e) {
      if (e.key === 'ArrowLeft') this.move(-1)
      if (e.key === 'ArrowRight') this.move(1)
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase()==='c') { e.preventDefault(); this.copy() }
    },
  },
  template:'<dialog class="gallery" ref="viewer" aria-label="查看图片" @keydown.stop="keys" @close="$emit(\'dismiss\')" @click.self="$refs.viewer.close()">' +
    '<img :src="current.src" :alt="current.alt" @click="$refs.viewer.close()"><div><button @click="move(-1)" title="上一张">←</button><button @click="copy">{{note || "复制图片"}}</button><button title="下一张" @click="move(1)">→</button><button title="关闭" @click="$refs.viewer.close()">关闭</button></div></dialog>',
}
