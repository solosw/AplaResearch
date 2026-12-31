// The host's Vue renderer collects static styles via the same hook as the SDK.
const style = document.createElement('style')
style.textContent = `
* { box-sizing:border-box }
body { margin:0 }
.forge {
  --line:var(--vscode-panel-border,#828b992f);
  --sub:var(--vscode-descriptionForeground,#858d9b);
  --accent:var(--vscode-textLink-foreground,#2981df);
  --hover:var(--vscode-list-hoverBackground,#8d97a51c);
  --pick:var(--vscode-list-inactiveSelectionBackground,#699dd025);
  --ok:var(--vscode-gitDecoration-addedResourceForeground,#2f9a62);
  --bad:var(--vscode-gitDecoration-deletedResourceForeground,#dc5656);
  --panel:var(--vscode-editor-background,#fff);
  color:var(--vscode-editor-foreground,#242830); background:var(--vscode-sideBar-background,var(--panel));
  display:flex; flex-direction:column; height:100vh; padding:8px; gap:8px; font-size:13px; line-height:1.45;
}
.row { display:flex; align-items:center; gap:6px; min-width:0 }
.grow { flex:1; min-width:0; min-height:0 }
.cut { white-space:nowrap; overflow:hidden; text-overflow:ellipsis }
.muted,small { color:var(--sub); font-size:12px }
button,input,textarea,select { font:inherit; color:inherit; border-radius:5px; padding:5px 8px; min-width:0 }
button { background:transparent; border:0; cursor:pointer; white-space:nowrap; overflow:hidden; text-overflow:ellipsis }
button:hover { background:var(--hover) }
button:disabled { opacity:.48; cursor:default }
button.on { background:var(--pick); color:var(--accent) }
input,textarea,select { border:1px solid var(--vscode-input-border,var(--line)); background:var(--vscode-input-background,var(--panel)); color:var(--vscode-input-foreground,inherit) }
input:focus,textarea:focus,select:focus { border-color:var(--vscode-focusBorder,var(--accent)); outline:none }
textarea { width:100%; height:68px; resize:none }
.primary { background:var(--vscode-button-background,#2167c4); color:var(--vscode-button-foreground,white); font-weight:600 }
.primary:hover { background:var(--vscode-button-hoverBackground,#195cac) }
svg { width:16px; height:16px; flex-shrink:0 }
.icon { width:30px; height:30px; padding:7px }
.picker { background:var(--panel); border:1px solid var(--line); text-align:left; max-width:280px }
.picker svg { color:var(--accent) }
.card { background:var(--panel); border:1px solid var(--line); border-radius:8px; overflow:hidden; min-height:0; min-width:0; display:flex; flex-direction:column }
.head { padding:7px 9px; border-bottom:1px solid var(--line); gap:5px }
.head button { padding:4px 6px }
.content { flex:1; overflow-y:auto; min-height:0 }
.work { display:flex; gap:8px; min-height:0; flex:1 }
.files { flex:2; min-width:248px }
.timeline { flex:3 }
.meta { color:var(--sub); font-size:11px }
.count { font-size:11px; color:var(--sub); background:var(--hover); border-radius:9px; padding:1px 6px }
.empty { padding:26px 12px; text-align:center; color:var(--sub) }
.entry { gap:4px; padding:2px 7px }
.entry:hover,.commit:hover { background:var(--hover) }
.selected { background:var(--pick) }
.name { flex:1; text-align:left; padding:4px 3px }
.mark { width:19px; background:var(--hover); text-align:center; border-radius:4px; font-size:11px; color:var(--accent); font-weight:600 }
.added,.untracked,.plus { color:var(--ok) }
.deleted,.conflicted,.minus,.error { color:var(--bad) }
.link { color:var(--accent) }
.compact { font-size:12px; padding:4px 5px }
.form { display:flex; flex-direction:column; gap:6px; padding:9px; border-top:1px solid var(--line) }
.commit { height:48px; padding:0 9px; gap:8px }
.commit svg { height:48px }
.subject { display:block; width:100%; text-align:left; padding:1px 0; font-weight:500 }
.hash { font-family:var(--vscode-editor-font-family,monospace); color:var(--accent); font-size:11px }
.ref { color:var(--accent); font-size:11px; max-width:104px; padding:1px 5px; background:var(--hover); border-radius:4px }
.details { border-bottom:1px solid var(--line); padding:8px 10px; user-select:text; white-space:pre-wrap }
.notice { padding:3px 8px; background:var(--panel); border:1px solid var(--line); border-radius:6px }
.sheet { padding:10px; gap:9px; overflow-y:auto; user-select:text }
.sheet input,.sheet select { width:100% }
.sheet .row input { width:auto; flex:1 }
.sheet .choice { width:100%; text-align:left; display:block; padding:7px 9px }
.sheet .question { white-space:pre-wrap; padding:12px 2px }
.page { padding:5px 8px; border-top:1px solid var(--line) }
.diff { font-family:var(--vscode-editor-font-family,monospace); font-size:12px; user-select:text }
.patch { align-items:flex-start; gap:4px; padding:1px 6px }
.patch .content-text { white-space:pre-wrap; overflow-wrap:anywhere; flex:1; min-width:0 }
.number { width:34px; text-align:right; color:var(--sub); font-size:11px }
.add { background:var(--vscode-diffEditor-insertedTextBackground,#36ae7324) }
.del { background:var(--vscode-diffEditor-removedTextBackground,#ef60512b) }
.hunk { background:var(--hover); color:var(--accent); padding:4px 6px }
@media (max-width:650px) {
 .forge { padding:5px; gap:5px }
 .wide { display:none }
 .toolbar { gap:3px }
 .files,.timeline { flex:1; min-width:0 }
 .work.changes .timeline,.work.history .files,.work.diff .files { display:none }
 .picker { max-width:none; padding:5px }
 .head { padding:5px }
}
@media (max-width:400px) {
 .toolbar .icon { width:24px; padding:4px }
 .picker svg,.extra { display:none }
 .row { gap:3px }
 .toolbar { gap:2px }
 .forge { padding:3px }
 .head button { padding:4px }
}
`
document.head.append(style)

