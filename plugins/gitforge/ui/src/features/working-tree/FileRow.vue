<script setup lang="ts">
import { computed } from 'vue'
import { Copy, ExternalLink, FileX, GitMerge, History, RotateCcw } from '@lucide/vue'
import ContextMenu from '@/components/ui/ContextMenu.vue'
import type { MenuItem } from '@/components/ui/menu'
import { cn } from '@/lib/utils'
import type { FileListView } from '@/lib/preferences'
import { STATUS_META } from './fileStatus'
import FileTypeIcon from './FileTypeIcon.vue'
import type { WorkingTreeFile } from '@/types/git'
import { useRepositoryStore } from '@/stores/repository'
import { useRepoDiffStore } from '@/stores/repoDiff'
import { useSelectionStore } from '@/stores/selection'
import { useToastStore } from '@/stores/toast'

const props = withDefaults(
  defineProps<{ file: WorkingTreeFile; readonly?: boolean; view?: FileListView }>(),
  { view: 'path' },
)
const repo = useRepositoryStore()
const diffStore = useRepoDiffStore()
const selection = useSelectionStore()
const toast = useToastStore()

const meta = computed(() => STATUS_META[props.file.status])
const selected = computed(
  () => diffStore.selectedFilePath === props.file.path && diffStore.selectedFileStaged === props.file.staged,
)
const hasDiffStats = computed(() => props.file.additions > 0 || props.file.deletions > 0)
const diffStatsTitle = computed(
  () => `+${props.file.additions} −${props.file.deletions}`,
)

const menu = computed<MenuItem[]>(() => {
  const historyItem: MenuItem = {
    label: '查看文件历史',
    icon: History,
    onSelect: () => void diffStore.openFileHistory(props.file.path),
  }

  if (props.readonly) {
    const items: MenuItem[] = [
      { label: '复制路径', icon: Copy, onSelect: copyPath },
      { label: '查看差异', icon: ExternalLink, onSelect: () => diffStore.selectFile(props.file.path, { staged: props.file.staged }) },
      historyItem,
    ]
    if (selection.selectedSha) {
      items.push({
        label: '从此版本还原文件',
        icon: RotateCcw,
        danger: true,
        onSelect: () =>
          void repo.runAction({
            kind: 'restore-file',
            target: props.file.path,
            meta: { sha: selection.selectedSha },
          }),
      })
    }
    return items
  }
  if (props.file.status === 'conflicted') {
    return [
      {
        label: '采用当前版本',
        icon: GitMerge,
        onSelect: () => void repo.resolveConflictOurs(props.file.path),
      },
      {
        label: '采用传入版本',
        icon: GitMerge,
        onSelect: () => void repo.resolveConflictTheirs(props.file.path),
      },
      {
        label: '标为已解决',
        onSelect: () => void repo.markConflictResolved(props.file.path),
      },
      { separator: true },
      { label: '复制路径', icon: Copy, onSelect: copyPath },
      {
        label: '解决冲突',
        icon: ExternalLink,
        onSelect: () => diffStore.selectFile(props.file.path, { staged: props.file.staged }),
      },
    ]
  }
  return [
    {
      label: props.file.staged ? '取消暂存' : '暂存更改',
      onSelect: () => repo.toggleStaged(props.file.id),
    },
    {
      label: '丢弃更改',
      icon: FileX,
      danger: true,
      onSelect: () => void repo.runAction({ kind: 'discard-file', target: props.file.path }),
    },
    { separator: true },
    { label: '复制路径', icon: Copy, onSelect: copyPath },
    {
      label: '查看差异',
      icon: ExternalLink,
      onSelect: () => diffStore.selectFile(props.file.path, { staged: props.file.staged }),
    },
    historyItem,
  ]
})


function copyPath(): void {
  void navigator.clipboard?.writeText(props.file.path)
  toast.push('Copied path to clipboard', 'info')
}
</script>

<template>
  <ContextMenu :items="menu">
    <div
      class="flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 transition-colors hover:bg-[var(--color-hover)]"
      :class="cn(selected && 'bg-[var(--color-accent-soft)]')"
      :title="file.path"
      @click="diffStore.selectFile(file.path, { staged: file.staged })"
    >
      <input
        v-if="!readonly && file.status !== 'conflicted'"
        type="checkbox"
        class="size-3.5 shrink-0 cursor-pointer accent-[var(--color-accent-strong)]"
        :checked="file.staged"
        :disabled="!!repo.busyAction"
        :title="file.staged ? '取消暂存文件' : '暂存文件'"
        :aria-label="file.staged ? '取消暂存文件' : '暂存文件'"
        @click.stop.prevent="repo.toggleStaged(file.id)"
      />
      <span
        class="flex size-4 shrink-0 items-center justify-center"
        :style="{ color: meta.color }"
        :title="meta.label"
      >
        <component
          v-if="meta.icon"
          :is="meta.icon"
          :size="10"
          :stroke-width="2.5"
        />
        <template v-else>{{ meta.letter }}</template>
      </span>
      <FileTypeIcon :path="file.path" />
      <span class="min-w-0 truncate text-[13px] text-[var(--color-fg)]">{{ file.fileName }}</span>
      <span class="min-w-0 flex-1 truncate text-[11px] text-[var(--color-fg-subtle)]">
        {{ view === 'path' ? file.directory : '' }}
      </span>
      <span
        v-if="hasDiffStats"
        class="shrink-0 font-mono text-[11px] leading-none"
        :title="diffStatsTitle"
      >
        <span v-if="file.additions > 0" class="text-[var(--color-success)]"
          >+{{ file.additions }}</span
        ><span v-if="file.additions > 0 && file.deletions > 0" class="text-[var(--color-fg-subtle)]">
          {{ ' ' }}</span
        ><span v-if="file.deletions > 0" class="text-[var(--color-danger)]"
          >−{{ file.deletions }}</span
        >
      </span>

    </div>
  </ContextMenu>
</template>
