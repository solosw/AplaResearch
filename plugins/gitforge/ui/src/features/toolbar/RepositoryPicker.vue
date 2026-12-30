<script setup lang="ts">
import { computed, ref } from 'vue'
import { Check, ChevronDown, FolderGit2, RotateCw } from '@lucide/vue'
import { PopoverContent, PopoverPortal, PopoverRoot, PopoverTrigger } from 'reka-ui'
import { scanRepositories, workspace } from '@/lib/workspace'
import { useRepositoryStore } from '@/stores/repository'

const repo = useRepositoryStore()
const open = ref(false)
const scanning = ref(false)
const query = ref('')
const error = ref('')
const current = computed(() => repo.repository?.path)
const busy = computed(() => scanning.value || repo.loading || repo.refreshing || !!repo.busyAction)
function label(path: string) {
  const root = workspace.value.root
  const separator = root.startsWith('/') ? '/' : '\\'
  if (path === root) return (root.split(separator).pop() || root) + ' · 根目录'
  const offset = root.endsWith(separator) ? root.length : root.length + 1
  return path.slice(offset).split(separator).join('/')
}
const matches = computed(() => workspace.value.repositories.filter(path =>
  label(path).toLowerCase().includes(query.value.trim().toLowerCase())))

async function refresh() {
  scanning.value = true
  error.value = ''
  try {
    await scanRepositories()
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err)
  } finally {
    scanning.value = false
  }
}

async function choose(path: string) {
  if (busy.value) return
  if (path === current.value || await repo.openRepository(path, { silent: true })) {
    open.value = false
  } else {
    error.value = '打开失败，请检查仓库或重新扫描。'
  }
}
</script>

<template>
  <PopoverRoot v-model:open="open" @update:open="query = ''; error = ''">
    <PopoverTrigger as-child>
      <button aria-label="切换仓库" :title="current || '选择仓库'" :disabled="busy"
        class="focus-ring flex h-7 min-w-0 items-center gap-1.5 rounded px-1.5 text-[13px] hover:bg-[var(--color-hover)]">
        <FolderGit2 :size="15" class="shrink-0" />
        <span class="truncate">{{ current ? (current === workspace.root ? repo.repository?.name : label(current)) : '选择仓库' }}</span>
        <ChevronDown :size="13" class="shrink-0" />
      </button>
    </PopoverTrigger>
    <PopoverPortal>
      <PopoverContent align="start" :side-offset="5" :collision-padding="6" aria-label="工作区仓库"
        class="picker z-[80] flex flex-col gap-2 rounded-xl border border-[var(--color-border-strong)] bg-[var(--color-elevated)] p-2 text-[13px] text-[var(--color-fg)] shadow-xl">
        <div class="flex items-center justify-between px-1">
          <strong>仓库 · {{ workspace.repositories.length }}</strong>
          <button class="focus-ring flex items-center gap-1 rounded px-1 py-0.5 text-xs text-[var(--color-fg-muted)] hover:bg-[var(--color-hover)]" :disabled="busy" @click="refresh">
            <RotateCw :size="13" :class="{ 'animate-spin': scanning }" />重新扫描
          </button>
        </div>
        <input v-model="query" class="focus-ring h-7 shrink-0 rounded-md border border-[var(--color-border)] bg-[var(--color-panel)] px-2" placeholder="搜索仓库路径" @keydown.enter="matches.length === 1 && choose(matches[0])" />
        <div class="min-h-0 overflow-y-auto">
          <button v-for="path in matches" :key="path" :title="path" :aria-pressed="current === path" :disabled="busy"
            class="focus-ring flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-[var(--color-hover)]" @click="choose(path)">
            <FolderGit2 :size="14" class="shrink-0" /><span class="break-all">{{ label(path) }}</span>
            <Check v-if="current === path" class="ml-auto shrink-0" :size="14" />
          </button>
          <p v-if="!matches.length" class="p-2 text-[var(--color-fg-muted)]">未找到匹配的仓库</p>
        </div>
        <p v-if="workspace.truncated" class="px-1 text-xs text-[var(--color-fg-muted)]">仅显示部分仓库，可直接打开更小的工作区。</p>
        <p v-if="error" role="alert" class="px-1 text-xs text-[var(--color-danger)]">{{ error }}</p>
      </PopoverContent>
    </PopoverPortal>
  </PopoverRoot>
</template>

<style scoped>
:global(.picker) { width: min(320px, 100vw - 12px); max-height: min(380px, var(--reka-popover-content-available-height)); }
button[aria-pressed=true] { color: var(--color-accent); background: var(--color-accent-soft); }
</style>
