<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { Splitpanes, Pane, type SplitpanesResizePayload, type SplitpanesResizedPayload } from 'splitpanes'
import { TooltipProvider } from 'reka-ui'
import { storeToRefs } from 'pinia'
import Toolbar from '@/features/toolbar/Toolbar.vue'
import BranchSidebar from '@/features/branch-sidebar/BranchSidebar.vue'
import CommitGraph from '@/features/commit-graph/CommitGraph.vue'
import WorkingTreePanel from '@/features/working-tree/WorkingTreePanel.vue'
import StatusBar from '@/features/status-bar/StatusBar.vue'
import SidebarRail from '@/features/layout/SidebarRail.vue'
import ToastViewport from '@/features/layout/ToastViewport.vue'
import RestoreSplash from '@/features/startup/RestoreSplash.vue'
import RepoLoadingSkeleton from '@/features/layout/RepoLoadingSkeleton.vue'
import OperationBanner from '@/features/layout/OperationBanner.vue'
import PromptHost from '@/features/layout/PromptHost.vue'
import CommandPalette from '@/features/palette/CommandPalette.vue'
import SearchOverlay from '@/features/search/SearchOverlay.vue'
import FileHistoryDialog from '@/features/working-tree/FileHistoryDialog.vue'
import GitOutputDrawer from '@/features/layout/GitOutputDrawer.vue'
import InteractiveRebaseDialog from '@/features/rebase/InteractiveRebaseDialog.vue'
import AppSettingsDialog from '@/features/settings/AppSettingsDialog.vue'
import BlameOverlay from '@/features/diff/BlameOverlay.vue'
import {
  LEFT_SIDEBAR_COLLAPSE_SIZE,
  LEFT_SIDEBAR_SIZE_MAX,
  RIGHT_SIDEBAR_COLLAPSE_SIZE,
  RIGHT_SIDEBAR_SIZE_MAX,
  shouldShowLeftSidebarCollapseHint,
  shouldShowRightSidebarCollapseHint,
} from '@/lib/preferences'
import { useUiStore } from '@/stores/ui'
import { useSelectionStore } from '@/stores/selection'
import { useRepositoryStore } from '@/stores/repository'
import { useRepoDiffStore } from '@/stores/repoDiff'
import { useRepoTabsStore } from '@/stores/repoTabs'
import { useKeyboardShortcuts, type ShortcutHandler } from '@/composables/useKeyboardShortcuts'
import { COMMAND_META, type CommandId } from '@/lib/keybindings'
import { sameRepoPath } from '@/lib/git/repoPath'
import { useDelayedFlag } from '@/composables/useDelayedFlag'
import { useCommitGraphZoom } from '@/features/commit-graph/composables/useCommitGraphZoom'

const ui = useUiStore()
const repo = useRepositoryStore()
const selection = useSelectionStore()
const diffStore = useRepoDiffStore()
const tabsStore = useRepoTabsStore()
const graphZoom = useCommitGraphZoom()
const { leftSize, rightSize, leftCollapsed, rightCollapsed, leftCollapseHint, rightCollapseHint, suppressPaneAnimation } =
  storeToRefs(ui)
const { screen, pendingRepoPath, pendingRepoHeavy } = storeToRefs(repo)

const branchSidebar = ref<InstanceType<typeof BranchSidebar>>()

const width = ref(window.innerWidth)
const height = ref(window.innerHeight)
function resizeWindow() {
  width.value = window.innerWidth
  height.value = window.innerHeight
}
window.addEventListener('resize', resizeWindow)
onBeforeUnmount(() => window.removeEventListener('resize', resizeWindow))

const stacked = computed(() => width.value < 560)
const detailsHeight = ref<number>()
const detailsSize = computed(() => {
  if (stacked.value) {
    const room = Math.max(1, height.value - 42) // outer padding, footer and card gap
    const preferred = detailsHeight.value ?? Math.max(50, 34000 / room)
    // The short toolbar occupies one row. Reserve space for it and the log header.
    const minLogHeight = height.value < 480 && width.value >= 440 ? 106 : 160
    return Math.min(preferred, 75, Math.max(40, 100 - minLogHeight * 100 / room))
  }
  return Math.max(rightSize.value, 24500 / width.value)
})
const branchSize = computed(() => Math.max(leftSize.value, Math.min(55, 21000 / (width.value * (stacked.value ? 1 : 0.68)))))

const showBlameOverlay = computed(
  () =>
    diffStore.panelMode === 'blame' &&
    Boolean(diffStore.selectedFilePath) &&
    !diffStore.selectedFileIsConflicted,
)

/**
 * A cold tab switch keeps the outgoing repository in the store until the new
 * snapshot lands, so cover the panes with a skeleton for that round-trip — but
 * only once it has been slow enough to notice, or fast switches would flash
 * (see `useDelayedFlag`).
 *
 * A *heavy* cached switch (`pendingRepoHeavy`: thousands of sidebar rows) is
 * different: the store raises the skeleton one frame before it paints, and the
 * paint itself is what blocks, so waiting out the delay would mean the skeleton
 * never reaches the screen.
 */
