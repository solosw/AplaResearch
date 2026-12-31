const style = document.createElement('style')
style.textContent = css
document.head.append(style)
document.documentElement.lang = language

const tr = (zh, en) => language === 'en' ? en : zh
const labels = {
  profiles: tr('Agent 配置', 'Profiles'), add: tr('新建', 'New'),
  remove: tr('删除配置', 'Remove'), clear: tr('清空自定义 Agent', 'Remove custom Agents'),
  name: tr('名称', 'Name'), command: tr('启动程序', 'Command'),
  path: tr('命令名或程序的绝对路径', 'Command name or absolute path'),
  args: tr('启动参数', 'Arguments'), lines: tr('每行一个，无需引号', 'One per line, no quotes needed'),
  warning: tr('参数以明文保存，请勿填写密码或密钥。', 'Arguments are stored as plain text. Keep secrets out.'),
  shared: tr('此内核的所有对话共享配置。默认使用已安装的 SolCode，找不到时自动下载并校验。', 'Shared across chats on this core. SolCode is downloaded and verified only if it is not already installed.'),
  duplicate: tr('该名称已存在，请从列表选择它进行编辑。', 'Name already in use. Select that profile to edit it.'),
  save: tr('保存', 'Save'), copy: tr('另存为新配置', 'Save as new'), reset: tr('撤销修改', 'Revert'),
  saving: tr('保存中…', 'Saving…'), saved: tr('已保存', 'Saved'), loading: tr('正在读取配置…', 'Loading profiles…'),
  retry: tr('重试', 'Retry'), changed: tr('尚未保存', 'Unsaved changes'),
}

function errorMessage(error) {
  if (language !== 'en') return error.message
  const messages = [
    ['密码或密钥', 'Remove passwords and keys. Sign in with the Agent’s own tools.'],
    ['名称和程序', 'Use a name of up to 120 bytes and a command name or absolute path.'],
    ['另一个窗口', 'Another window is saving. Try again shortly.'],
    ['配置文件无效', 'Invalid Agent profiles. Back up and repair agents.json in the plugin data directory, or move it aside and reopen settings to restore presets.'],
    ['超过 64 KiB', 'Agent profiles exceed the 64 KiB limit.'],
    ['工作区不匹配', 'The workspace changed. Reopen settings.'],
    ['未找到启动程序', 'Command not found. Install the Agent on the core host or enter the absolute path to its executable.'],
    ['启动程序不可执行', 'Cannot execute this file. Check its type and permissions on the core host or choose another program.'],
    ['启动程序的绝对路径', 'Use an absolute path or a command name. Enter arguments separately.'],
  ]
  return messages.find(([text]) => error.message.includes(text))?.[1] || error.message
}

function fields(agent) {
  return { name: agent?.name || '', command: agent?.command || '', args: agent?.args?.join('\n') || '' }
}

