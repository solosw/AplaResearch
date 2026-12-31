const AgentRemoval = {
  props: ['targets', 'workspace', 'en'],
  emits: ['close', 'removed'],
  data: () => ({ pending: false, error: '' }),
  mounted() { this.$el.showModal() },
  beforeUnmount() { this.$el.close() },
  methods: {
    async remove() {
      if (this.pending) return
      this.pending = true
      this.error = ''
      try {
        const agents = this.targets.map(({name, command, args}) => ({name, command, args}))
        const result = await apla.call('chat.deleteAgents', {folder: this.workspace, agents})
        this.$emit('removed', result)
      } catch (e) {
        this.error = this.en ? 'Could not remove profiles. Reopen settings and check for changes.' : e.message
      } finally { this.pending = false }
    },
  },
  template: `<dialog class="dialog card agent-removal" aria-labelledby="remove-agent-title" @click.stop @cancel.prevent="!pending && $emit('close')" @keydown.esc.stop.prevent="!pending && $emit('close')">
    <h2 id="remove-agent-title">{{ en ? 'Remove Agent profiles?' : '删除 Agent 配置？' }}</h2>
    <ul><li v-for="a in targets" :key="a.name">{{ a.name }}</li></ul>
    <small>{{ en ? 'This affects all workspaces on this core. Active connections and history are kept. To reconnect later, add the same name again.' : '此内核的全部工作区都会移除以上配置。已有连接和对话历史保留，断开后需重新添加同名配置才能继续原对话。' }}</small>
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="actions">
      <button type="button" autofocus :disabled="pending" @click="$emit('close')">{{ en ? 'Cancel' : '取消' }}</button>
      <button type="button" class="remove-agent" :disabled="pending" @click="remove">{{ en ? 'Remove' : '确认删除' }}</button>
    </div>
  </dialog>`,
}
