import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import { syncThemePreference } from './lib/applyTheme'
import { scanRepositories, startupError, workspace } from './lib/workspace'
import { useUiStore } from './stores/ui'
import { useRepositoryStore } from './stores/repository'
import 'splitpanes/dist/splitpanes.css'
import './assets/theme.css'

async function bootstrap() {
  const pinia = createPinia()
  const repo = useRepositoryStore(pinia)
  const ui = useUiStore(pinia)
  repo.screen = 'restoring'
  createApp(App).use(pinia).mount('#app')
  try {
    await ui.hydrate()
    syncThemePreference(ui.theme)
    await repo.init()
    const [path] = await scanRepositories()
    if (!path) throw new Error(workspace.value.truncated
      ? '工作区仅扫描了部分目录，未发现仓库。请打开更小的工作区。'
      : '工作区中未发现可用的 Git 仓库，请检查目录后重新加载。')
    if (await repo.openRepository(path, { silent: true })) return
    startupError.value = '未能打开 Git 仓库，请检查工作区与 Git 配置。'
  } catch (err) {
    startupError.value = err instanceof Error ? err.message : String(err)
  }
  repo.screen = 'startup'
}

void bootstrap()
