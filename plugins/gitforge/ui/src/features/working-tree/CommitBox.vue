<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronDown, GitCommitHorizontal } from '@lucide/vue'
import { storeToRefs } from 'pinia'
import Button from '@/components/ui/Button.vue'
import DropdownMenu from '@/components/ui/DropdownMenu.vue'
import Checkbox from '@/components/ui/Checkbox.vue'
import type { MenuItem } from '@/components/ui/menu'
import { formatBindings } from '@/lib/keybindings'
import { useUiStore } from '@/stores/ui'
import { useRepositoryStore } from '@/stores/repository'

const repo = useRepositoryStore()
const ui = useUiStore()
const { commitMessage, commitDescription, amend } = storeToRefs(repo)

/** Keyboard hint for the commit button, e.g. "⌥↵" (mac) / "Alt+↵". */
const commitShortcut = computed(() => formatBindings(ui.keybindings.commitStaged))

const showDescription = ref(Boolean(commitDescription.value))
const commitBusy = computed(
  () =>
    repo.busyAction === 'commit' ||
    repo.busyAction === 'amend' ||
    repo.busyAction === 'commit-and-push' ||
    repo.busyAction === 'commit-and-force-push',
)

const stagedCount = computed(() => repo.stagedFiles.length)

const commitButtonLabel = computed(() => {
  return amend.value ? '修改上次提交' : stagedCount.value ? `提交 ${stagedCount.value} 个文件` : '提交'
})

const summaryPlaceholder = computed(() =>
  amend.value ? '提交摘要（留空沿用上次信息）' : '提交摘要',
)

/** Git convention: keep the subject at or under 72 characters. */
const SUMMARY_MAX_LENGTH = 72
const summaryRemaining = computed(() =>
  Math.max(0, SUMMARY_MAX_LENGTH - commitMessage.value.length),
)

const pushMenu = computed<MenuItem[]>(() => {
  const verb = amend.value ? '修改提交' : '提交'
  return [
    { label: `${verb}并推送`, onSelect: () => repo.commit({ thenPush: true }) },
    {
      label: `${verb}并强制推送（带租约）`,
      shortcut: '--force-with-lease',
      danger: true,
      onSelect: () => repo.commit({ thenPush: true, forcePush: true }),
    },
  ]
})
</script>

<template>
  <div class="commit-form shrink-0 border-t border-[var(--color-border)] bg-[var(--color-panel)] p-2">
    <div
      class="rounded-md border border-[var(--color-border-strong)] bg-[var(--color-app)] focus-within:border-[var(--color-accent-strong)]"
    >
      <div class="relative">
        <input
          v-model="commitMessage"
          type="text"
          :placeholder="summaryPlaceholder"
          :maxlength="SUMMARY_MAX_LENGTH"
          spellcheck="false"
          class="w-full bg-transparent py-2 pr-14 pl-2 text-[13px] font-medium text-[var(--color-fg)] placeholder:text-[var(--color-fg-subtle)] focus:outline-none"
        />
        <span
          class="pointer-events-none absolute top-2.5 right-8 text-[11px] tabular-nums text-[var(--color-fg-subtle)]"
          :title="`最多 ${SUMMARY_MAX_LENGTH} 个字符`"
        >
          {{ summaryRemaining }}
        </span>
        <button class="absolute top-2 right-2 rounded p-0.5 hover:bg-[var(--color-hover)]" title="详细说明" aria-label="详细说明" :aria-expanded="showDescription" @click="showDescription = !showDescription">
          <ChevronDown :size="14" :class="{ 'rotate-180': showDescription }" />
        </button>
      </div>
      <textarea
        v-if="showDescription"
        v-model="commitDescription"
        placeholder="详细说明"
        rows="2"
        spellcheck="false"
        class="w-full resize-none border-t border-[var(--color-border)] bg-transparent px-3 pt-1 pb-3 text-[13px] text-[var(--color-fg-muted)] placeholder:text-[var(--color-fg-subtle)] focus:outline-none"
      />
    </div>

    <label
      class="mt-2 flex items-center gap-2 text-[12px] text-[var(--color-fg-muted)]"
      :title="repo.canAmend ? undefined : '尚无提交记录'"
    >
      <Checkbox
        :model-value="amend"
        :disabled="!repo.canAmend && !amend"
        aria-label="修改上一次提交"
        @update:model-value="(value) => repo.setAmend(value)"
      />
      修改上一次提交
    </label>

    <div class="mt-2 flex gap-1.5">
      <Button
        variant="primary"
        block
        :icon="GitCommitHorizontal"
        :disabled="!repo.canCommit"
        :busy="commitBusy"
        :title="`提交已暂存的更改 (${commitShortcut})`"
        @click="repo.commit()"
      >
        {{ commitButtonLabel }}
      </Button>
      <DropdownMenu :items="pushMenu" align="end" side="top">
        <button
          class="focus-ring flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-[var(--color-accent-strong)] text-white transition-colors hover:bg-[var(--color-accent)] disabled:opacity-40"
          :disabled="!repo.canCommit"
          aria-label="提交和推送选项"
        >
          <ChevronDown :size="16" />
        </button>
      </DropdownMenu>
    </div>
  </div>
</template>

<style scoped>
@media (min-width: 380px) and (max-width: 559px) and (max-height: 480px) {
  .commit-form {
    display: grid;
    grid-template-columns: auto 1fr;
    column-gap: 12px;
    padding-block: 4px;
  }
  .commit-form > :first-child { grid-column: 1 / -1; }
  .commit-form > :not(:first-child) { margin-top: 4px; }
}
</style>
