// Match whole path tokens. Never reinterpret parts of web URLs as local files.
const positionSuffix = /(?::\d+(?::\d+)?|#L\d+(?:-L?\d+)?)$/i
const picturePath = /\.(?:png|jpe?g|webp|gif)$/i
const documentPath = /\.(?:txt|md|markdown|rst|csv|tsv|jsonl?|ya?ml|toml|xml|go|rs|c|cpp|h|hpp|java|kt|swift|vue|css|sql|diff|patch|pdf|docx|xlsx|pptx|[mc]?jsx?|tsx?|py|rb)$/i
function chatPath(raw, explicit = false) {
  let path = raw.replace(positionSuffix, '')
  if (!path || path.length > 3072 || /[\x00-\x1f<>"|?*#]/.test(path)) return ''
  if (/^file:\/\/(?:localhost)?\//i.test(path)) return path
  if (/^[a-z][a-z0-9+.-]*:/i.test(path) && !/^[a-z]:[\\/]/i.test(path)) return ''
  if (explicit) {
    try { path = decodeURIComponent(path) } catch { return '' }
  }
  if (/^(?:[a-z]:)?[\\/]{2}|(?:^|[\\/])\.[^\\/]|[\x00-\x1f<>"|?*#]/i.test(path)) return ''
  if (!explicit && !picturePath.test(path) && !documentPath.test(path) && !/^.+[\\/]$/.test(path)) return ''
  return path
}

function linkedText(text) {
  if (!/[./]/.test(text)) return text
  const parts = []
  let at = 0
  for (const m of text.matchAll(/[^\s<>()\[\]{}"'，。；！、（）【】“”‘’：]+/gu)) {
    const label = m[0].replace(/[.,;:!]+$/, '')
    const path = chatPath(label.replace(/^@/, ''))
    if (!path || /[=,@]/.test(path)) continue
    if (m.index > at) parts.push(text.slice(at,m.index))
    parts.push(h(PathLink,{path},() => label))
    at = m.index + label.length
    if (parts.length >= 128) break
  }
  if (!at) return text
  if (at < text.length) parts.push(text.slice(at))
  return parts
}

const PathLink = {
  inject:['composerHost'], props:['path'],
  data:() => ({copied:false}),
  methods:{
    async copyPath(e) {
      if (window.getSelection()?.toString()) return
      e.preventDefault()
      try {
        await navigator.clipboard.writeText(this.path)
        this.copied=true
        clearTimeout(this.copyTimer)
        this.copyTimer=setTimeout(()=>this.copied=false,1300)
      } catch { this.composerHost.error='无法复制路径，请选中文字复制。' }
    },
  },
  beforeUnmount() { clearTimeout(this.copyTimer) },
  render() {
    const path = this.path
    return h('button',{type:'button',class:['path-link',{copied:this.copied}],title:'点击用默认应用打开 · 右键复制路径\n'+path,
      onContextmenu:this.copyPath,
      onClick:() => this.composerHost.openDocument(path).catch(e => this.composerHost.error=e.message)},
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
  template:'<span class="picture"><button v-if="src" type="button" title="放大查看" @click="gallery($event.currentTarget.firstElementChild)"><img :src="src" :alt="item.name || \'图片\'" @load="composerHost.scroll"/></button>' +
    '<span v-else class="image-state" :title="failure">{{ failure ? (item.name || "图片") + " · 预览不可用" : "加载图片…" }}</span></span>',
}

const Resource = {
  components:{PathLink,Picture,LinkedText}, props:['item'],
  computed:{
    path() { return this.item.uri || '' },
    image() { return this.item.id || picturePath.test(this.path) },
    size() { const n = this.item.size; return n ? n < 1024 ? n+' B' : (n/1024).toFixed(1)+' KiB' : this.item.mimeType },
  },
  template:'<span class="resource"><Picture v-if="image" :key="item.id || path" :item="item"/>' +
    '<span v-if="path || !image" class="resource-name"><PathLink v-if="path" :path="path">{{item.name || path}}</PathLink><span v-else>{{ item.name }}</span><small>{{size}}</small></span></span>' +
    '<details v-if="item.text" class="resource-text"><summary>文件内容</summary><pre><LinkedText :text="item.text"/></pre></details>',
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
