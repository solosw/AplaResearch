// Each instance has its own globals, component tree and event targets.
(function (host) {
  const elements = new Map(), subscribers = new Set()
  let serial = 0, dirty = true, css = '', theme, app, failure
  function changed() { dirty = true }
  function report(e) { failure = String(e?.stack || e) }
  const noop = () => {}
  class Target {
    constructor() { this.listeners = Object.create(null) }
    addEventListener(name, f, capture=false) {
      const prev=this.listeners[name] ||= new Set()
      if(capture===true || capture?.capture) this.listeners[name]=new Set([f,...prev])
      else prev.add(f)
    }
    removeEventListener(name, f) { this.listeners[name]?.delete(f) }
    dispatchEvent(e) {
      e.target ||= this
      e.currentTarget = this
      for (const f of this.listeners[e.type] || []) {
        f(e)
        if(e.immediate) break
      }
      if (!e.stopped && this.parentNode) this.parentNode.dispatchEvent(e)
      return !e.defaultPrevented
    }
  }
  class Event {
    constructor(type) { this.type = type }
    preventDefault() { this.defaultPrevented = true }
    stopPropagation() { this.stopped = true }
    stopImmediatePropagation() { this.stopped = this.immediate = true }
  }
  class Element extends Target {
    constructor(tag,text='') {
      super()
      this.__v_skip = true
      this.number = ++serial
      this.tagName = tag.toUpperCase()
      this.nodeType = tag === '#text' ? 3 : tag === '#comment' ? 8 : 1
      this.children = []
      this.attrs = Object.create(null)
      this.style = Object.create(null)
      let display=''
      Object.defineProperty(this.style,'display',{get:()=>display,set:v=>{display=v;changed()}})
      this.text = text
      this.type = tag==='input'?'text':''
      this._textValue = ''
      this.parentNode = null
      this.scrollHeight = this.selectionStart = this.selectionEnd = 0
    }
    getRootNode() { return document }
    get value() { return this._textValue }
    set value(v) { this._textValue=String(v??''); changed() }
    get title() { return this.attrs.title || '' }
    get innerText() { return this.textContent }
    get length() { return this.text.length }
    get firstChild() { return this.children[0] }
    get lastChild() { return this.children.at(-1) }
    get lastElementChild() { return this.children.findLast(c=>c.nodeType===1) }
    get nextSibling() { const list=this.parentNode?.children; return list?.[list.indexOf(this)+1] || null }
    get selectedIndex(){return this.options.findIndex(c=>c.selected)}
    set selectedIndex(i){this.options.forEach((o,j)=>o.selected=i===j);changed()}
    get options() { return this.children.filter(c=>c.tagName==='OPTION') }
    get isConnected() { return body.contains(this) }
    contains(el) { for (;el;el=el.parentNode) if (el===this) return true; return false }
    get textContent() { return this.text + this.children.map(c=>c.textContent).join('') }
    set textContent(t) { for(const c of this.children) c.parentNode=null; this.children=[]; this.text=String(t??''); changed() }
    set innerHTML(value) {
      // Vue's browser compiler decodes entities with a detached div.
      const attr = /^<div foo="(.*)">$/s.exec(value)
      this.textContent = attr ? '' : host.unescape(value)
      if (attr) { const node=new Element('div'); node.attrs.foo=host.unescape(attr[1]);this.append(node) }
    }
    getAttribute(name) { return this.attrs[name] ?? null }
    setAttribute(name,value) { this.attrs[name]=String(value); changed() }
    removeAttribute(name) { delete this.attrs[name];changed() }
    toggleAttribute(name,on) { if(on) this.setAttribute(name,'');else this.removeAttribute(name) }
    append(child) { this.insertBefore(typeof child==='string'?new Element('#text',child):child,null) }
    appendData(data) { this.text+=data;changed() }
    insertBefore(child,before) {
      if(child===before) return
      if(child.contains(this)) throw Error('invalid element cycle')
      child.remove()
      const i = before ? this.children.indexOf(before) : -1
      if(i<0) this.children.push(child); else this.children.splice(i,0,child)
      child.parentNode=this; changed()
    }
    remove() {
      if(!this.parentNode) return
      const list=this.parentNode.children
      list.splice(list.indexOf(this),1);this.parentNode=null;changed()
    }
    focus() { if(document.activeElement!==this) { document.activeElement=this;changed() } }
    blur() { if(document.activeElement===this) { document.activeElement=null;changed() } }
    setRangeText(text,start,end) {
      this.value=this.value.slice(0,start)+text+this.value.slice(end)
      this.selectionStart=this.selectionEnd=start+text.length
    }
    setSelectionRange(a,b) { this.selectionStart=a;this.selectionEnd=b }
    select() { this.setSelectionRange(0,this.value.length) }
    showModal() { this.setAttribute('open','') }
    close() { this.removeAttribute('open') }
    scrollIntoView() { this.focus() }
    scrollTo(left,top) { this.scrollLeft=Number(left)||0;this.scrollTop=Number(top)||0 }
    reportValidity() {
      const fields=this.tagName==='FORM' ? this.querySelectorAll('input') : [this]
      for(const field of fields) {
        if('disabled' in field.attrs) continue
        const {min,max,required}=field.attrs, value=field.value
        const empty=field.type==='checkbox' ? !field.checked : !value
        if ((required!=null && empty) || (field.type==='number' && value &&
            (!Number.isFinite(+value) || +value<Number(min) || +value>Number(max)))) {
          field.focus()
          return false
        }
      }
      return true
    }
    matches(name) {
      if(name.includes(',')) return name.split(',').some(k=>this.matches(k.trim()))
      if(name.endsWith(':enabled')) return !('disabled' in this.attrs) && this.matches(name.slice(0,-8))
      const cls=/^([a-z]*)\.([-\w]+)$/.exec(name)
      if(cls) return (!cls[1] || cls[1].toUpperCase()===this.tagName) && (this.attrs.class||'').split(/\s+/).includes(cls[2])
      const attr=/^\[([-\w]+)(?:=([^\]]+))?\]$/.exec(name)
      if(attr) return attr[1] in this.attrs && (!attr[2] || attr[2].replace(/^['"]|['"]$/g,'')===this.attrs[attr[1]])
      return this.tagName===name.toUpperCase()
    }
    closest(name) { for(let n=this;n;n=n.parentNode) if(n.matches(name)) return n; return null }
    querySelectorAll(name) { const found=[];const visit=n=>{for (const c of n.children){if(c.matches(name))found.push(c);visit(c)}};visit(this);return found }
    querySelector(name) { return this.querySelectorAll(name)[0] || null }
  }
  class Input extends Element {}
  class TextArea extends Element {}
  const createElement = tag => tag==='input'?new Input(tag):tag==='textarea'?new TextArea(tag):new Element(tag)
  const body=createElement('body'), head=createElement('head'), win=new Target()
  head.append = element => { if(element.tagName==='STYLE') { css+=element.textContent+'\n'; changed() } }
  class Document extends Target {}
  class ShadowRoot extends Target {}
  const document = Object.assign(new Document(), {body,head,documentElement:body,hidden:false,fonts:new Target(),activeElement:null,
    createElement, createTextNode:t=>new Element('#text',t), createComment:t=>new Element('#comment',t),
    querySelector:s=>body.querySelector(s),querySelectorAll:s=>body.querySelectorAll(s),contains:e=>body.contains(e)})
  const timer = repeat => (fn,delay,...args) => host.timer(()=>fn(...args),Number(delay)||0,repeat)
  Object.assign(globalThis, {window:globalThis,self:globalThis,document,Document,ShadowRoot,Element,HTMLInputElement:Input,HTMLTextAreaElement:TextArea,
    Event,console:{log:noop,warn:noop,info:noop,error:report,debug:noop},
    addEventListener:win.addEventListener.bind(win),removeEventListener:win.removeEventListener.bind(win),
    setTimeout:timer(false),setInterval:timer(true),clearTimeout:host.clear,clearInterval:host.clear,
    requestAnimationFrame:fn=>host.timer(()=>fn(Date.now()),16,false),cancelAnimationFrame:host.clear,
    CSS:{},navigator:{platform:host.platform,clipboard:{async writeText(text){host.copy(String(text))}}},getSelection:()=>null,innerWidth:800,innerHeight:600,
    crypto:{getRandomValues(arr){if(!(arr instanceof Uint8Array)||arr.length>65536)throw Error('invalid buffer');arr.set(new Uint8Array(host.random(arr.length)));return arr}},
    atob:host.atob,btoa:host.btoa,
    TextEncoder:class {encode(s=''){return new Uint8Array(host.encode(String(s)))}},
    TextDecoder:class { constructor(){this.decodeBytes=host.decoder()} decode(data=new Uint8Array(),opt={}){return this.decodeBytes(data,!!opt.stream)} },
    URL:class {constructor(s){Object.assign(this,JSON.parse(host.url(String(s))))} toString(){return this.href}},
    ResizeObserver:class { constructor(handler){this.handler=handler} observe(el){this.handler([{target:el}])} disconnect(){} },
    getComputedStyle:el=>el.style,
    apla:Object.freeze({native:true,theme:()=>JSON.parse(JSON.stringify(theme)),
      call:async(method,params={})=>JSON.parse(await host.call(method,JSON.stringify(params),'')),
      keepAlive:async(method,params,cleanup)=>{if(!cleanup)throw Error('missing cleanup');const release=await host.call(method,JSON.stringify(params),cleanup);return async()=>release()},
      onDrag:fn=>{ subscribers.add(fn);if(subscribers.size===1) host.drag(true);return ()=>{subscribers.delete(fn);if(!subscribers.size)host.drag(false)} }
    })
  })
  // Goja's typed-array factory requires an object for string iterables.
  const fromBytes = Uint8Array.from
  Uint8Array.from = function(src,...args) { return fromBytes.call(this,Object(src),...args) }
  function patch(n,k,old,v) {
    if(k.startsWith('onUpdate:')) return
    if(/^on[A-Z]/.test(k)) {
      const key=k.slice(2).toLowerCase()
      for(const f of [].concat(old||[])) n.removeEventListener(key,f)
      for(const f of [].concat(v||[])) n.addEventListener(key,f)
    } else if(k==='style') {
      n.attrs.style=typeof v==='string'?v:Object.entries(v||{}).map(([key,val])=>key.replace(/[A-Z]/g,x=>'-'+x.toLowerCase())+':'+val).join(';')
    } else if(k==='value') {n._value=v;n.value=String(v??'')}
    else {
      if(k==='type'||k==='checked'||k==='disabled') n[k]=v
      if(v==null || v===false&&!k.startsWith('aria-')) delete n.attrs[k]
      else n.attrs[k]=String(v)
    }
    changed()
  }
  function mount(component) {
    const renderer=Vue.createRenderer({createElement,createText:document.createTextNode,createComment:document.createComment,
      setElementText:(n,t)=>n.textContent=t,setText:(n,t)=>n.textContent=t,
      insert:(c,n,anchor)=>n.insertBefore(c,anchor),remove:n=>n.remove(),parentNode:n=>n.parentNode,nextSibling:n=>n.nextSibling,
      patchProp:patch,setScopeId:(el,key)=>el.setAttribute(key,'')})
    app=renderer.createApp(component)
    app.config.compilerOptions.hoistStatic=false
    app.config.errorHandler=report
    app.config.globalProperties.apla=apla
    app.mount(body)
  }
  let remaining, lastCSS
  function charge(units) {
    remaining-=units
    if(remaining<0) throw Error('原生页面内容过大')
  }
  function snapshot(n,depth=0) {
    if(depth>120 || elements.size>=30000) throw Error('原生页面节点超限')
    elements.set(n.number,n)
    const tag=n.tagName.toLowerCase(), attr={...n.attrs}, events={}
    for(const k of Object.keys(n.listeners)) if(n.listeners[k].size) events[k]=true
    if(document.activeElement===n) attr.focused=''
    if(n.style.display==='none' || tag==='dialog' && !('open' in attr)) attr.hidden=''
    if(['input','option','textarea','select'].includes(tag)) attr.value=String(n.value??'')
    if(n.checked) attr.checked=''; else if(tag==='input') delete attr.checked
    if(tag==='select') {const o=n.options.find(c=>c.selected);if(o)attr.value=o.value}
    charge(96+tag.length+n.text.length)
    for(const k in attr) charge(6+k.length+attr[k].length)
    for(const k in events) charge(8+k.length)
    const children=[]
    for(const c of n.children) if(c.nodeType!==8 && (c.nodeType!==3||c.text)) children.push(snapshot(c,depth+1))
    return {id:n.number,edit:n.edit,tag,text:n.text,attr,events,children}
  }
  function event(e) {
    const el=elements.get(e.ID)
    if(!el?.isConnected || 'disabled' in el.attrs) return
    if(e.Type==='input'||e.Type==='change') {
      if(e.Edit) el.edit=e.Edit
      el.value=e.Value;el.checked=e.Checked
      el.selectionStart=el.selectionEnd=e.Value.length
      if(el.tagName==='SELECT') for(const opt of el.options) opt.selected=opt.value===el.value
    }
    if(e.Type==='focus')el.focus()
    if(e.Type==='blur')el.blur()
    const ev=Object.assign(new Event(e.Type),{key:e.Key,normalizedX:e.X,normalizedY:e.Y,button:0})
    if(el.dispatchEvent(ev) && ((e.Type==='click'&&(el.type==='submit'||el.tagName==='BUTTON'&&!el.type))||(e.Type==='keydown'&&e.Key==='Enter'&&el.tagName==='INPUT'))) {
      const form=el.closest('form')
      if(form?.reportValidity()) form.dispatchEvent(new Event('submit'))
    }
    changed()
  }
  return {mount,event,
    flush(){
      if(failure) throw Error(failure)
      if(!dirty) return ''
      if(document.activeElement && !document.activeElement.isConnected) document.activeElement=null
      elements.clear()
      remaining=12<<20
      charge(css.length)
      const tree=snapshot(body)
      const result=JSON.stringify({tree,css:css===lastCSS?undefined:css})
      lastCSS=css
      dirty=false
      return result
    },
    theme(data){theme=data;body.attrs.class=data.class;body.attrs['data-vscode-theme-kind']=data.class;win.dispatchEvent(new Event('apla-theme-change'));changed()},
    drag(data){for(const f of subscribers)f(JSON.parse(data))},
    resize(w,h){innerWidth=w;innerHeight=h;win.dispatchEvent(new Event('resize'));changed()},
    visible(value){document.hidden=!value;document.dispatchEvent(new Event('visibilitychange'))}
  }
})(__host)