const showColdSkeleton = useDelayedFlag(
  computed(() => pendingRepoPath.value !== null && !pendingRepoHeavy.value),
)

const showRepoSwitchSkeleton = computed(
  () => pendingRepoHeavy.value || showColdSkeleton.value,
)

const switchingRepoName = computed(() => {
  const path = pendingRepoPath.value
  if (!path) return undefined
  return (
    tabsStore.tabs.find((tab) => sameRepoPath(tab.path, path))?.name ??
    path.split('/').filter(Boolean).pop() ??
    path
  )
})

const isFileDiffActive = computed(() => diffStore.selectedFilePath !== null)
const fullHistory = ref(false)
const hasRevision = computed(() => Boolean(selection.selectedSha || selection.selectedStash))
const manualFold = ref<boolean>()
const folded = computed(() => stacked.value && !hasRevision.value &&
  (manualFold.value ?? (isFileDiffActive.value || height.value < 480)))

function switchView(history: boolean) {
  diffStore.selectFile(null)
  selection.select(null)
  ui.rightCollapsed = false
  ui.leftCollapsed = true
  fullHistory.value = history
  manualFold.value = history
}

function toggleDetails() {
  manualFold.value = !folded.value
  fullHistory.value = false
}

watch(hasRevision, active => {
  if (!active) return
  fullHistory.value = false
  ui.rightCollapsed = false
  if (stacked.value) ui.leftCollapsed = true
})
watch(leftCollapsed, collapsed => {
  if (!collapsed) fullHistory.value = false
})
watch(() => diffStore.selectedFilePath, path => {
  if (path) fullHistory.value = false
  manualFold.value = undefined
})

let paneInstantTimer: ReturnType<typeof setTimeout> | undefined

watch(isFileDiffActive, (active, previous) => {
  if (active && !previous) ui.autoCollapseLeftForDiff()
  else if (!active && previous) ui.restoreLeftAfterDiff()
  else return
  // Keep the instant-snap class for one paint cycle past the 0.2s
  // splitpanes width transition so only the auto-toggle skips animation.
  clearTimeout(paneInstantTimer)
  paneInstantTimer = setTimeout(() => {
    ui.suppressPaneAnimation = false
  }, 250)
})

function onResize(payload: SplitpanesResizePayload): void {
  const size = payload.panes[1]?.size
  if (!stacked.value && size != null) ui.setRightCollapseHint(shouldShowRightSidebarCollapseHint(size, rightSize.value))
}

function onResized(payload: SplitpanesResizedPayload): void {
  ui.clearSidebarCollapseHints()
  const size = payload.panes[1]?.size
  if (size == null) return
  if (stacked.value) detailsHeight.value = size
  else ui.setRightSize(size)
}

function onBranchResize(payload: SplitpanesResizePayload): void {
  ui.setLeftCollapseHint(shouldShowLeftSidebarCollapseHint(payload.panes[0].size, leftSize.value))
}

function onBranchResized(payload: SplitpanesResizedPayload): void {
  ui.clearSidebarCollapseHints()
  if (!leftCollapsed.value) ui.setLeftSize(payload.panes[0].size)
}

const dynamicShortcuts = computed<ShortcutHandler[]>(() => {
  const keymap = ui.keybindings
  const out: ShortcutHandler[] = []
  const push = (id: CommandId, handler: (event: KeyboardEvent) => void): void => {
    const allowInInput = COMMAND_META[id].allowInInput
    for (const binding of keymap[id] ?? []) {
      out.push({
        key: binding.key,
        meta: binding.ctrlMeta,
        shift: binding.shift,
        alt: binding.alt,
        allowInInput,
        handler,
      })
    }
  }

  push('focusSidebarSearch', () => {
    ui.leftCollapsed = false
    void nextTick(() => branchSidebar.value?.focusSearch())
  })
  push('globalSearch', () => repo.openSearch())
  push('commandPalette', () => ui.toggleCommandPalette())
  push('refresh', () => void repo.runAction({ kind: 'refresh' }))
  push('pull', () => void repo.runAction({ kind: 'pull' }))
  push('push', () => void repo.runAction({ kind: 'push' }))
  push('commitStaged', () => {
    if (repo.canCommit && !repo.busyAction) void repo.commit()
  })
  push('graphNavDown', () => selection.moveBy(1))
  push('graphNavUp', () => selection.moveBy(-1))
  push('toggleLeftSidebar', () => ui.toggleLeft())
  push('graphZoomIn', () => graphZoom.zoomIn())
  push('graphZoomOut', () => graphZoom.zoomOut())
  push('graphZoomReset', () => graphZoom.resetZoom())
  return out
})

