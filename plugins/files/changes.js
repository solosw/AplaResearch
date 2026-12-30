const style = document.createElement('style')
style.textContent = `
* { box-sizing: border-box }
.changes {
  --line: var(--vscode-panel-border, color-mix(in srgb, currentColor 14%, transparent));
  --muted: var(--vscode-descriptionForeground, color-mix(in srgb, currentColor 70%, transparent));
  --accent: var(--vscode-focusBorder, #3885dc);
  --green: var(--vscode-gitDecoration-addedResourceForeground, #188349);
  --red: var(--vscode-gitDecoration-deletedResourceForeground, #bd3d41);
  --amber: var(--vscode-gitDecoration-modifiedResourceForeground, #a1640b);
  --mono: var(--vscode-editor-font-family, monospace);
  display: flex; flex-direction: column; height: 100vh; font-size: .94rem;
}
.vscode-dark .changes, .vscode-high-contrast .changes {
  --green: var(--vscode-gitDecoration-addedResourceForeground, #78cf94);
  --red: var(--vscode-gitDecoration-deletedResourceForeground, #ff8984);
  --amber: var(--vscode-gitDecoration-modifiedResourceForeground, #e5b673);
}
button { color: inherit; font: inherit; background: none; border: none; cursor: pointer; padding: 0 }
button:hover { background: var(--vscode-list-hoverBackground, color-mix(in srgb, currentColor 6%, transparent)) }
button:disabled { opacity: .5; cursor: default }
:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px }
header, .details, .file, .refresh { display: flex; align-items: center; gap: .6rem }
header, .details { min-height: 2.8rem; padding: .35rem .85rem; border-bottom: 1px solid var(--line); flex: none }
header strong { font-size: 1rem }
.count { font-variant-numeric: tabular-nums; padding: 0 .5em; border-radius: 1em; background: color-mix(in srgb, currentColor 9%, transparent) }
.refresh { margin-left: auto; gap: .35rem; padding: .25rem .45rem; border-radius: 4px }
.refresh svg { width: 1.15rem; height: 1.15rem }
.workspace { flex: 1; min-height: 0; display: grid; grid-template-columns: clamp(14rem, 29%, 23rem) minmax(0, 1fr) }
nav { overflow: auto; padding: .35rem 0; border-right: 1px solid var(--line); background: var(--vscode-sideBar-background, transparent); color: var(--vscode-sideBar-foreground, inherit) }
.file { width: 100%; padding: .45rem .8rem; text-align: left; border-left: 3px solid transparent }
.file[aria-current] { background: var(--vscode-list-inactiveSelectionBackground, color-mix(in srgb, var(--accent) 13%, transparent)); color: var(--vscode-list-inactiveSelectionForeground, inherit); border-left-color: var(--accent) }
.name { min-width: 0; flex: 1 }
.snapshot { display: flex; flex-direction: column }
.snapshot section { flex: 1 }
.source { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted) }
.name b, .name small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: pre }
.name b { font-weight: 500 }
.name small { color: var(--muted); font-size: .87em }
.status { font-size: .9em; flex: none; font-weight: 500 }
.added { color: var(--green) }
.deleted, .conflict, [role=alert] { color: var(--red) }
.modified { color: var(--amber) }
section { min-height: 0; display: flex; flex-direction: column }
.details { font-variant-numeric: tabular-nums; max-height: 35%; overflow: auto }
.details .name { font-family: var(--mono); font-size: .95em; overflow-wrap: anywhere; white-space: pre-wrap }
.details small { white-space: pre-wrap; overflow-wrap: anywhere }
.stage { font-size: .88em; color: var(--muted) }
.empty { margin: auto; text-align: center; padding: 1rem; max-width: 100%; overflow: auto; overflow-wrap: anywhere }
.notice { padding: .4rem .85rem; font-size: .9em; color: var(--amber); overflow-wrap: anywhere; overflow: auto; max-height: 25%; flex: none }
.patch { overflow: auto; flex: 1; font: var(--vscode-editor-font-size)/1.6 var(--mono); tab-size: 4 }
.patch::-webkit-scrollbar { width: 12px; height: 12px }
.patch::-webkit-scrollbar-track { background: color-mix(in srgb, currentColor 6%, transparent) }
.patch::-webkit-scrollbar-thumb { background: var(--vscode-scrollbarSlider-background, color-mix(in srgb, currentColor 42%, transparent)); border: 2px solid transparent; background-clip: padding-box; border-radius: 6px; min-width: 24px }
.patch::-webkit-scrollbar-thumb:hover { background-color: var(--vscode-scrollbarSlider-hoverBackground, color-mix(in srgb, currentColor 62%, transparent)) }
.lines { min-width: 100%; width: max-content }
.row { display: flex; white-space: pre; min-height: 1.6em; padding-right: 1em }
.numbers { display: flex; user-select: none; -webkit-user-select: none; color: var(--vscode-editorLineNumber-foreground, var(--muted)); border-right: 1px solid var(--line); margin-right: 1ch }
.numbers span { width: var(--digits); text-align: right; padding-right: 1ch }
.insert { background: var(--vscode-diffEditor-insertedLineBackground, color-mix(in srgb, var(--green) 13%, transparent)) }
.remove { background: var(--vscode-diffEditor-removedLineBackground, color-mix(in srgb, var(--red) 12%, transparent)) }
.insert .numbers { color: var(--green) }
.remove .numbers { color: var(--red) }
.meta, .hunk { padding-left: 1.2ch; color: var(--muted) }
.hunk, .more { background: color-mix(in srgb, var(--accent) 10%, transparent); color: var(--vscode-textLink-foreground, inherit) }
.more { width: 100%; padding: .55rem; position: sticky; left: 0 }
@media (max-width: 660px) {
  .workspace { grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, auto) minmax(0, 1fr) }
  nav { max-height: 28vh; border-right: 0; border-bottom: 1px solid var(--line) }
  .file { padding: .3rem .65rem }
  .file .name { display: flex; align-items: baseline; gap: .6rem }
  .file .name small { flex: 1 }
  .details { gap: .4rem; padding: .3rem .65rem }
  .stage { display: none }
}
`
document.head.append(style)

