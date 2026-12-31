// Runs in a named, isolated execution world. Only the DOM is shared with the site.
(op, a, last, files) => {
  const state = globalThis.aplaInteraction ??= {ids:new WeakMap(), nodes:new Map(), last:0}
  state.last = Math.max(last, state.last)
  const ref = e => {
    if (!state.nodes.has(state.ids.get(e))) {
      const id = ++state.last
      state.ids.set(e,id)
      state.nodes.set(id,new WeakRef(e))
    }
    return state.ids.get(e)
  }
  const finish = data => ({last:state.last,...data})
  const fail = error => finish({error})
  const norm = s => String(s || '').replace(/\s+/g,' ').trim()
  const controls = 'a,button,input,textarea,select,[role],[tabindex],[contenteditable=true],summary,label'
  function role(e) {
    const tag=e.localName
    if(e.hasAttribute('role')) return e.getAttribute('role')
    if(tag==='input') return ({checkbox:'checkbox',radio:'radio',submit:'button',reset:'button',button:'button',range:'slider',number:'spinbutton',search:'searchbox',file:'file'})[e.type] || 'textbox'
    return ({a:'link',textarea:'textbox',select:e.multiple?'listbox':'combobox',img:'img'})[tag] || tag
  }
  function label(e) {
    const labelled = (e.getAttribute('aria-labelledby')||'').split(/\s+/).map(id=>document.getElementById(id)?.innerText).join(' ').trim()
    return norm(e.getAttribute('aria-label') || labelled || e.labels?.[0]?.innerText || e.placeholder || e.alt || e.title ||
      (e.matches('input[type=button],input[type=submit]') ? e.value : e.matches('input,textarea,[contenteditable]') ? '' : e.innerText))
  }
  function visible(e) {
    const b=e.getBoundingClientRect()
    return b.width>0 && b.height>0 && getComputedStyle(e).visibility==='visible' && !e.closest('[inert]')
  }
  function onscreen(b) { return b.right>0 && b.bottom>0 && b.left<innerWidth && b.top<innerHeight }
  function center(e) {
    const b=e.getBoundingClientRect()
    return {x:Math.floor((Math.max(0,b.left)+Math.min(innerWidth,b.right))/2), y:Math.floor((Math.max(0,b.top)+Math.min(innerHeight,b.bottom))/2)}
  }
  if (op==='snapshot') {
    for(const [id,node] of state.nodes) if(!node.deref()?.isConnected) state.nodes.delete(id)
    const page=a.scope==='page', limit=page?500:200
    const lines=[document.title.slice(0,300),location.href.slice(0,2000),innerWidth+' × '+innerHeight]
    for(const e of document.querySelectorAll(controls)) {
      if(lines.length>=limit+3) { lines.push('…');break }
      if(!visible(e)) continue
      const inView=onscreen(e.getBoundingClientRect()),pt=center(e)
      if(!page && (!inView || !e.contains(document.elementFromPoint(pt.x,pt.y)))) continue
      const where=inView?pt.x+','+pt.y:'offscreen'
      lines.push('['+ref(e)+'] '+role(e)+' '+label(e).slice(0,150)+' ('+where+')'+(e.matches(':disabled')?' disabled':''))
    }
    if(page) lines.push((document.body?.innerText||'').slice(0,32000))
    else if(document.body) {
      const it=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT)
      const range=document.createRange()
      let text='',n=0
      while(it.nextNode() && ++n<15000 && text.length<8000) {
        const t=it.currentNode
        if(!t.data.trim() || !t.parentElement || t.parentElement.closest('script,style,textarea,noscript') || getComputedStyle(t.parentElement).visibility!=='visible') continue
        range.selectNodeContents(t)
        const b=range.getBoundingClientRect()
        if(b.width && b.height && onscreen(b)) text+=norm(t.data)+' '
      }
      lines.push(text.slice(0,8000))
    }
    return finish({text:lines.join('\n')})
  }
  if(op==='wait' && a.text && !a.selector && !a.role && !a.ref && !a.near && !a.nth)
    return finish({missing:!norm(document.body?.innerText).includes(norm(a.text))})
  const query=norm(op==='type'?a.into:a.text).toLowerCase()
  let e
  if(a.ref!==undefined) {
    e=state.nodes.get(a.ref)?.deref()
    if(!e?.isConnected || e.ownerDocument!==document) return fail('元素引用已失效，请重新获取快照')
  } else if(a.x!==undefined) {
    e=document.elementFromPoint(a.x,a.y)
  } else if(!a.selector && !query && !a.role) {
    if(op==='type') e=document.activeElement
    else if(op==='upload') e=document.querySelector('input[type=file]')
    else return fail('请指定目标元素')
  } else {
    let candidates
    try { candidates=document.querySelectorAll(a.selector || (a.role ? controls+',img,h1,h2,h3,h4,h5,h6' : 'body *')) }
    catch { return fail('CSS 选择器无效') }
    const near=norm(a.near).toLowerCase()
    let matches=[]
    for(const item of candidates) {
      if(a.role && role(item)!==a.role && item.localName!==a.role) continue
      if(!visible(item) && !(op==='upload' && item.matches('input[type=file]'))) continue
      const name=label(item).toLowerCase()
      if(query && !name.includes(query) && !norm(item.innerText).toLowerCase().includes(query)) continue
      let distance=0
      if(near) {
        let scope=item
        while(scope && !norm(scope.innerText).toLowerCase().includes(near)) {scope=scope.parentElement;distance++}
        if(!scope) continue
      }
      const score=(query && name!==query ? 4:0) + (!a.selector && !item.matches(controls)?2:0) + (op==='type' && item.matches('label')?1:0)
      matches.push({item,score,distance})
    }
    if(!a.selector && query) {
      const parents=new Set()
      for(const m of matches) for(let n=m.item.parentElement;n;n=n.parentElement) parents.add(n)
      matches=matches.filter(m=>!parents.has(m.item) || m.item.matches(controls))
    }
    matches.sort((a,b)=>a.distance-b.distance||a.score-b.score)
    e=matches[(a.nth||1)-1]?.item
  }
  if(!e) return finish({missing:true})
  if(op==='upload') {
    const input=e.control || e.closest('label')?.control || (e.matches('input[type=file]')?e:e.querySelector('input[type=file]'))
    if(!input?.matches('input[type=file]:enabled')) return fail('请指定文件输入框或与其关联的标签')
    if(files.length>1 && !input.multiple) return fail('此输入框只接受一个文件')
    const dt=new DataTransfer()
    for(const f of files) dt.items.add(new File([Uint8Array.from(atob(f.data),c=>c.charCodeAt(0))],f.name,{type:f.type}))
    input.files=dt.files
    for(const name of ['input','change']) input.dispatchEvent(new Event(name,{bubbles:true}))
    return finish({text:'OK'})
  }
  if(!visible(e)) return finish({missing:true})
  if(op==='wait') return finish({})
  if(op==='inspect') {
    const wants=k=>!a.parts?.length || a.parts.includes(k)
    const info={ref:ref(e),tag:e.localName}
    const style=getComputedStyle(e)
    if(wants('box')) info.box={...e.getBoundingClientRect().toJSON(),display:style.display,visibility:style.visibility,opacity:style.opacity}
    if(wants('html')) {
      const copy=e.cloneNode(true)
      for(const child of [copy,...copy.querySelectorAll('input,textarea,script,style')]) {
        if(child.matches('input')) child.removeAttribute('value')
        if(child.matches('textarea,script,style')) child.textContent=''
      }
      info.html=copy.outerHTML.slice(0,12000)
    }
    if(wants('a11y')) info.a11y={role:role(e),name:label(e).slice(0,300),disabled:e.matches(':disabled')}
    if(wants('computed') || a.properties) {
      const names=a.properties || Array.from(style)
      info.computed=Object.fromEntries(names.slice(0,700).map(k=>[k,style.getPropertyValue(k).slice(0,500)]))
    }
    if(wants('rules')) {
      info.rules=[]
      const walk=sheet=>{
        let rules
        try {rules=sheet.cssRules} catch {return}
        for(const r of rules||[]) {
          if(info.rules.length>=100) break
          if(r.selectorText && e.matches(r.selectorText)) info.rules.push({css:r.cssText.slice(0,1000),source:r.parentStyleSheet?.href?.slice(0,300) || 'inline'})
          if(r.cssRules) walk(r)
        }
      }
      for(const sheet of document.styleSheets) walk(sheet)
    }
    return finish({info})
  }
  if(e.matches(':disabled') && (op==='click'||op==='type')) return fail('元素已禁用')
  if(op==='type') {
    if(e.control) e=e.control
    if(!e.matches('input,textarea,select') && !e.isContentEditable) return fail('目标不是可编辑的输入框')
    if(e.readOnly || e.matches(':disabled,input[type=file],input[type=password]')) return fail('输入框只读、禁用或需手动填写')
    e.focus()
    if(document.activeElement!==e) return fail('无法聚焦输入框')
    if(e.matches('select,input[type=date],input[type=color],input[type=range]')) {
      e.value=a.text
      for(const name of ['input','change']) e.dispatchEvent(new Event(name,{bubbles:true}))
      return finish({direct:true})
    }
    if(a.text==='' && a.clear===false) return finish({direct:true})
    if(e.isContentEditable) {
      window.getSelection().selectAllChildren(e)
      if(a.clear===false) window.getSelection().collapseToEnd()
    } else if(a.clear!==false) e.select()
    else if(e.selectionEnd != null) e.setSelectionRange(e.value.length,e.value.length)
    return finish({})
  }
  if(a.x===undefined && op!=='destination') e.scrollIntoView({block:op==='scroll'?'center':'nearest',inline:'nearest',behavior:'instant'})
  const pt=a.x===undefined?center(e):{x:a.x,y:a.y}
  if(!onscreen(e.getBoundingClientRect()) || !e.contains(document.elementFromPoint(pt.x,pt.y))) return fail('目标不在视口内或已被遮挡')
  return finish(pt)
}
