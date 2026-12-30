<script setup lang="ts">
import { computed } from 'vue'
import HistoryFilter from './HistoryFilter.vue'
import RepositoryPicker from './RepositoryPicker.vue'
import {
  ArchiveRestore,
  ArrowDown,
  ArrowDownUp,
  ArrowUp,
  Check,
  ChevronDown,
  Cherry,
  CloudDownload,
  Command,
  History,
  PanelLeft,
  Files,
  GitBranch,
  GitMerge,
  Inbox,
  ListTree,
  Loader2,
  MoreHorizontal,
  RotateCcw,
  RotateCw,
  Spline,
  Settings,
  Workflow,
} from '@lucide/vue'
import IconButton from '@/components/ui/IconButton.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import DropdownMenu from '@/components/ui/DropdownMenu.vue'
import type { MenuItem } from '@/components/ui/menu'
import { useRepositoryStore } from '@/stores/repository'
import { useInteractiveRebaseStore } from '@/stores/interactiveRebase'
import { useSelectionStore } from '@/stores/selection'
import { useUiStore } from '@/stores/ui'
import type { GitActionKind } from '@/types/git'
import { formatBindings } from '@/lib/keybindings'

const repo = useRepositoryStore()
const selection = useSelectionStore()
const interactiveRebase = useInteractiveRebaseStore()
const ui = useUiStore()

const pullShortcut = computed(() => formatBindings(ui.keybindings.pull))
const pushShortcut = computed(() => formatBindings(ui.keybindings.push))
const paletteShortcut = computed(() => formatBindings(ui.keybindings.commandPalette))
const searchShortcut = computed(() => formatBindings(ui.keybindings.globalSearch))
const refreshShortcut = computed(() => formatBindings(ui.keybindings.refresh))

function run(kind: GitActionKind, target?: string): void {
  void repo.runAction({ kind, target })
}

const isBusy = (kind: GitActionKind): boolean => repo.busyAction === kind

const branchSwitching = computed(() => repo.branchSwitching)

const branchMenu = computed<MenuItem[]>(() => [
  { label: ui.leftCollapsed ? '管理分支…' : '收起分支面板', icon: PanelLeft, onSelect: () => ui.toggleLeft() },
  { separator: true },
  ...repo.localBranches.slice(0, 8).map((branch) => ({
    label: branch.name,
    icon: branch.isCurrent ? Check : GitBranch,
    onSelect: () => repo.checkoutBranch(branch.name),
  })),
])

const remoteMenu = computed<MenuItem[]>(() => {
  const items: MenuItem[] = [{ label: '抓取', icon: CloudDownload, onSelect: () => run('fetch') }]
  if (ui.isAdvanced) {
    items.push({ label: '同步', icon: ArrowDownUp, onSelect: () => run('sync') })
  }
  items.push(
    { separator: true },
    { label: '抓取全部', icon: CloudDownload, onSelect: () => run('fetch-all') },
    { label: '清理失效远程分支', onSelect: () => run('prune') },
    { label: '推送标签', onSelect: () => run('push-tags') },
  )
  return items
})

const mergeMenu = computed<MenuItem[]>(() => [
  { label: '合并', icon: GitMerge, onSelect: () => repo.mergeBranch() },
  {
    label: '压缩合并',
    icon: GitMerge,
    shortcut: '--squash',
    onSelect: () => repo.mergeBranch('squash'),
  },
])

const workflowMenu = computed<MenuItem[]>(() => [
  {
    label: '开始二分查找…',
    disabled: repo.inProgressOperation,
    onSelect: () => void repo.startBisect(),
  },
  { separator: true },
])

const moreMenu = computed<MenuItem[]>(() => {
  const items: MenuItem[] = [
    { label: '远程操作', icon: CloudDownload, children: remoteMenu.value },
  ]
  if (ui.isAdvanced) {
    items.push(
      { label: '储藏', icon: Inbox, onSelect: () => repo.stashChanges() },
      { label: '弹出储藏', icon: ArchiveRestore, onSelect: () => run('pop-stash') },
    )
    items.push({
      label: '拣选提交',
      icon: Cherry,
      onSelect: () => repo.cherryPickCommit(selection.selectedSha ?? undefined),
    })
  }
  items.push({ label: '合并', icon: GitMerge, children: mergeMenu.value })
  if (ui.isAdvanced) {
    items.push({ label: '变基', icon: Spline, onSelect: () => repo.rebaseOnto() })
    items.push({
      label: '交互式变基',
      icon: ListTree,
      onSelect: () => interactiveRebase.open(),
    })
    items.push({ label: '二分查找', icon: Workflow, children: workflowMenu.value })
  }
  items.push({ separator: true })
  items.push({ label: '重置…', icon: RotateCcw, onSelect: () => repo.resetTo('reset-mixed') })
  items.push(
    { separator: true },
    { label: '命令面板', icon: Command, shortcut: paletteShortcut.value, onSelect: () => ui.toggleCommandPalette() },
    { label: '设置', icon: Settings, onSelect: () => ui.openSettings() },
  )
  return items
})