function describe(file) {
  const { path, status, tone } = file
  const split = path.lastIndexOf('/') + 1
  let label = { added: '新增', modified: '修改', deleted: '删除', conflict: '冲突' }[tone]
  if (status === '??') label = '未跟踪'
  else if (file.oldPath) label = status.includes('C') ? '复制' : '重命名'
  const stage = status === '??' || tone === 'conflict' ? '' :
    status[0] === ' ' ? '未暂存' : status[1] === ' ' ? '已暂存' : '已暂存及未暂存'
  return { ...file, label, stage, name: path.slice(split), dir: path.slice(0, split) || './' }
}

function parsePatch(patch) {
  const lines = patch.diff.split('\n')
  if (!lines.at(-1)) lines.pop()
  let before = 0, after = 0, inHunk = false, inserted = 0, removed = 0, digits = 2
  const rows = lines.map(text => {
    const match = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(text)
    if (match) {
      before = Number(match[1])
      after = Number(match[2])
      inHunk = true
      return { text, kind: 'hunk' }
    }
    // Keep combined conflict hunks verbatim. They have multiple parent columns.
    if (text.startsWith('@@@') || text.startsWith('diff ') || text === '未暂存') inHunk = false
    if (!inHunk || !/^[ +\-]/.test(text)) return { text, kind: 'meta' }
    const add = text[0] === '+', del = text[0] === '-'
    if (add) inserted++
    if (del) removed++
    digits = Math.max(digits, String(before).length, String(after).length)
    return { text, kind: add ? 'insert' : del ? 'remove' : 'context', left: add ? '' : before++, right: del ? '' : after++ }
  })
  return { ...patch, inserted, removed, rows: Object.freeze(rows), digits: (digits + 2) + 'ch' }
}