export default {
  components: { AgentRemoval },
  data: () => ({
    removing: null, en: language === 'en',
    labels, agents: [], workspace: '', selected: '', drafts: new Map(),
    pending: false, error: '', saved: false,
  }),
  computed: {
    editor() { return this.drafts.get(this.selected) },
    customAgents() { return this.agents.filter(a => !a.builtin) },
    selectedCustom() { return this.customAgents.find(a => a.name === this.selected) },
    name() { return this.editor.name.trim() },
    programWarning() {
      const agent = this.agents.find(a => a.name === this.selected)
      if (agent?.problem && agent.command === this.editor.command.trim()) return errorMessage({ message: agent.problem })
    },
    duplicate() { return this.name !== this.selected && this.agents.some(a => a.name === this.name) },
    dirty() {
      const original = fields(this.agents.find(a => a.name === this.selected))
      return Object.keys(original).some(key => this.editor[key] !== original[key])
    },
    canSave() { return !this.pending && this.name && this.editor.command.trim() && !this.duplicate && this.dirty },
  },
  mounted() { this.load() },
  methods: {
    async load() {
      this.pending = true
      this.error = ''
      try {
        const { agents, workspace } = await apla.call('chat.info', {})
        this.agents = agents
        this.workspace = workspace
        this.select(agents[0])
      } catch (error) { this.error = errorMessage(error) }
      finally { this.pending = false }
    },
    select(agent) {
      this.error = ''
      this.saved = false
      this.selected = agent?.name || ''
      if (!this.drafts.has(this.selected)) this.drafts.set(this.selected, fields(agent))
      if (!agent) this.$nextTick(() => this.$refs.name.focus())
    },
    revert() {
      this.drafts.delete(this.selected)
      this.select(this.agents.find(a => a.name === this.selected))
    },
    removed({ agents }) {
      for (const a of this.removing) this.drafts.delete(a.name)
      this.removing = null
      this.agents = agents
      this.select(this.selected ? agents.find(a => a.name === this.selected) || agents[0] : null)
    },
    async save() {
      if (!this.canSave) return
      this.pending = true
      this.error = ''
      try {
        const agent = { name: this.name, command: this.editor.command.trim(), args: this.editor.args.split('\n').filter(Boolean) }
        const result = await apla.call('chat.save', { folder: this.workspace, agent })
        this.agents = result.agents
        this.drafts.delete(this.selected)
        this.select(this.agents.find(a => a.name === agent.name))
        this.saved = true
        this.$nextTick(() => this.$refs.list.querySelector('[aria-current=true]')?.scrollIntoView({ block: 'nearest' }))
      } catch (error) { this.error = errorMessage(error) }
      finally { this.pending = false }
    },
  },
  template: `
    <main v-if="editor">
      <aside>
        <header><strong>{{ labels.profiles }}</strong>
          <button class="add" :disabled="pending" @click="select()" :aria-pressed="selected === ''">
            <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2v12M2 8h12"/></svg>{{ labels.add }}
          </button>
        </header>
        <nav ref="list" :aria-label="labels.profiles">
          <button v-for="a in agents" :key="a.name" class="profile" :disabled="pending" :aria-current="a.name === selected" @click="select(a)">
            <svg viewBox="0 0 20 20" aria-hidden="true"><rect x="2" y="4" width="16" height="12" rx="3"/><path d="m6 8 2 2-2 2m4 0h4"/></svg>
            <span><b :title="a.name">{{ a.name }}</b><small :title="a.command">{{ a.command }}</small></span>
          </button>
        </nav>
        <button v-if="customAgents.length" class="clear-agents" :disabled="pending" @click="removing=customAgents">{{ labels.clear }}</button>
      </aside>
      <section class="editor" @input="saved = false; error = ''">
        <label>{{ labels.name }}<input ref="name" name="name" autocomplete="off" v-model="editor.name" :disabled="pending" placeholder="SolCode" required></label>
        <label>{{ labels.command }}<input name="command" autocomplete="off" v-model="editor.command" :disabled="pending" :placeholder="labels.path" spellcheck="false" required></label>
        <label>{{ labels.args }} <small>{{ labels.lines }}</small>
          <textarea name="args" v-model="editor.args" :disabled="pending" rows="2" spellcheck="false" placeholder="--acp"></textarea>
        </label>
        <div class="note">{{ labels.warning }}</div>
        <footer>
          <span v-if="error || duplicate" role="alert">{{ error || labels.duplicate }}</span>
          <span v-else role="status">{{ saved ? labels.saved : dirty ? labels.changed : '' }}</span>
          <button v-if="selectedCustom" class="remove-agent" :disabled="pending" @click="removing=[selectedCustom]">{{ labels.remove }}</button>
          <button type="button" :disabled="!dirty || pending" @click="revert">{{ labels.reset }}</button>
          <button class="primary" :disabled="!canSave" @click="save">{{ pending ? labels.saving : selected && name !== selected ? labels.copy : labels.save }}</button>
        </footer>
        <small v-if="programWarning" role="alert">{{ programWarning }}</small>
        <small>{{ labels.shared }}</small>
      </section>
      <AgentRemoval v-if="removing" :workspace="workspace" :targets="removing" :en="en" @close="removing=null" @removed="removed"/>
    </main>
    <div v-else class="loading" role="status">{{ error || labels.loading }}
      <button v-if="error" class="primary" @click="load">{{ labels.retry }}</button>
    </div>`,
}
