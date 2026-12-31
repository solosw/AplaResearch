// Clipboard commands run only from explicit user actions and stay in this page.
async function copyChatText(text) {
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    // Some embedded views support the user-activated copy command but not
    // navigator.clipboard. Supply plain text without disturbing the selection.
    let written=false
    const copy = event => {
      event.clipboardData.setData('text/plain', text)
      event.preventDefault()
      written=true
    }
    document.addEventListener('copy', copy, true)
    try {
      if (!document.execCommand('copy') || !written) throw Error('无法复制，请选中文字后使用系统复制快捷键。')
    } finally { document.removeEventListener('copy', copy, true) }
  }
}

function chatField(target) {
  if (target instanceof HTMLTextAreaElement) return true
  if (!(target instanceof HTMLInputElement)) return false
  return ['text','search','url','tel'].includes(target.type) ||
    (target.type==='password' && !!target.closest('dialog.gateway'))
}

function replaceChatSelection(input, text) {
  input.focus({preventScroll:true})
  // Native edits preserve the undo stack and fire input for v-model and @ references.
  if (document.execCommand(text ? 'insertText' : 'delete', false, text)) return
  input.setRangeText(text, input.selectionStart, input.selectionEnd, 'end')
  input.dispatchEvent(new Event('input', {bubbles:true}))
}

// Only invoked by a paste action. Never prefetch clipboard data on focus or menu open.
async function readChatClipboard(images) {
  const clipboard = navigator.clipboard
  if (clipboard?.read && (images || !clipboard.readText)) {
    try {
      const items = await clipboard.read()
      const plain = items.find(item=>item.types.includes('text/plain'))
      if (plain) {
        const text = await (await plain.getType('text/plain')).text()
        if (text) return {text}
      }
      if (images) {
        const item = items.find(item=>item.types.includes('image/png') || item.types.includes('image/jpeg'))
        if (item) {
          const type = item.types.includes('image/png') ? 'image/png' : 'image/jpeg'
          const name = type==='image/png' ? '粘贴图片.png' : '粘贴图片.jpg'
          return {image:new File([await item.getType(type)],name,{type})}
        }
      }
      if (plain || !clipboard.readText) return {}
    } catch (err) {
      // Some browsers expose read() but only allow plain-text reads.
      if (!clipboard.readText) throw err
    }
  }
  return {text:await clipboard.readText()}
}