export default {
  data: () => ({
    files: [], selected: null, patch: null, limit: 0, loading: true, truncated: false,
    snapshot: typeof snapshotMode !== 'undefined' && snapshotMode, caller: '',
    error: '', patchError: '', notice: '', takeError: '', version: 0, taking: false, timer: null,
  }),
  mounted() {
    this.timer = setInterval(this.receive, 1200)
    this.receive(true)
    document.addEventListener('visibilitychange', this.receive)
  },
  beforeUnmount() {
    clearInterval(this.timer)
    this.timer = null
    document.removeEventListener('visibilitychange', this.receive)
    this.version++
  },
  methods: {
    async receive(initial) {
      if (this.taking || (initial !== true && document.hidden)) return
      this.taking = true
      let target
      try {
        // A reused tab can receive several requests while it is hidden.
        for (let i = 0; i < 16; i++) {
          const data = await apla.call('files.take', {})
          if (this.timer === null || !data) break
          target = data
        }
        this.takeError = ''
      } catch (err) { this.takeError = err.message }
      finally { this.taking = false }
      if (this.timer === null || (initial !== true && !target)) return
      if (!this.snapshot) return this.refresh(target?.path)
      this.loading = false
      if (!target) { this.error = '请从来源插件重新打开差异快照'; return }
      this.error = ''
      this.caller = target.caller
      this.selected = { path: target.path }
      this.limit = 800
      this.version++
      this.patch = parsePatch(target)
    },
    async refresh(path) {
      const version = ++this.version
      this.loading = true
      this.error = this.notice = ''
      try {
        const result = await apla.call('files.changes', {})
        if (version !== this.version) return
        this.loading = false
        this.files = result.files.map(describe)
        this.truncated = result.truncated
        const next = this.files.find(f => f.path === (path ?? this.selected?.path))
        if (path && !next) this.notice = '变更列表中未找到 ' + path
        this.selected = null
        if (next || (!path && this.files.length)) this.select(next || this.files[0])
      } catch (err) {
        if (version !== this.version) return
        this.loading = false
        this.error = err.message
      }
    },
    async select(file) {
      const version = ++this.version
      this.selected = file
      this.patch = null
      this.limit = 800
      this.patchError = this.notice = ''
      await this.$nextTick()
      if (version !== this.version) return
      this.$refs.list?.querySelector('[aria-current]')?.scrollIntoView({block: 'nearest'})
      try {
        const patch = await apla.call('files.changes', {path: file.path})
        if (version === this.version) this.patch = parsePatch(patch)
      } catch (err) {
        if (version === this.version) this.patchError = err.message
      }
    },
  },
  template: `
  <main class="changes">
    <header>
      <template v-if="snapshot">
        <strong>只读快照</strong><span class="source" :title="caller">来源 {{ caller }}</span>
      </template>
      <template v-else>
      <strong>Git 变更</strong>
      <span class="count" v-if="!loading && !error">{{ files.length }}{{ truncated ? '+' : '' }}</span>
      <button class="refresh" :disabled="loading" @click="refresh()">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M20 10a8 8 0 1 0-.5 6M20 4v6h-6"/>
        </svg>刷新
      </button>
      </template>
    </header>
    <div class="notice" v-if="takeError || notice" role="status">{{ takeError || notice }}</div>
    <div class="empty" v-if="loading" role="status">正在读取变更…</div>
    <div class="empty" v-else-if="error" role="alert">{{ error }}</div>
    <div class="empty" v-else-if="!snapshot && !files.length">{{ truncated ? '变更列表不完整，没有可显示的文件' : '工作区没有变更' }}</div>
    <div class="workspace" :class="{snapshot}" v-else>
      <nav v-if="!snapshot" ref="list" aria-label="变更文件">
        <div class="notice" v-if="truncated">仅显示部分变更</div>
        <button class="file" v-for="file in files" :key="file.path" :aria-current="file === selected ? 'true' : null"
          :title="file.path + '  ' + file.stage" @click="select(file)">
          <span class="name"><b>{{ file.name }}</b><small>{{ file.dir }}</small></span>
          <span class="status" :class="file.tone">{{ file.label }}</span>
        </button>
      </nav>
      <section v-if="selected" aria-label="文件差异">
        <div class="details">
          <div class="name"><small v-if="selected.oldPath">{{ selected.oldPath }} →</small>{{ selected.path }}</div>
          <span class="stage" v-if="selected.stage">{{ selected.stage }}</span>
          <template v-if="patch && (patch.inserted || patch.removed)">
            <span class="added">+{{ patch.inserted }}</span><span class="deleted">−{{ patch.removed }}</span>
          </template>
        </div>
        <div class="empty" v-if="patchError" role="alert">{{ patchError }}</div>
        <div class="empty" v-else-if="!patch" role="status">正在读取差异…</div>
        <template v-else>
          <div class="notice" v-if="patch.binary">二进制文件，无法显示文本差异</div>
          <div class="notice" v-if="patch.truncated">差异已截断，仅统计显示的部分</div>
          <div class="patch" :key="version" v-if="patch.rows.length" tabindex="0" :style="{'--digits': patch.digits}">
            <div class="lines">
              <div class="row" v-for="(row, i) in patch.rows.slice(0, limit)" :key="i" :class="row.kind">
                <span class="numbers" v-if="row.left !== undefined" aria-hidden="true"><span>{{ row.left }}</span><span>{{ row.right }}</span></span>{{ row.text }}
              </div>
            </div>
            <button class="more" v-if="limit < patch.rows.length" @click="limit += 800">继续显示差异</button>
          </div>
          <div class="empty" v-else-if="!patch.binary">没有文本差异</div>
        </template>
      </section>
      <div class="empty" v-else>选择文件查看差异</div>
    </div>
  </main>`,
}