useKeyboardShortcuts(dynamicShortcuts)
import { startupError, workspace } from '@/lib/workspace'
import RepositoryPicker from '@/features/toolbar/RepositoryPicker.vue'
function retry() { window.location.reload() }
</script>

<template>
  <TooltipProvider :delay-duration="320" :skip-delay-duration="120">
    <main v-if="screen === 'startup'" class="flex h-screen flex-col items-center justify-center gap-4 bg-[var(--color-app)] p-8 text-center text-[var(--color-fg)]">
      <h1 class="text-lg font-semibold">GitForge</h1>
      <p role="alert" class="text-sm text-[var(--color-fg-muted)]">{{ startupError || '正在读取当前工作区…' }}</p>
      <RepositoryPicker v-if="workspace.repositories.length" />
      <button v-if="startupError" class="rounded-md border border-[var(--color-border)] px-4 py-1.5 hover:bg-[var(--color-hover)]" @click="retry">重新加载</button>
    </main>
    <RestoreSplash v-else-if="screen === 'restoring'" />

    <template v-else>
    <div class="flex h-screen w-screen flex-col overflow-hidden bg-[var(--color-app)]">
      <OperationBanner />

      <!--
        The skeleton is an overlay, not a replacement for the panes: tearing
        them down threw away mounted components (and made the first paint of a
        big repository slower), while as an overlay it also covers the *outgoing*
        repository for the whole (main-thread blocking) render.
      -->
      <div class="relative flex min-h-0 flex-1 flex-col">
        <div :inert="repo.loading" class="relative flex min-h-0 flex-1 bg-[var(--color-panel)] p-[6px]">
          <Splitpanes
            class="workspace min-w-0 flex-1"
            :horizontal="stacked"
            :class="{
              'splitpanes--collapse-hint-right': rightCollapseHint,
              'history-only': fullHistory && !stacked,
              folded,
            }"
            @resize="onResize"
            @resized="onResized"
          >
            <Pane class="log card" :size="rightCollapsed ? 100 : 100 - detailsSize" :min-size="stacked ? 25 : 40">
              <Toolbar :history="fullHistory || hasRevision" @changes="switchView(false)" @history="switchView(true)" />
              <Splitpanes
                class="min-h-0 flex-1"
                :class="{ 'splitpanes--collapse-hint-left': leftCollapseHint, 'splitpanes--instant': suppressPaneAnimation }"
                @resize="onBranchResize"
                @resized="onBranchResized"
              >
                <Pane v-if="!leftCollapsed" class="branches" :size="branchSize" :min-size="LEFT_SIDEBAR_COLLAPSE_SIZE" :max-size="width < 1000 ? 65 : LEFT_SIDEBAR_SIZE_MAX">
                  <BranchSidebar ref="branchSidebar" />
                </Pane>
                <Pane :size="leftCollapsed ? 100 : 100 - branchSize" :min-size="30">
                  <CommitGraph @changes="switchView(false)" />
                </Pane>
              </Splitpanes>
            </Pane>
            <Pane
              v-if="!rightCollapsed"
              class="files card"
              :size="detailsSize"
              :min-size="stacked ? 30 : RIGHT_SIDEBAR_COLLAPSE_SIZE"
              :max-size="stacked ? 75 : RIGHT_SIDEBAR_SIZE_MAX"
            >
              <WorkingTreePanel :stacked="stacked" :folded="folded" @toggle="toggleDetails" />
            </Pane>
          </Splitpanes>

          <SidebarRail v-if="rightCollapsed" side="right" @expand="ui.toggleRight()" />

          <BlameOverlay v-if="showBlameOverlay" />

          <RepoLoadingSkeleton
            v-if="showRepoSwitchSkeleton"
            class="absolute inset-0 z-30"
            :repo-name="switchingRepoName"
          />
        </div>
      </div>

      <GitOutputDrawer />
      <StatusBar />
    </div>
    <ToastViewport />
    <PromptHost />
    <CommandPalette />
    <SearchOverlay />
    <FileHistoryDialog />
    <InteractiveRebaseDialog />
    </template>

    <AppSettingsDialog />
  </TooltipProvider>
</template>

<style scoped>
.card {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  min-width: 0;
  min-height: 0;
  border: 1px solid var(--color-border);
  border-radius: 14px;
  background: var(--color-app);
}
.workspace > :deep(.splitpanes__splitter) { background: transparent; }
.workspace > :deep(.splitpanes__splitter:hover) { background: var(--color-accent-soft); }
.workspace.splitpanes--horizontal > :deep(.splitpanes__splitter) { height: 6px; }
.workspace.splitpanes--vertical > :deep(.splitpanes__splitter) { width: 6px; }
.history-only > .log { width: 100% !important; }
.history-only > .files,
.history-only > :deep(.splitpanes__splitter) { display: none; }
.folded > .log { flex: 1; }
.folded > .files { flex: 0 0 38px; }
.folded > :deep(.splitpanes__splitter) { pointer-events: none; }
</style>
