
async function mount() {
  const { default: component } = await import('./page.js')
  if (!component || (typeof component.template !== 'string' && typeof component.render !== 'function')) {
    throw new Error('请默认导出带有 template 或 render 的 Vue 组件')
  }
  const app = Vue.createApp(component)
  app.config.errorHandler = showError
  app.config.globalProperties.apla = apla
  app.mount('#app')
}

mount().catch(showError)
