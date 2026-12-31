const attachmentImageLimit = 512 * 1024

// Reject oversized input before allocating a decoded bitmap. Only inspect the
// PNG header or JPEG frame marker, never pass arbitrary clipboard URLs to img.
async function attachmentImage(file, budget) {
  if (!['image/png', 'image/jpeg'].includes(file.type) || file.size > 12 * 1024 * 1024) throw Error('请选择 12 MiB 以内的 PNG 或 JPEG 图片')
  const view = new DataView(await file.slice(0, 256 * 1024).arrayBuffer())
  let width = 0, height = 0
  if (file.type === 'image/png' && view.byteLength >= 24 && view.getUint32(0) === 0x89504e47 && view.getUint32(4) === 0x0d0a1a0a) {
    width = view.getUint32(16); height = view.getUint32(20)
  } else if (file.type === 'image/jpeg' && view.byteLength > 2 && view.getUint16(0) === 0xffd8) {
    let i = 2
    while (i + 9 < view.byteLength && view.getUint8(i) === 255) {
      const marker = view.getUint8(i + 1)
      if (marker === 255) { i++; continue }
      if ([192,193,194].includes(marker)) { height = view.getUint16(i + 5); width = view.getUint16(i + 7); break }
      const size = view.getUint16(i + 2)
      if (size < 2 || marker === 218) break
      i += size + 2
    }
  }
  if (!width || !height) throw Error('无法识别图片格式')
  if (width * height > 16 * 1024 * 1024 || Math.max(width,height) > 8192) throw Error('原图像素过多，请先缩小图片')
  const bitmap = await createImageBitmap(file)
  const canvas = document.createElement('canvas')
  try {
    const ctx = canvas.getContext('2d')
    for (let side = 1568; side >= 196; side = Math.floor(side * .75)) {
      const scale = Math.min(1, side / Math.max(bitmap.width, bitmap.height))
      canvas.width = Math.max(1, Math.round(bitmap.width * scale))
      canvas.height = Math.max(1, Math.round(bitmap.height * scale))
      if (side === 1568 && file.type === 'image/png') {
        ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
        const png = canvas.toDataURL('image/png').split(',')[1]
        if (png && png.length <= budget) return { mimeType: 'image/png', data: png }
      }
      ctx.fillStyle = 'white'; ctx.fillRect(0, 0, canvas.width, canvas.height)
      ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
      const jpeg = canvas.toDataURL('image/jpeg', .84).split(',')[1]
      if (jpeg && jpeg.length <= budget) return { mimeType: 'image/jpeg', data: jpeg }
    }
    throw Error('图片总大小超限，请移除部分图片')
  } finally { bitmap.close(); canvas.width = canvas.height = 0 }
}

const AttachmentPicker = {
  inject: ['composerHost'],
  template: `<button type="button" @click.stop="composerHost.insertReference()" :disabled="composerHost.attachmentRefs.length>=6">
    <svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 3h9l5 5v13H5z M14 3v6h5 M8 13h8 M8 17h6"/></svg>引用文件或文件夹<span>@</span>
  </button>
  <button v-if="!apla.native" type="button" @click.stop="composerHost.chooseImages()" :disabled="composerHost.attaching || composerHost.attachmentImages.length>=4">
    <svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 4h18v16H3z M3 17l5-5 4 4 4-6 5 6 M9 8a1 1 0 1 0 0 .01"/></svg>添加图片<span>PNG / JPEG</span>
  </button>`,
}
const AttachmentChips = {
  inject: ['composerHost'],
  computed: { host() { return this.composerHost } },
  template: `<input type="file" class="attachment-input" hidden multiple accept="image/png,image/jpeg" @change="host.addImages($event.target.files); $event.target.value=''"/>
  <div class="attachment-chips" v-if="host.hasAttachments || host.attaching">
    <button type="button" v-for="(path,i) in host.attachmentRefs" :key="path" :title="'移除引用 '+path+(path.endsWith('/') ? ' · 仅发送路径' : '')" :disabled="host.pending" @click="host.attachmentRefs.splice(i,1)"><span>@{{ path }}</span>×</button>
    <button type="button" v-for="(pic,i) in host.attachmentImages" :key="i" :title="'移除图片 '+(i+1)" :disabled="host.pending || host.attaching" @click="host.attachmentImages.splice(i,1)"><img :src="'data:'+pic.mimeType+';base64,'+pic.data" alt="图片预览"/>×</button>
    <small v-if="host.attaching" role="status">正在处理图片…</small>
  </div>
  <div v-if="host.attachmentQuery && !host.menu" class="attachment-list menu card" role="listbox" aria-label="引用工作区文件或文件夹" @mousedown.prevent @click.stop>
    <small v-if="host.attachmentQuery.loading">正在查找文件和文件夹…</small>
    <small v-else-if="!host.attachmentFiles.length">未找到可引用的文件或文件夹</small>
    <button type="button" role="option" v-for="(path,i) in host.attachmentFiles" :key="path" :title="path.endsWith('/') ? path+' · 仅发送路径' : path" :aria-selected="i===host.attachmentIndex" @click="host.pickReference(path)">
      <svg v-if="path.endsWith('/')" class="icon" viewBox="0 0 24 24" aria-label="文件夹"><path d="M3 5h7l2 2h9v12H3z"/></svg>
      <b>{{ path.slice(path.lastIndexOf('/',path.length-2)+1) }}</b><span>{{ path.slice(0,path.lastIndexOf('/',path.length-2)+1) }}</span></button>
  </div>
  <div class="attachment-drop" role="status" v-if="host.attachmentDrag">{{ host.attachmentDrag }}</div>`,
}