const icons = {
  repo:'M4 19V5a3 3 0 0 1 3-3h13v20H7a3 3 0 1 1 0-6h13M9 6h7M9 10h4',
  branch:'M6 3v12M6 15c0-7 12-2 12-9M3 18a3 3 0 1 0 6 0a3 3 0 1 0-6 0M15 5a3 3 0 1 0 6 0a3 3 0 1 0-6 0',
  refresh:'M21 4v6h-6M3 20v-6h6M21 10a9 9 0 0 0-16-4M3 14a9 9 0 0 0 16 4',
  filter:'M3 5h18l-7 8v6l-4 2v-8z',
  down:'M12 3v13m-5-5 5 5 5-5M4 16v5h16v-5',
  up:'M12 16V3m-5 5 5-5 5 5M4 16v5h16v-5',
  open:'M14 3h7v7M21 3 10 14M10 5H4v15h15v-6',
}
const Icon = {
  props:['name'], data:()=>({icons}),
  template:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path :d="icons[name]"/></svg>',
}

const colors = ['#4088e6','#b076ea','#19a881','#e68b36','#d65d8d']
// Each lane tracks the parent still to be visited. Join shared parents on
// their existing lane and draw at most five lanes in the compact graph.
function graph(commits) {
  const lanes = []
  const x = lane => Math.min(lane, 4) * 10 + 6
  function position(sha) {
    const found = lanes.indexOf(sha)
    if (found >= 0) return found
    const free = lanes.indexOf(null)
    const i = free < 0 ? lanes.length : free
    lanes[i] = sha
    return i
  }
  return commits.map(commit => {
    const paths = []
    const lane = position(commit.sha)
    lanes.forEach((sha, i) => {
      if (sha && i < 5) paths.push({ color:colors[i], d:'M'+x(i)+' 0V'+(i===lane ? 24 : 48) })
    })
    lanes[lane] = null
    for (const parent of (commit.parents || []).slice(0,5)) {
      const next = position(parent)
      paths.push({ color:colors[next % 5], d:'M'+x(lane)+' 24C'+x(lane)+' 38 '+x(next)+' 34 '+x(next)+' 48' })
    }
    return {commit,paths,x:x(lane),color:colors[lane % 5]}
  })
}
const status = { modified:'M', added:'A', deleted:'D', untracked:'?', conflicted:'!', renamed:'R', copied:'C' }
const emptyFilter = () => ({message:'',author:'',branch:'',from:'',to:''})
const pageSize = 60
const diffSize = 180
function dateBound(text, end) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(text)) throw Error('请使用 YYYY-MM-DD 格式')
  const [y,m,d] = text.split('-').map(Number)
  const date = new Date(y,m-1,d)
  if (date.getFullYear()!==y || date.getMonth()!==m-1 || date.getDate()!==d) throw Error('日期无效')
  if (end) date.setDate(d+1)
  return date.getTime()/1000
}
function formatDate(date) {
  return [date.getFullYear(),String(date.getMonth()+1).padStart(2,'0'),String(date.getDate()).padStart(2,'0')].join('-')
}