const chatModifier = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl+'
const chatEditing = {
  data: () => ({ editMenu:null, editNotice:'', finding:false, findText:'', findIndex:0, findCount:0 }),
  mounted() {
    document.addEventListener('keydown',this.editKeys,true)
    document.addEventListener('pointerdown',this.dismissEdit,true)
    window.addEventListener('resize',this.dismissEdit)
    window.addEventListener('blur',this.dismissEdit)
  },
  // showModal makes everything outside the dialog inert, regardless of z-index.
  // Return the overlays to their Vue anchors before the next DOM patch.
  beforeUpdate() {
    if (!this.editAnchors) return
    for (const [anchor,node] of this.editAnchors) anchor.replaceWith(node)
    this.editAnchors=null
  },
  updated() {
    if (!this.editingGateway || !(this.editMenu || this.editNotice)) return
    const dialog=this.$el.querySelector('dialog.gateway[open]')
    if (!dialog) return
    this.editAnchors=[]
    for (const node of this.$el.querySelectorAll(':scope > .chat-edit, :scope > .chat-edit-notice')) {
      const anchor=document.createComment('edit')
      node.replaceWith(anchor)
      dialog.append(node)
      this.editAnchors.push([anchor,node])
    }
  },
  beforeUnmount() {
    document.removeEventListener('keydown',this.editKeys,true)
    document.removeEventListener('pointerdown',this.dismissEdit,true)
    window.removeEventListener('resize',this.dismissEdit)
    window.removeEventListener('blur',this.dismissEdit)
    this.closeFind(false)
    clearTimeout(this.editTimer)
  },
  watch: {
    thread() { this.recall=null; this.editMenu=null; this.closeFind(false); this.editNotice='' },
    editingGateway() { this.editMenu=null; this.editNotice='' },
    selected() { this.recall=null },
    draft(text) { if (this.recall && this.recall.items[this.recall.index]!==text) this.recall=null },
    findText() { this.findIndex=0; this.searchChat() },
  },
  methods: {
    notifyEdit(text) {
      this.editNotice=text
      clearTimeout(this.editTimer)
      this.editTimer=setTimeout(()=>this.editNotice='',2200)
    },
    dismissEdit(e) {
      if (e.target===window || !this.$refs.editMenu?.contains(e.target)) this.editMenu=null
    },
    async runEdit(item) {
      if (item.disabled) return
      this.editMenu=null
      try { await item.run() }
      catch (e) { this.notifyEdit(e.message || '操作失败，请使用系统快捷键。') }
    },
    async pasteChat(input,valid) {
      if (!valid()) return
      let data
      try {
        data = await readChatClipboard(input===this.$refs.input)
      } catch {
        if (!valid()) return
        // Let the focused page perform a native paste when it permits one.
        try { if (document.execCommand('paste')) return } catch {}
        throw Error('无法读取剪贴板，请按 '+chatModifier+'V 粘贴。')
      }
      if (!valid()) return
      if (data.image) this.addImages([data.image])
      else if (data.text) replaceChatSelection(input,data.text)
      else this.notifyEdit('剪贴板中没有可粘贴的内容。')
    },
    insertChat(text,quote=false) {
      const input=this.$refs.input
      // A reply must never replace existing draft text, even if it was selected.
      const end=input.value.length
      input.setSelectionRange(end,end)
      if (quote) text=text.replace(/\r\n?/g,'\n').split('\n').map(line=>'> '+line).join('\n')+'\n\n'
      replaceChatSelection(input, (end && !input.value.endsWith('\n') ? '\n' : '')+text)
      input.scrollTop=input.scrollHeight
    },
    recallMessage(step,allowDraft=false) {
      const input=this.$refs.input
      if (this.menu || this.reading || this.hasAttachments || this.attachmentQuery) return false
      let state=this.recall
      if (state && state.items[state.index]!==input.value) state=this.recall=null
      if (!state) {
        if (step>0 || input.value && !allowDraft) return false
        const items=this.messages.filter(m=>m.kind==='user' && m.text).map(m=>m.text)
        if (!items.length) return false
        state={items,index:items.length}
        items.push(input.value)
      }
      const next=state.index+step
      if (next<0) return true
      state.index=next
      input.select()
      replaceChatSelection(input,state.items[next])
      this.menu=false
      this.closeReferences()
      this.recall=next===state.items.length-1 ? null : state
      return true
    },
    canEditTarget(target) {
      const dialog=target.closest('dialog')
      if (!dialog) return !this.editingGateway
      return dialog.matches('.gateway[open]') && chatField(target) && !target.matches(':disabled')
    },
    keepEditSelection(e) {
      // Browsers can collapse a selection before contextmenu fires.
      const target=e.target
      if (!this.canEditTarget(target)) return
      if (chatField(target)) {
        if (target===document.activeElement && target.selectionStart!==target.selectionEnd) e.preventDefault()
      } else {
        const selection=window.getSelection()
        if (this.$refs.feed.contains(target) && !selection.isCollapsed && this.$refs.feed.contains(selection.anchorNode)) e.preventDefault()
      }
    },
    openEditMenu(e) {
      const target=e.target
      if (target.closest('.chat-edit') || !this.canEditTarget(target)) return
      const items=[]
      const add=(label,run,key='',disabled=false,divider=false)=>items.push({label,run,keys:key && chatModifier+key,disabled,divider})
      const copy=async text=>{ await copyChatText(text); this.notifyEdit('已复制') }
      const input=chatField(target) ? target : null
      const feed=this.$refs.feed
      const inFeed=feed.contains(target)
      if (input) {
        input.focus({preventScroll:true})
        const {value,selectionStart:start,selectionEnd:end}=input
        const selected=value.slice(start,end)
        const editable=!input.disabled && !input.readOnly
        const thread=this.thread, epoch=this.epoch
        const valid=()=>input.isConnected && document.activeElement===input && !input.matches(':disabled') && !input.readOnly &&
          this.thread===thread && this.epoch===epoch &&
          input.value===value && input.selectionStart===start && input.selectionEnd===end
        const command=name=>()=>{ if (valid()) document.execCommand(name) }
        if (editable) {
          add('撤销',command('undo'),'Z',!document.queryCommandEnabled('undo'))
          add('重做',command('redo'),'Shift+Z',!document.queryCommandEnabled('redo'))
          add('剪切',async()=>{ await copyChatText(selected); if (valid()) replaceChatSelection(input,'') },'X',!selected,true)
        }
        add('复制',()=>copy(selected),'C',!selected)
        if (editable) {
          add('粘贴',()=>this.pasteChat(input,valid),'V')
          add('删除',()=>{ if (valid()) replaceChatSelection(input,'') },'',!selected)
        }
        add('全选',()=>input.select(),'A',!value,true)
      } else {
        const selection=window.getSelection()
        const selected=selection?.rangeCount && (!inFeed || feed.contains(selection.anchorNode)) ? selection.toString() : ''
        if (selected) add('复制',()=>copy(selected),'C')
        const article=target.closest('article[data-message]')
        const message=article && this.messages[Number(article.dataset.message)]
        const code=target.closest('.md-code')?.querySelector('code') || target.closest('pre,code')
        const url=target.closest('button.md-link')?.title
        if (code) add('复制代码',()=>copy(code.textContent))
        if (url) add('复制链接',()=>copy(url))
        if (message) {
          const raw=message.kind==='subagent' ? message.detail : message.text
          if (raw) {
            const markdown=message.kind==='text' || message.kind==='subagent'
            add(markdown ? '复制原始 Markdown' : '复制消息',()=>copy(raw))
            if (!selected) add('引用回复',()=>this.insertChat(raw,true),'',this.reading,true)
            if (message.kind==='user') add('重新编辑',()=>this.insertChat(raw),'',this.reading)
          }
        }
        if (inFeed && selected) add('引用选中文字',()=>this.insertChat(selected,true),'',this.reading,true)
        if (inFeed && this.messages.length) {
          const conversation=this.messages.filter(m=>(m.kind==='user' || m.kind==='text') && m.text)
          if (conversation.length) add('复制已加载的对话',()=>copy(conversation.map(m=>
            (m.kind==='user' ? '## 我' : '## 助手')+'\n\n'+m.text).join('\n\n')),'',false,true)
          add('全选',()=>selection.selectAllChildren(feed),'A')
          if (feed.scrollHeight>feed.clientHeight) {
            const questions=Array.from(feed.querySelectorAll('article.user'))
            const anchor=article?.getBoundingClientRect().top ?? e.clientY
            const previous=questions.findLast(q=>q.getBoundingClientRect().top<anchor-1)
            const next=questions.find(q=>q.getBoundingClientRect().top>anchor+1)
            const jump=node=>{this.follow=false;node.scrollIntoView({block:'start'})}
            if (previous) add('上一条提问',()=>jump(previous),'',false,true)
            if (next) add('下一条提问',()=>jump(next),'',false,!previous)
            add('回到开头',()=>{this.follow=false;feed.scrollTop=0})
            add('回到最新消息',()=>{this.follow=true;this.scroll()})
          }
        }
      }
      if (inFeed || input===this.$refs.input) add('查找对话',()=>this.openFind(),'F')
      if (!items.length) { this.editMenu=null; return }
      this.menu=false; this.recordMenu=null
      this.editMenu={items,x:e.clientX,y:e.clientY,index:-1}
      this.$nextTick(()=>{
        const menu=this.$refs.editMenu
        if (!menu) return
        this.editMenu.x=Math.max(4,Math.min(e.clientX,innerWidth-menu.offsetWidth-4))
        this.editMenu.y=Math.max(4,Math.min(e.clientY,innerHeight-menu.offsetHeight-4))
      })
    },
    editKeys(e) {
      if (e.isComposing || e.keyCode===229 || e.defaultPrevented) return
      const key=e.key.toLowerCase()
      const mod=(e.ctrlKey || e.metaKey) && !e.altKey
      const menu=this.$refs.editMenu
      if (menu) {
        if (['arrowdown','arrowup','enter','escape'].includes(key)) {
          e.preventDefault(); e.stopPropagation()
          if (key==='escape') { this.editMenu=null; return }
          const buttons=Array.from(menu.querySelectorAll('button:enabled'))
          if (key==='enter') { buttons[this.editMenu.index]?.click(); return }
          const i=this.editMenu.index, n=buttons.length
          this.editMenu.index=(i+(key==='arrowdown' ? 1 : i<0 ? 0 : -1)+n)%n
          buttons.forEach((b,j)=>b.setAttribute('aria-selected',String(this.editMenu.index===j)))
          buttons[this.editMenu.index].scrollIntoView({block:'nearest'})
          return
        }
        this.editMenu=null
      }
      if (mod && !e.shiftKey && key==='a' && chatField(e.target) && this.canEditTarget(e.target)) {
        e.preventDefault(); e.target.select(); return
      }
      if (this.editingGateway || e.target.closest?.('dialog') || this.$el.querySelector('.shade')) return
      if (mod && key==='f') {
        e.preventDefault(); this.openFind()
      } else if (this.finding && (key==='f3' || mod && key==='g')) {
        e.preventDefault(); this.searchChat(e.shiftKey ? -1 : 1)
      } else if (this.finding && key==='escape') {
        e.preventDefault(); e.stopPropagation(); this.closeFind()
      } else if (mod && !e.shiftKey && key==='a') {
        e.preventDefault()
        window.getSelection().selectAllChildren(this.$refs.feed)
      } else if (mod && (key==='y' || key==='z') && chatField(e.target)) {
        if (document.execCommand(key==='y' || e.shiftKey ? 'redo' : 'undo')) e.preventDefault()
      } else if (e.target===this.$refs.input && (key==='arrowup' || key==='arrowdown') && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
        if (this.recallMessage(key==='arrowup' ? -1 : 1,e.altKey)) { e.preventDefault(); e.stopPropagation() }
      }
    },
    openFind() {
      this.menu=false
      const selected=window.getSelection()?.toString()
      if (selected && selected.length<=150) this.findText=selected.trim()
      this.finding=true
      this.$nextTick(()=>{
        this.$refs.findInput?.focus()
        this.$refs.findInput?.select()
        this.searchChat()
      })
    },
    closeFind(focus=true) {
      this.finding=false; this.findText=''
      this.clearFindMark()
      if (focus) this.$refs.input.focus()
    },
    clearFindMark() {
      this.findMatch?.classList.remove('find-match')
      this.findMatch=null
      CSS.highlights?.delete('chat-find')
    },
    searchChat(step=0) {
      this.clearFindMark()
      const query=this.findText.trim().toLowerCase()
      if (!this.finding || !query) { this.findCount=0; return }
      const hits=Array.from(this.$refs.feed.querySelectorAll('article')).filter(el=>
        el.style.display!=='none' && el.innerText.toLowerCase().includes(query))
      this.findCount=hits.length
      if (!hits.length) return
      this.findIndex=(this.findIndex+step+hits.length)%hits.length
      const hit=hits[this.findIndex]
      this.findMatch=hit
      hit.classList.add('find-match')
      this.follow=false
      hit.scrollIntoView({block:'center'})
      // A message may be many screens tall. Locate its first visible match
      // without inserting markup into the streamed Markdown DOM.
      if (!CSS.highlights) return
      const walker=document.createTreeWalker(hit,NodeFilter.SHOW_TEXT)
      while (walker.nextNode()) {
        const node=walker.currentNode, start=node.data.toLowerCase().indexOf(query)
        if (start<0 || start+query.length>node.length) continue
        const range=new Range()
        range.setStart(node,start); range.setEnd(node,start+query.length)
        const rect=range.getBoundingClientRect()
        if (!rect.height) continue
        CSS.highlights.set('chat-find',new Highlight(range))
        const feed=this.$refs.feed
        feed.scrollTop+=rect.top-feed.getBoundingClientRect().top-feed.clientHeight/2
        break
      }
    },
  },
}
