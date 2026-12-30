<script setup lang="ts">
import { computed, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { CheckCheck, ChevronRight, Loader2, Trash2, X } from '@lucide/vue'
import IconButton from '@/components/ui/IconButton.vue'
import FileList from './FileList.vue'
import CommitDetailHeader from './CommitDetailHeader.vue'
import CompareDetailHeader from './CompareDetailHeader.vue'
import FileListViewToggle from './FileListViewToggle.vue'
import { useRepositoryStore } from '@/stores/repository'
import { useRepoDiffStore } from '@/stores/repoDiff'
import { useSelectionStore } from '@/stores/selection'
import { useUiStore } from '@/stores/ui'
import CommitBox from './CommitBox.vue'

defineProps<{ stacked: boolean; folded: boolean }>()
defineEmits<{ toggle: [] }>()

const repo = useRepositoryStore()
const diffStore = useRepoDiffStore()
const selection = useSelectionStore()
const ui = useUiStore()
const { selectedSha, selectedStash, compareRange, isCompareMode } = storeToRefs(selection)

const unstaged = computed(() => repo.unstagedFiles)
const staged = computed(() => repo.stagedFiles)
const conflicts = computed(() => repo.conflictedFiles)
const viewingCommit = computed(() => Boolean(selectedSha.value) && !isCompareMode.value)
const viewingCompare = computed(() => isCompareMode.value && compareRange.value != null)
const viewingStash = computed(
  () => selectedStash.value != null && !selectedSha.value && !isCompareMode.value,
)
const selectedCommit = computed(() =>
  selectedSha.value ? repo.commits.find((c) => c.sha === selectedSha.value) : undefined,
)
const selectedStashEntry = computed(() =>
  selectedStash.value != null
    ? repo.stashes.find((s) => s.id === selectedStash.value)
    : undefined,
)
const selectedStashLabel = computed(() =>
  selectedStashEntry.value?.branch
    ? `WIP on ${selectedStashEntry.value.branch}`
    : 'WIP',
)
const showWorkingTree = computed(
  () => !selectedSha.value && selectedStash.value == null && !isCompareMode.value,
)
const compareFiles = computed(() => diffStore.compareFiles)
const commitFiles = computed(() => diffStore.commitFiles)

function summarizeFiles(files: { additions: number; deletions: number }[]): {
  count: number
  additions: number
  deletions: number
} {
  let additions = 0
  let deletions = 0
  for (const f of files) {
    additions += f.additions
    deletions += f.deletions
  }
  return { count: files.length, additions, deletions }
}

const commitFileStats = computed(() => summarizeFiles(commitFiles.value))
const compareFileStats = computed(() => summarizeFiles(compareFiles.value))

const changedFileCount = computed(() => new Set(repo.workingTree.map((f) => f.path)).size)
const groups = computed(() => [
  { id: 'conflicts', label: '合并冲突', files: conflicts.value },
  { id: 'changes', label: '未暂存', files: unstaged.value },
  { id: 'staged', label: '已暂存', files: staged.value },
].filter(group => group.files.length))
const canDiscardAll = computed(() => conflicts.value.length === 0 && repo.workingTree.some(f => f.status !== 'untracked'))

const commitEmptyMessage = '本次提交未更改文件'

function discardAllChanges(): void {
  void repo.discardAllChanges()
}
const compareEmptyMessage = '两次提交之间没有文件差异'

function exitCompare(): void {
  selection.clearCompare()
}

function exitStash(): void {
  selection.selectStash(null)
}

watch(
  selectedSha,
  (sha) => {
    if (isCompareMode.value && compareRange.value) {
      void diffStore.loadCompareFiles(compareRange.value.fromSha, compareRange.value.toSha)
      return
    }
    if (sha) void diffStore.loadCommitFiles(sha)
    else if (selectedStash.value == null) diffStore.clearCommitFiles()
  },
  { immediate: true },
)

watch(selectedStash, (id) => {
  if (id) void diffStore.loadCommitFiles(id)
  else if (selectedSha.value == null) diffStore.clearCommitFiles()
})

watch(compareRange, (range) => {
  if (range) void diffStore.loadCompareFiles(range.fromSha, range.toSha)
})
</script>

<template>
  <aside class="flex h-full min-h-0 flex-col overflow-y-auto bg-[var(--color-app)]">
    <template v-if="viewingCompare && compareRange">
      <CompareDetailHeader
        :range="compareRange"
        :file-count="compareFiles.length"
        @close="exitCompare"
      />

      <div class="flex min-h-0 flex-1 flex-col">
        <header
          class="flex h-9 shrink-0 items-center gap-2 px-3 text-[11px] font-semibold tracking-wide text-[var(--color-fg-muted)] uppercase"
        >
          <span class="flex-1">更改的文件</span>
          <span
            v-if="compareFiles.length"
            class="shrink-0 font-mono text-[10px] font-medium normal-case tracking-normal"
          >
            <span class="text-[var(--color-fg-muted)]"
              >{{ compareFileStats.count }}
              个文件</span
            >
            <span class="text-[var(--color-fg-subtle)]"> · </span>
            <span class="text-[var(--color-success)]">+{{ compareFileStats.additions }}</span>
            <span class="ml-1 text-[var(--color-danger)]">−{{ compareFileStats.deletions }}</span>
          </span>
          <FileListViewToggle />
        </header>

        <div
          v-if="diffStore.compareFilesLoading"
          class="flex flex-1 items-center justify-center text-xs text-[var(--color-fg-subtle)]"
        >
          <Loader2 :size="16" class="mr-2 animate-spin" /> 正在加载文件…
        </div>
        <FileList
          v-else-if="compareFiles.length"
          :key="`${compareRange.fromSha}-${compareRange.toSha}`"
          :files="compareFiles"
          readonly
        />
        <div
          v-else
          class="flex flex-1 items-center justify-center px-4 text-center text-xs text-[var(--color-fg-subtle)]"
        >
          {{ compareEmptyMessage }}
        </div>
      </div>
    </template>

    <template v-else-if="viewingCommit">
      <CommitDetailHeader
        v-if="selectedCommit"
        :commit="selectedCommit"
        :file-count="commitFiles.length"
      />

      <div class="flex min-h-0 flex-1 flex-col">
        <header
          class="flex h-9 shrink-0 items-center gap-2 px-3 text-[11px] font-semibold tracking-wide text-[var(--color-fg-muted)] uppercase"
        >
          <span class="flex-1">更改的文件</span>
          <span
            v-if="commitFiles.length"
            class="shrink-0 font-mono text-[10px] font-medium normal-case tracking-normal"
          >
            <span class="text-[var(--color-fg-muted)]"
              >{{ commitFileStats.count }}
              个文件</span
            >
            <span class="text-[var(--color-fg-subtle)]"> · </span>
            <span class="text-[var(--color-success)]">+{{ commitFileStats.additions }}</span>
            <span class="ml-1 text-[var(--color-danger)]">−{{ commitFileStats.deletions }}</span>
          </span>
          <FileListViewToggle />
        </header>

        <div
          v-if="diffStore.commitFilesLoading"
          class="flex flex-1 items-center justify-center text-xs text-[var(--color-fg-subtle)]"
        >
          <Loader2 :size="16" class="mr-2 animate-spin" /> 正在加载文件…
        </div>
        <FileList
          v-else-if="commitFiles.length"
          :key="selectedSha ?? 'none'"
          :files="commitFiles"
          readonly
        />
        <div
          v-else
          class="flex flex-1 items-center justify-center px-4 text-center text-xs text-[var(--color-fg-subtle)]"
        >
          {{ commitEmptyMessage }}
        </div>
      </div>
    </template>

    <template v-else-if="viewingStash">
      <div class="flex shrink-0 items-center gap-2 border-b border-[var(--color-border)] px-3 py-2.5">
        <div class="min-w-0 flex-1">
          <p class="truncate text-[13px] font-medium text-[var(--color-fg)]">
            {{ selectedStashLabel }}
          </p>
          <p class="mt-0.5 truncate font-mono text-[11px] text-[var(--color-fg-subtle)]">
            {{ selectedStash }} · {{ commitFiles.length }}
            个文件
          </p>
        </div>
        <button
          class="focus-ring flex h-6 w-6 shrink-0 items-center justify-center rounded text-[var(--color-fg-subtle)] hover:bg-[var(--color-hover)] hover:text-[var(--color-fg)]"
          title="Close stash files"
          aria-label="Close stash files"
          @click="exitStash"
        >
          <X :size="14" />
        </button>
      </div>

      <div class="flex min-h-0 flex-1 flex-col">
        <header
          class="flex h-9 shrink-0 items-center gap-2 px-3 text-[11px] font-semibold tracking-wide text-[var(--color-fg-muted)] uppercase"
        >
          <span class="flex-1">Files</span>
          <span
            v-if="commitFiles.length"
            class="shrink-0 font-mono text-[10px] font-medium normal-case tracking-normal"
          >
            <span class="text-[var(--color-fg-muted)]"
              >{{ commitFileStats.count }}
              个文件</span
            >
            <span class="text-[var(--color-fg-subtle)]"> · </span>
            <span class="text-[var(--color-success)]">+{{ commitFileStats.additions }}</span>
            <span class="ml-1 text-[var(--color-danger)]">−{{ commitFileStats.deletions }}</span>
          </span>
          <FileListViewToggle />
        </header>

        <div
          v-if="diffStore.commitFilesLoading"
          class="flex flex-1 items-center justify-center text-xs text-[var(--color-fg-subtle)]"
        >
          <Loader2 :size="16" class="mr-2 animate-spin" /> 正在加载文件…
        </div>
        <FileList
          v-else-if="commitFiles.length"
          :key="selectedStash ?? 'none'"
          :files="commitFiles"
          readonly
        />
        <div
          v-else
          class="flex flex-1 items-center justify-center px-4 text-center text-xs text-[var(--color-fg-subtle)]"
        >
          {{ commitEmptyMessage }}
        </div>
      </div>
    </template>

    <template v-if="showWorkingTree">
      <header class="flex h-9 shrink-0 items-center gap-2 border-b border-[var(--color-border)] px-2">
        <button v-if="stacked" class="focus-ring rounded p-1 hover:bg-[var(--color-hover)]" :aria-expanded="!folded" :aria-label="folded ? '展开本地更改' : '收起本地更改'" @click="$emit('toggle')">
          <ChevronRight :size="15" :class="{ 'rotate-90': !folded }" />
        </button>
        <strong class="flex-1 truncate text-[12px] font-medium">本地更改 · {{ changedFileCount }}</strong>
        <IconButton
          v-if="canDiscardAll"
          :icon="Trash2"
          label="丢弃已跟踪文件的全部更改"
          danger
          tooltip-side="left"
          :busy="repo.busyAction === 'discard-all'"
          @click="discardAllChanges"
        />
        <FileListViewToggle />
      </header>
      <div v-show="!folded" class="flex min-h-14 flex-1 flex-col overflow-y-auto">
        <section
          v-for="group in groups"
          :key="group.id"
          class="flex flex-col"
          :style="ui.isSectionOpen(group.id) ? { minHeight: '56px', flexBasis: 28 * (1 + group.files.length) + 'px' } : undefined"
        >
          <header class="flex h-7 shrink-0 items-center gap-1 bg-[var(--color-hover)] px-2 text-[12px]">
            <button
              class="focus-ring flex h-full min-w-0 flex-1 items-center gap-1.5"
              :class="{ 'text-[var(--color-danger)]': group.id === 'conflicts' }"
              :aria-expanded="ui.isSectionOpen(group.id)"
              @click="ui.toggleSection(group.id)"
            >
              <ChevronRight :size="13" :class="{ 'rotate-90': ui.isSectionOpen(group.id) }" />
              {{ group.label }} <span class="text-[var(--color-fg-muted)]">{{ group.files.length }}</span>
            </button>
            <button v-if="group.id === 'changes'" class="bulk" :disabled="!!repo.busyAction || !!conflicts.length" @click="repo.stageAll()">
              <CheckCheck :size="13" />全部暂存
            </button>
            <button v-else-if="group.id === 'staged'" class="bulk" :disabled="!!repo.busyAction" @click="repo.unstageAll()">
              <X :size="13" />全部取消暂存
            </button>
          </header>
          <FileList v-if="ui.isSectionOpen(group.id)" :files="group.files" />
        </section>
        <div v-if="!groups.length" class="m-auto text-[12px] text-[var(--color-fg-muted)]">工作区没有更改</div>
      </div>
      <CommitBox v-show="!folded" />
    </template>
  </aside>
</template>

<style scoped>
.bulk {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 2px 4px;
  border-radius: 4px;
  color: var(--color-fg-muted);
  font-size: 11px;
}
.bulk:hover { color: var(--color-accent); }
.bulk:disabled { opacity: .5; }
</style>