defineProps<{ history: boolean }>()
defineEmits<{ changes: []; history: [] }>()
</script>

<template>
  <header class="shrink-0 border-b border-[var(--color-border)] text-[13px] select-none">
    <div class="tools">
    <nav class="flex h-full shrink-0 gap-1" aria-label="Git 视图">
      <button class="view" :aria-pressed="!history" @click="$emit('changes')"><Files :size="14" />更改</button>
      <button class="view" :aria-pressed="history" @click="$emit('history')"><History :size="14" />历史</button>
    </nav>
    <div class="branch flex min-w-0 items-center">
    <RepositoryPicker />
    <DropdownMenu :items="branchMenu" align="start">
      <button
        class="focus-ring flex h-7 min-w-0 items-center gap-1.5 rounded px-1.5 hover:bg-[var(--color-hover)]"
        :disabled="branchSwitching"
        :title="repo.currentBranch?.name"
        aria-label="分支"
      >
        <Loader2 v-if="branchSwitching" :size="14" class="shrink-0 animate-spin" />
        <GitBranch v-else :size="14" class="shrink-0" />
        <span class="max-w-[32vw] truncate">{{ repo.currentBranch?.name ?? '分支' }}</span>
        <ChevronDown :size="13" class="shrink-0" />
      </button>
    </DropdownMenu>
    </div>
    <SearchInput
      v-model="selection.graphFilter"
      class="filter min-w-0"
      placeholder="搜索提交和文件"
      :title="'输入关键词高亮提交，按回车搜索仓库 · ' + searchShortcut"
      @keydown.esc="selection.setGraphFilter('')"
      @keydown.enter="!$event.isComposing && repo.openSearch()"
    />
    <div class="actions flex shrink-0 items-center">
      <HistoryFilter @applied="$emit('history')" />
      <IconButton :icon="RotateCw" label="刷新" :shortcut="refreshShortcut" :busy="isBusy('refresh')" @click="run('refresh')" />
      <IconButton :icon="ArrowDown" label="拉取" :shortcut="pullShortcut" :busy="isBusy('pull')" @click="run('pull')" />
      <IconButton :icon="ArrowUp" label="推送" :shortcut="pushShortcut" :busy="isBusy('push')" @click="run('push')" />
      <DropdownMenu :items="moreMenu" align="end">
        <IconButton :icon="MoreHorizontal" label="更多操作" />
      </DropdownMenu>
    </div>
    </div>
  </header>
</template>

<style scoped>
header { container-type: inline-size; }
.tools {
  display: grid;
  grid-template-columns: auto minmax(164px, auto) minmax(114px, 1fr) auto;
  grid-template-areas: 'views branch filter actions';
  gap: 4px 8px;
  align-items: center;
  padding: 6px 8px;
}
nav { grid-area: views; }
.filter { grid-area: filter; height: 30px; border-color: var(--color-border); border-radius: 8px; }
.actions { grid-area: actions; }
.branch { grid-area: branch; gap: 3px; }
.branch > button { max-width: 150px; }
.branch > button:last-child { max-width: 110px; }
.view {
  display: flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px 0;
  border-bottom: 2px solid transparent;
  color: var(--color-fg-muted);
}
.view:hover { background: var(--color-hover); }
.view[aria-pressed='true'] {
  color: var(--color-fg);
  border-color: var(--color-accent);
}
@container (max-width: 640px) {
  .tools {
    grid-template-columns: auto minmax(0,1fr) auto;
    grid-template-areas: 'filter filter actions' 'views branch branch';
    padding-bottom: 0;
  }
  .branch { justify-self: end; }
  .view { padding-inline: 5px; }
}
@media (max-height: 480px) {
  @container (min-width: 420px) and (max-width: 640px) {
    .tools {
      grid-template-columns: auto minmax(105px, 140px) minmax(0,1fr) auto;
      grid-template-areas: 'views branch filter actions';
      padding-block: 3px;
      column-gap: 3px;
    }
    .view svg, .branch :deep(button svg:last-child) { display: none; }
    .branch :deep(button) { gap: 3px; padding-inline: 3px; }
    .actions :deep(button) { width: 26px; }
  }
}
@container (max-width: 340px) {
  .tools { gap: 2px; padding-inline: 4px; }
  .actions :deep(button) { width: 26px; }
  .view svg { display: none; }
}
</style>