export default {
  components:{Icon},
  data:()=>({
    root:'', repos:[], path:'', truncated:false, snapshot:null, status,
    menu:'', search:'', newBranch:'', busy:'', error:'', notice:'', ticket:null, cancelled:false,
    tab:'changes', selected:null, commitFiles:[], diff:null, file:null, diffPage:0, filePage:0, offset:0,
    form:emptyFilter(), applied:emptyFilter(), filter:null, drafts:{}, confirm:null,
  }),
  computed:{
    repo(){return this.snapshot?.repository || {}},
    changes(){return this.snapshot?.workingTree || []},
    staged(){return this.changes.filter(f=>f.staged).length},
    files(){return this.selected ? this.commitFiles : this.changes},
    visibleFiles(){return this.files.slice(this.filePage*pageSize,(this.filePage+1)*pageSize)},
    commits(){return graph(this.snapshot?.commits || [])},
    lanes(){return Math.max(12,...this.commits.map(row=>row.x+6))},
    pageSize(){return pageSize},
    diffSize(){return diffSize},
    branches(){return (this.snapshot?.branches || []).filter(b=>b.kind==='local')},
    choices(){return this.menu==='repos' ? this.repos.filter(p=>this.matches(this.relative(p))) : this.branches.map(b=>b.name).filter(n=>this.matches(n))},
    draft(){return this.drafts[this.path]},
    lines(){
      const lines=[]
      for (const hunk of this.diff?.hunks || []) {
        lines.push({type:'hunk',content:hunk.header})
        for (const line of hunk.lines) lines.push(line)
      }
      return lines
    },
    visibleLines(){return this.lines.slice(this.diffPage*diffSize,(this.diffPage+1)*diffSize)},
  },
  mounted(){this.scan()},
  beforeUnmount(){this.cancel()},
  methods:{
    relative(path){return path===this.root ? path.split(/[\\/]/).pop() || path : path.slice(this.root.length).replace(/^[\\/]/,'')},
    matches(text){return text.toLowerCase().includes(this.search.trim().toLowerCase())},
    async run(label,fn){
      if(this.busy) return
      this.busy=label
      this.error=this.notice=''
      this.cancelled=false
      try {await fn()}
      catch(e){this.error=e.message || String(e)}
      finally {this.ticket=null; this.busy=''}
    },
    cancel(){
      this.cancelled=true
      if(this.ticket) apla.call('gitforge.cancel',this.ticket).catch(()=>{})
    },
    // The job transport splits UTF-8 at arbitrary byte boundaries.
    async git(command,params){
      let reply=await apla.call('gitforge.call',{path:this.path,command,...params})
      const chunks=[], decoder=new TextDecoder()
      for (;;) {
        if (this.cancelled) throw Error('操作已中断，请刷新核对仓库状态')
        if (reply.part) {
          const data=atob(reply.part), bytes=new Uint8Array(data.length)
          for(let i=0;i<data.length;i++) bytes[i]=data.charCodeAt(i)
          chunks.push(decoder.decode(bytes,{stream:!reply.done}))
        }
        if(reply.done) break
        this.ticket={id:reply.id,offset:reply.offset}
        reply=await apla.call('gitforge.result',this.ticket)
      }
      this.ticket=null
      return JSON.parse(chunks.join(''))
    },
    scan(){return this.run('正在查找仓库',async()=>{
      const list=await apla.call('gitforge.repositories',{})
      this.root=list.root
      this.truncated=list.truncated
      this.repos=list.repositories
      await this.selectRepo(this.repos.includes(this.path) ? this.path : this.repos[0] || '')
    })},
    async selectRepo(path){
      this.menu=''
      if(path!==this.path){
        this.path=path
        this.snapshot=null
        this.applied=emptyFilter()
        this.filter=null
        if(path && !this.drafts[path]) this.drafts[path]={message:'',body:'',expanded:false}
      }
      this.showChanges()
      if(path) await this.load()
    },
    async load(filter=this.filter){
      this.snapshot=await this.git('git_snapshot',{options:{graphScope:'all',commitLimit:pageSize,scopes:['status','branches','commits'],filter}})
      this.offset=0
      this.filter=filter
      this.showChanges()
    },
    refresh(){return this.path ? this.run('正在刷新',()=>this.load()) : this.scan()},
    toggle(menu){
      if(this.busy) return
      this.menu=this.menu===menu?'':menu
      this.search=this.newBranch=this.error=this.notice=''
      this.form={...this.applied}
    },
    recent(days){
      const date=new Date()
      this.form.to=formatDate(date)
      date.setDate(date.getDate()-days+1)
      this.form.from=formatDate(date)
    },
    apply(clear){return this.run('正在筛选',async()=>{
      const form=clear ? emptyFilter() : {...this.form}
      const filter={}
      for (const key of ['message','author','branch']) if(form[key].trim()) filter[key]=form[key].trim()
      if(form.from) filter.since=dateBound(form.from,false)
      if(form.to) filter.until=dateBound(form.to,true)
      if(filter.since>=filter.until) throw Error('结束日期不能早于开始日期')
      await this.load(Object.keys(filter).length ? filter : null)
      this.applied=form
      this.menu=''
      this.tab='history'
    })},
    history(skip){return this.run('正在读取历史',async()=>{
      const page=await this.git('git_commit_page',{request:{graphScope:'all',limit:pageSize,skip,filter:this.filter}})
      this.snapshot.commits=page.commits
      this.snapshot.page=page.page
      this.offset=skip
      this.showChanges()
      this.tab='history'
    })},
    showChanges(){
      this.file=this.diff=this.selected=null
      this.filePage=0
      this.tab='changes'
    },
    inspect(commit){return this.run('正在读取提交',async()=>{
      const files=await this.git('git_get_commit_files',{request:{sha:commit.sha}})
      this.showChanges()
      this.selected=commit
      this.commitFiles=files || []
    })},
    preview(file){return this.run('正在读取差异',async()=>{
      const request={path:file.path,source:file.staged?'index':'worktree'}
      if(this.selected){ request.source='commit'; request.sha=this.selected.sha }
      this.diff=await this.git('git_get_diff',{request})
      this.diffPage=0
      this.file=file
      this.tab='diff'
    })},
    ask(kind,label,target=''){
      if(this.busy) return
      this.menu='confirm'
      this.confirm={kind,label,target}
      this.error=this.notice=''
    },
    stage(file){
      if(file.status==='conflicted') return this.ask('stage','标记为已解决',file.path)
      return this.execute({kind:file.staged?'unstage':'stage',target:file.path})
    },
    execute({kind,label,target}){return this.run('正在执行'+(label || '暂存操作'),async()=>{
      this.menu=''
      const action={kind,target}
      if(kind==='commit') action.meta={message:this.draft.message.trim(),body:this.draft.body.trim()}
      const result=await this.git('git_execute_action',{action})
      if (!result.ok) throw Error(result.error?.message || result.message || '操作失败，请刷新后核对仓库状态')
      if(kind==='commit') this.drafts[this.path]={message:'',body:'',expanded:false}
      this.notice=label ? label+'成功' : result.message
      this.snapshot=null
      await this.load()
    })},
    advanced(){return this.run('正在打开高级界面',()=>apla.call('gitforge.advanced',{}))},
  },
  template:`<div class="forge">
    <div class="row toolbar">
      <button class="row picker grow" aria-label="切换仓库" :title="path || '切换仓库'" :disabled="!!busy" @click="toggle('repos')">
        <Icon name="repo"/><span class="cut grow">{{path ? relative(path) : '仓库'}}</span><span class="muted">⌄</span>
      </button>
      <button class="row picker grow" aria-label="切换分支" title="切换分支" :disabled="!snapshot || !!busy" @click="toggle('branches')">
        <Icon name="branch"/><span class="cut grow">{{repo.currentBranch || (repo.headSha || '').slice(0,8) || '分支'}}</span><span class="muted">⌄</span>
      </button>
      <span class="wide muted" v-if="repo.ahead || repo.behind">↑{{repo.ahead}} ↓{{repo.behind}}</span>
      <button class="icon" :class="{on:filter}" title="筛选历史" aria-label="筛选历史" :disabled="!snapshot || !!busy" @click="toggle('filter')"><Icon name="filter"/></button>
      <button class="icon" title="刷新" aria-label="刷新" :disabled="!!busy" @click="menu='';refresh()"><Icon name="refresh"/></button>
      <button class="wide" :disabled="!snapshot || !!busy" @click="ask('fetch','抓取')">抓取</button>
      <button class="icon" title="拉取" aria-label="拉取" :disabled="!snapshot || !!busy" @click="ask('pull','拉取')"><Icon name="down"/></button>
      <button class="icon" title="推送" aria-label="推送" :disabled="!snapshot || !!busy" @click="ask('push','推送')"><Icon name="up"/></button>
      <button class="icon" title="高级界面" aria-label="高级界面" :disabled="!!busy" @click="advanced"><Icon name="open"/></button>
    </div>
    <div v-if="busy || error || notice" class="row notice">
      <span class="grow" :class="{error:error}" :title="error">{{(error || busy || notice).slice(0,300)}}</span>
      <button v-if="busy && ticket" :disabled="cancelled" @click="cancel">中断</button>
      <button v-if="!busy" @click="error=notice=''">关闭</button>
    </div>
    <section v-if="menu" class="card grow">
      <div class="row head">
        <strong class="grow">{{menu==='repos'?'切换仓库':menu==='branches'?'切换分支':menu==='filter'?'筛选历史':'确认操作'}}</strong>
        <button :disabled="!!busy" @click="toggle(menu)">取消</button>
      </div>
      <div v-if="menu==='repos' || menu==='branches'" class="sheet content" :key="menu">
        <div class="row">
          <input v-model="search" :placeholder="menu==='repos'?'搜索仓库路径':'搜索本地分支'"/>
          <button v-if="menu==='repos'" class="link" :disabled="!!busy" @click="scan">重新扫描</button>
          <button v-else class="link" :disabled="!!busy" @click="ask('fetch','抓取')">抓取</button>
        </div>
        <div v-if="menu==='repos' && truncated" class="muted">只显示部分仓库。可将目标目录直接作为工作区打开。</div>
        <div v-if="menu==='branches'" class="row">
          <input v-model="newBranch" placeholder="新分支名"/>
          <button class="link" :disabled="!!busy || !newBranch.trim()" @click="ask('create-branch','创建并切换',newBranch.trim())">创建并切换</button>
        </div>
        <div v-if="!choices.length" class="empty">没有匹配项</div>
        <button v-for="item in choices.slice(0,200)" :key="item" class="choice" :disabled="!!busy"
          :class="{on:menu==='repos'?item===path:item===repo.currentBranch}" :title="item"
          @click="menu==='repos'?run('正在切换仓库',()=>selectRepo(item)):item===repo.currentBranch?toggle(menu):ask('checkout','切换分支',item)">{{menu==='repos'?relative(item):item}}</button>
        <small v-if="choices.length>200">已显示前 200 项，请输入关键词缩小范围。</small>
      </div>
      <div v-else-if="menu==='filter'" class="sheet content">
        <input v-model="form.message" placeholder="提交信息关键词" @keydown.enter.prevent="apply(false)"/>
        <input v-model="form.author" placeholder="作者姓名或邮箱" @keydown.enter.prevent="apply(false)"/>
        <input v-model="form.branch" placeholder="本地分支名，留空显示全部" @keydown.enter.prevent="apply(false)"/>
        <div class="row"><span class="muted">起</span><input v-model="form.from" placeholder="YYYY-MM-DD"/><span class="muted">止</span><input v-model="form.to" placeholder="YYYY-MM-DD"/></div>
        <div class="row"><button @click="recent(1)">今天</button><button @click="recent(7)">近 7 天</button><button @click="recent(30)">近 30 天</button></div>
        <div class="row"><button class="primary" :disabled="!!busy" @click="apply(false)">应用</button><button :disabled="!!busy" @click="apply(true)">清空</button></div>
      </div>
      <div v-else class="sheet content">
        <div class="muted">{{path}} · {{repo.currentBranch || 'HEAD'}}</div>
        <div class="question"><strong>{{confirm.label}}</strong> {{confirm.target}}</div>
        <template v-if="confirm.kind==='commit'">
          <div class="question">{{draft.message}}<div v-if="draft.body">{{draft.body}}</div></div>
          <div class="muted">提交当前暂存区（{{staged}} 个文件），提交可能触发仓库钩子。</div>
        </template>
        <div v-else-if="confirm.kind==='push'">将当前提交推送到 Git 配置的远端。此操作会更新远程仓库。</div>
        <div v-else-if="confirm.kind==='pull'">从上游拉取并快进当前分支，工作区文件可能改变。</div>
        <div v-else-if="confirm.kind==='fetch'">从所有已配置的远端抓取更新。</div>
        <div v-else-if="confirm.kind==='stage-all'">包含所有未跟踪文件，请核对是否包含密钥。</div>
        <div v-else-if="confirm.kind==='unstage-all'">清空暂存区，保留工作区中的修改。</div>
        <div v-else-if="confirm.kind==='stage'">请先核对文件中已没有冲突标记。</div>
        <div v-else>切换分支会更新工作区，请先检查未提交的修改。</div>
        <div class="row"><button class="primary" :disabled="!!busy" @click="execute(confirm)">确认{{confirm.label}}</button></div>
      </div>
    </section>
    <div v-else-if="!snapshot" class="card grow empty">
      <template v-if="!busy"><strong>{{path?'无法读取仓库':'工作区内未发现 Git 仓库'}}</strong><button class="link" @click="scan">重新扫描</button></template>
    </div>
    <template v-else>
      <div class="row">
        <button :class="{on:tab==='changes' && !selected}" :disabled="!!busy" @click="showChanges">更改</button>
        <button :class="{on:tab==='history' || selected}" :disabled="!!busy" @click="diff=null;tab='history'">历史</button>
        <button v-if="selected" class="hash" @click="tab='changes'">{{selected.shortSha}}</button>
        <button v-if="filter" class="link" @click="toggle('filter')">已筛选</button>
        <span class="grow cut muted">{{repo.state?.operationLabel}}</span>
      </div>
      <div class="work" :class="tab">
        <section class="card timeline" v-if="tab==='diff'">
          <div class="row head">
            <button @click="tab='changes'">返回</button><strong class="grow cut" :title="file.path">{{file.path}}</strong>
            <span class="plus">+{{diff.additions}}</span><span class="minus">−{{diff.deletions}}</span>
            <button class="link" v-if="!selected" :disabled="!!busy" @click="stage(file)">{{file.staged?'取消暂存':'暂存'}}</button>
          </div>
          <div class="content diff" :key="file.path+diffPage+(file.staged?'index':'')">
            <div class="empty" v-if="!lines.length">{{diff.binary?'二进制文件':diff.tooLarge?'文件过大，请在高级界面查看':'没有可显示的文本差异'}}</div>
            <div v-for="(line,i) in visibleLines" :key="i" class="row patch" :class="line.type">
              <template v-if="line.type!=='hunk'">
                <span class="number">{{line.oldLine}}</span><span class="number">{{line.newLine}}</span>
                <span>{{line.type==='add'?'+':line.type==='del'?'−':' '}}</span>
              </template>
              <span class="content-text">{{line.content.slice(0,1600)}}{{line.content.length>1600?'…':''}}</span>
            </div>
          </div>
          <div v-if="lines.length>diffSize" class="row page"><button :disabled="!diffPage" @click="diffPage--">上一页</button><span>{{diffPage+1}}</span><button :disabled="(diffPage+1)*diffSize>=lines.length" @click="diffPage++">下一页</button></div>
        </section>
        <section v-else class="card timeline">
          <div class="row head"><strong class="grow">提交历史</strong><span class="count">{{snapshot.page?.total ?? commits.length}}</span><button class="link" @click="toggle('filter')">筛选</button></div>
          <div class="content" :key="offset+path">
            <div v-if="!commits.length" class="empty">{{filter?'没有匹配的提交':'还没有提交'}}</div>
            <div class="row commit" v-for="row in commits" :key="row.commit.sha" :class="{selected:selected?.sha===row.commit.sha}">
              <svg :viewBox="'0 0 '+lanes+' 48'" :style="{width:lanes+'px'}" fill="none">
                <path v-for="(line,i) in row.paths" :key="i" :stroke="line.color" stroke-width="1.8" :d="line.d"/>
                <circle :cx="row.x" cy="24" r="4" :fill="row.color"/>
              </svg>
              <div class="grow">
                <button class="subject" :title="row.commit.subject" :disabled="!!busy" @click="inspect(row.commit)">{{row.commit.subject || row.commit.shortSha}}</button>
                <div class="row meta">
                  <span class="hash">{{row.commit.shortSha}}</span>
                  <span v-if="row.commit.refs?.length" class="cut ref">{{row.commit.refs[0].label || row.commit.refs[0].name}}</span>
                  <span class="cut grow">{{row.commit.author?.name}}</span><span class="extra">{{row.commit.date?.slice(0,10)}}</span>
                </div>
              </div>
            </div>
          </div>
          <div class="row page" v-if="offset || snapshot.page?.hasMore">
            <button :disabled="!!busy || !offset" @click="history(offset-pageSize)">上一页</button><span>{{offset/pageSize+1}}</span>
            <button :disabled="!!busy || !snapshot.page?.hasMore" @click="history(offset+pageSize)">下一页</button>
          </div>
        </section>
        <section class="card files">
          <div class="row head">
            <strong class="cut grow">{{selected?'提交文件':'本地更改'}}</strong><span class="count">{{files.length}}</span>
            <button v-if="selected" @click="showChanges">返回更改</button>
            <template v-else>
              <button v-if="changes.length>staged" :disabled="!!busy" @click="ask('stage-all','全部暂存')">全部暂存</button>
              <button v-if="staged" :disabled="!!busy" @click="ask('unstage-all','全部取消')">全部取消</button>
            </template>
          </div>
          <div class="content" :key="path+filePage+(selected?.sha || '')">
            <div v-if="selected" class="details">{{selected.subject}}<div class="meta">{{selected.author?.name}} · {{selected.shortSha}}</div>{{selected.body?.slice(0,2000)}}</div>
            <div class="empty" v-if="!files.length">{{selected?'没有文件变更':'工作区干净'}}</div>
            <div v-for="item in visibleFiles" :key="item.path+item.staged" class="row entry" :class="{selected:file===item && tab==='diff'}">
              <span class="mark" :class="item.status">{{status[item.status] || '·'}}</span>
              <button class="name" :title="item.path" :disabled="!!busy" @click="preview(item)">{{item.path}}</button>
              <span v-if="item.additions" class="extra plus">+{{item.additions}}</span><span v-if="item.deletions" class="extra minus">−{{item.deletions}}</span>
              <button class="compact" :class="item.staged?'muted':'link'" v-if="!selected" :disabled="!!busy" @click="stage(item)">{{item.staged?'取消暂存':'暂存'}}</button>
            </div>
          </div>
          <div v-if="files.length>pageSize" class="row page"><button :disabled="!filePage" @click="filePage--">上一页</button><span>{{filePage+1}}</span><button :disabled="(filePage+1)*pageSize>=files.length" @click="filePage++">下一页</button></div>
          <div class="form" v-if="!selected" :key="path">
            <input v-model="draft.message" placeholder="提交摘要" maxlength="500" :disabled="!!busy"/>
            <textarea v-if="draft.expanded" v-model="draft.body" placeholder="详细说明" maxlength="8000" :disabled="!!busy"></textarea>
            <div class="row">
              <button class="muted" @click="draft.expanded=!draft.expanded">{{draft.expanded?'收起':'说明'}}</button>
              <span class="muted grow cut">已暂存 {{staged}}</span>
              <button class="primary" :disabled="!!busy || !staged || !draft.message.trim()" @click="ask('commit','提交')">提交</button>
            </div>
          </div>
        </section>
      </div>
    </template>
  </div>`,
}