const attachments = {
  components: { AttachmentPicker, AttachmentChips },
  provide() { return { composerHost: this } },
  data: () => ({ attachmentRefs: [], attachmentImages: [], attaching: false, attachmentEpoch: 0, attachmentDrag: '', unsubscribeDrag: null,
    attachmentQuery: null, attachmentIndex: 0, attachmentFiles: [], attachmentTimer: null }),
  computed: { hasAttachments() { return !!(this.attachmentRefs.length || this.attachmentImages.length) } },
  mounted() {
    const input = this.$refs.input
    input.addEventListener('input', this.lookupReference)
    input.addEventListener('keydown', this.referenceKey, true)
    input.addEventListener('blur', this.closeReferences)
    input.addEventListener('paste', this.pasteImages)
    this.unsubscribeDrag = apla.onDrag?.(this.onAttachmentDrag)
    if (!this.unsubscribeDrag) {
      // Older hosts have no page drag bridge. Listen only once per document.
      const types = ['dragover','dragleave','drop']
      for (const type of types) document.addEventListener(type, this.dropImages)
      this.unsubscribeDrag = () => { for (const type of types) document.removeEventListener(type, this.dropImages) }
    }
  },
  beforeUnmount() {
    this.clearAttachments()
    this.unsubscribeDrag()
    const input = this.$refs.input
    input.removeEventListener('input', this.lookupReference)
    input.removeEventListener('keydown', this.referenceKey, true)
    input.removeEventListener('blur', this.closeReferences)
    input.removeEventListener('paste', this.pasteImages)
  },
  methods: {
    attachmentPayload() {
      if (this.attaching) { this.error = '请等待图片处理完成'; return null }
      const payload = { references: [...this.attachmentRefs], images: this.attachmentImages.map(pic => ({ ...pic })) }
      if (this.hasAttachments) {
        // Go's JSON encoder also escapes these characters on the session relay.
        const wire = JSON.stringify({ ...payload, text: this.draft }).replace(/[<>&\u2028\u2029]/g, '000000')
        if (new TextEncoder().encode(wire).length > 900 * 1024) { this.error = '消息与附件过大，请缩短消息或移除部分附件'; return null }
      }
      return payload
    },
    restoreAttachments(payload) {
      this.clearAttachments()
      this.attachmentRefs = [...(payload?.references || [])]
      this.attachmentImages = (payload?.images || []).map(pic => ({ ...pic }))
    },
    clearAttachments() {
      this.attachmentEpoch++; this.attaching = false; this.attachmentDrag = ''
      this.attachmentRefs = []; this.attachmentImages = []; this.closeReferences()
    },
    chooseImages() {
      this.menu = false
      this.$refs.input.closest('.composer').querySelector('.attachment-input').click()
    },
    pasteImages(event) {
      if (event.clipboardData?.getData('text/plain')) return
      const files = Array.from(event.clipboardData?.files || []).filter(f => f.type.startsWith('image/'))
      if (files.length) { event.preventDefault(); this.addImages(files) }
    },
    dropImages(event) {
      if (event.type === 'dragleave') {
        if (!document.contains(event.relatedTarget)) this.attachmentDrag = ''
        return
      }
      const data = event.dataTransfer
      if (data && this.onAttachmentDrag({source:'browser',phase:event.type === 'drop' ? 'drop' : 'over',types:data.types,files:data.files})) {
        event.preventDefault(); event.stopPropagation()
      }
    },
    onAttachmentDrag({phase,source,types,items,files}) {
      if (phase === 'leave' || phase === 'cancel') {
        this.attachmentDrag = ''
        return true
      }
      if (!types.includes('Files')) return false
      if (phase === 'enter' || phase === 'over') {
        this.attachmentDrag = source === 'browser' ? '松开以添加 PNG / JPEG 图片' : '松开以 @ 引用文件或文件夹'
        return true
      }
      this.attachmentDrag = ''
      if (phase !== 'drop') return false
      if (this.pending || this.reading || this.attaching) {
        this.error = '请等待当前操作完成后再拖入'
        return true
      }
      this.menu = false; this.closeReferences()
      if (source === 'browser') {
        const images = Array.from(files || []).filter(f => ['image/png','image/jpeg'].includes(f.type))
        if (!images.length || images.length !== files.length) this.error = '浏览器拖入仅支持 PNG 或 JPEG 图片。请从工作区文件树拖入文本文件或文件夹。'
        if (images.length) this.addImages(images, true)
      } else {
        const refs = new Set(this.attachmentRefs)
        const warnings = new Set()
        if (!items?.length) warnings.add('未识别到工作区文件或文件夹')
        for (const {kind,path,size,mime} of items || []) {
          const directory = kind === 'directory'
          const ref = directory ? path+'/' : path
          if ((!directory && kind !== 'file') || !path || /[\\:]/.test(path) || path.split('/').some(part => !part || part.startsWith('.'))) warnings.add('请拖入当前工作区内的非隐藏文件或文件夹')
          else if (!directory && mime?.startsWith('image/')) warnings.add('图片请使用「添加图片」或粘贴')
          else if (!directory && size > 64 * 1024) warnings.add('只能引用 64 KiB 以内的文本文件')
          else if (refs.size >= 6 && !refs.has(ref)) warnings.add('每条消息最多引用 6 个文件或文件夹')
          else refs.add(ref)
        }
        this.attachmentRefs = [...refs]
        if (warnings.size) this.error = [...warnings].join('。')
      }
      return true
    },
    async addImages(list, dropped = false) {
      const files = Array.from(list)
      if (this.attaching || this.pending || !files.length) return
      const epoch = this.attachmentEpoch
      if (files.length + this.attachmentImages.length > 4) { this.error = '每条消息最多添加 4 张图片'; return }
      this.attaching = true; this.closeReferences()
      try {
        const images = [...this.attachmentImages]
        for (const file of files) {
          const budget = attachmentImageLimit - images.reduce((n,pic) => n + pic.data.length, 0)
          const ready = await attachmentImage(file, budget)
          if (epoch !== this.attachmentEpoch) return
          if (!dropped || !images.some(pic => pic.data === ready.data)) images.push(ready)
        }
        this.attachmentImages = images
      } catch (e) { if (epoch === this.attachmentEpoch) this.error = e.message }
      finally { if (epoch === this.attachmentEpoch) this.attaching = false }
    },
    closeReferences() {
      clearTimeout(this.attachmentTimer); this.attachmentQuery = null; this.attachmentFiles = []; this.attachmentIndex = 0
    },
    insertReference() {
      this.menu = false
      const input = this.$refs.input
      input.focus()
      const prefix = input.value.slice(0, input.selectionStart)
      input.setRangeText(prefix && !/\s$/.test(prefix) ? ' @' : '@', input.selectionStart, input.selectionEnd, 'end')
      input.dispatchEvent(new Event('input',{bubbles:true}))
    },
    lookupReference(event) {
      this.closeReferences()
      const input = this.$refs.input, end = input.selectionEnd
      if (event.isComposing || input.selectionStart !== end) return
      const match = /(?:^|\s)@([^\s@]{0,160})$/u.exec(input.value.slice(0,end))
      if (!match) return
      this.menu = false
      this.attachmentQuery = { start: end - match[1].length - 1, end, text: input.value, loading: true }
      const query = this.attachmentQuery
      this.attachmentTimer = setTimeout(async () => {
        try {
          const r = await this.call('references',{value:match[1]})
          if (this.attachmentQuery !== query) return
          this.attachmentFiles = r.files.filter(path => !this.attachmentRefs.includes(path))
          query.loading = false
        } catch (e) { if (this.attachmentQuery === query) { this.closeReferences(); this.error = e.message } }
      },120)
    },
    pickReference(path) {
      const input = this.$refs.input, q = this.attachmentQuery
      if (!q || q.text !== input.value || !this.attachmentFiles.includes(path)) return
      if (this.attachmentRefs.length >= 6) { this.error = '每条消息最多引用 6 个文件或文件夹'; return }
      this.attachmentRefs.push(path); this.closeReferences()
      input.setRangeText('', q.start, q.end, 'end'); this.draft = input.value
      this.resize(); input.focus()
    },
    referenceKey(e) {
      const q = this.attachmentQuery
      if (!q || this.menu || e.isComposing || e.keyCode === 229 || e.shiftKey) return
      if (['ArrowLeft','ArrowRight','Home','End'].includes(e.key) || e.target.selectionEnd !== q.end) { this.closeReferences(); return }
      if (!['ArrowUp','ArrowDown','Escape','Tab','Enter'].includes(e.key)) return
      const n = this.attachmentFiles.length
      if (!n && !q.loading && e.key !== 'Escape') { this.closeReferences(); return }
      e.preventDefault(); e.stopImmediatePropagation()
      if (e.key === 'Escape') { this.closeReferences(); return }
      if (!n) return
      if (e.key === 'Enter' || e.key === 'Tab') { this.pickReference(this.attachmentFiles[this.attachmentIndex]); return }
      this.attachmentIndex = (this.attachmentIndex + (e.key === 'ArrowUp' ? -1 : 1) + n) % n
      this.$nextTick(() => this.$el.querySelector('.attachment-list [aria-selected=true]')?.scrollIntoView({ block: 'nearest' }))
    },
  },
}
