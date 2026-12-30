<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { format, subDays } from 'date-fns'
import { ChevronDown, Funnel, X } from '@lucide/vue'
import { PopoverClose, PopoverContent, PopoverPortal, PopoverRoot, PopoverTrigger } from 'reka-ui'
import Button from '@/components/ui/Button.vue'
import { emptyFilter, historyFilter, invoke, type HistoryFields } from '@/lib/workspace'
import { useRepositoryStore } from '@/stores/repository'
import { useUiStore } from '@/stores/ui'

type Authors = { authors: { name: string; email: string }[]; truncated: boolean }
const emit = defineEmits<{ applied: [] }>()
const authorId = useId()
const repo = useRepositoryStore()
const ui = useUiStore()
const path = computed(() => repo.repository?.path)
const open = ref(false)
const draft = ref<HistoryFields>({ ...historyFilter.value })
const authors = ref<Authors>()
const showAuthors = ref(false)
const loading = ref(false)
const authorError = ref(false)
const applying = ref(false)
const error = ref('')
let generation = 0

const conditions = computed(() => {
  const { author, message, branch, since, until } = historyFilter.value
  return [
    author && '作者 ' + author,
    (since || until) && (since || '不限') + ' 至 ' + (until || '不限'),
    branch && '分支 ' + branch,
    message && '提交信息 ' + message,
  ].filter(Boolean)
})
const matches = computed(() => {
  const query = draft.value.author.trim().toLowerCase()
  return authors.value?.authors.filter(a => a.name.toLowerCase().includes(query) || a.email.toLowerCase().includes(query)) ?? []
})
const reversed = computed(() => draft.value.since && draft.value.until && draft.value.since > draft.value.until)

watch(() => repo.repository, () => {
  authors.value = undefined
})

watch(path, () => {
  generation++
  open.value = loading.value = applying.value = false
  authorError.value = false
})

watch(open, (visible) => {
  if (!visible) return
  draft.value = { ...historyFilter.value }
  error.value = ''
  showAuthors.value = false
})

watch(showAuthors, async (visible) => {
  if (!visible || !path.value || authors.value || loading.value) return
  const current = generation
  loading.value = true
  authorError.value = false
  try {
    const result = await invoke('git_authors', { path: path.value }) as Authors
    if (current === generation) authors.value = result
  } catch {
    if (current === generation) authorError.value = true
  } finally {
    if (current === generation) loading.value = false
  }
})

function preset(days: number) {
  const today = new Date()
  draft.value.since = format(subDays(today, days - 1), 'yyyy-MM-dd')
  draft.value.until = format(today, 'yyyy-MM-dd')
  showAuthors.value = false
}

async function apply(clear = false) {
  if (applying.value || !path.value || repo.loading || repo.busyAction || (!clear && reversed.value)) return
  const current = generation
  const fields = draft.value
  applying.value = true
  error.value = ''
  const previous = historyFilter.value
  historyFilter.value = clear ? { ...emptyFilter }
    : { ...fields, author: fields.author.trim(), message: fields.message.trim() }
  try {
    const ok = await repo.openRepository(path.value, { silent: true })
    if (current !== generation) return
    if (!ok) throw new Error('无法读取提交历史，请检查筛选条件或刷新仓库。')
    open.value = false
    emit('applied')
  } catch (err) {
    if (current === generation) {
      historyFilter.value = previous
      error.value = err instanceof Error ? err.message : String(err)
    }
  } finally {
    if (current === generation) applying.value = false
  }
}
</script>

<template>
  <PopoverRoot v-model:open="open">
    <PopoverTrigger as-child>
      <button
        type="button" aria-label="筛选提交" class="filter-trigger app-no-drag focus-ring"
        :class="{ active: conditions.length || open }" :disabled="!path || repo.loading || !!repo.busyAction || applying"
        :title="['筛选提交', ...conditions].join('\n')"
      >
        <Funnel :size="16" />
        <span v-if="conditions.length">{{ conditions.length }}</span>
      </button>
    </PopoverTrigger>
    <PopoverPortal>
      <PopoverContent align="end" :side-offset="5" :collision-padding="6" aria-label="筛选提交"
        class="history-filter z-[80] rounded-xl border border-[var(--color-border-strong)] bg-[var(--color-elevated)] shadow-xl">
        <div class="fields" @input="error = ''">
          <div class="flex items-center justify-between">
            <strong class="text-[13px]">筛选提交</strong>
            <PopoverClose class="quiet focus-ring" aria-label="关闭筛选"><X :size="14" /></PopoverClose>
          </div>
          <fieldset :disabled="applying" class="grid min-w-0 grid-cols-1 gap-2.5">
            <div>
              <label :for="authorId" class="mb-1">作者</label>
              <div class="relative">
                <input :id="authorId" v-model="draft.author" name="author" @keydown.enter.prevent="!$event.isComposing && apply()" placeholder="姓名或邮箱" autocomplete="off"
                  @click="showAuthors = true" @input="showAuthors = true" @keydown.down.prevent="showAuthors = true" />
                <button type="button" class="quiet focus-ring absolute right-1 top-1" aria-label="选择作者"
                  :aria-expanded="showAuthors" @click="showAuthors = !showAuthors"><ChevronDown :size="14" /></button>
              </div>
              <p v-if="authorError" role="status">作者列表加载失败，仍可手动输入姓名或邮箱。</p>
              <div v-else-if="showAuthors" class="authors" role="group" aria-label="作者列表">
                <p v-if="loading">正在读取作者…</p>
                <p v-else-if="!matches.length">没有匹配的作者，可直接使用输入的内容。</p>
                <button v-for="a in matches" :key="JSON.stringify([a.name, a.email])" type="button"
                  class="focus-ring flex w-full items-center gap-2 rounded px-2 py-1 text-left hover:bg-[var(--color-hover)]"
                  :title="a.name + ' <' + a.email + '>'" @click="draft.author = a.email || a.name; showAuthors = false">
                  <span class="truncate">{{ a.name }}</span><span class="ml-auto truncate text-[var(--color-fg-muted)]">{{ a.email }}</span>
                </button>
                <p v-if="authors?.truncated">仅列出 500 位作者，手动输入可筛选全部作者。</p>
              </div>
            </div>
            <div>
              <div class="mb-1 flex items-center gap-1">
                <span class="mr-auto">提交日期</span>
                <button v-for="n in [1, 7, 30]" :key="n" type="button" class="quiet focus-ring" @click="preset(n)">
                  {{ n === 1 ? '今天' : '近' + n + '天' }}
                </button>
              </div>
              <div class="dates">
                <input v-model="draft.since" name="since" type="date" aria-label="开始日期" max="9999-12-31" @focus="showAuthors = false" />
                <span>至</span>
                <input v-model="draft.until" name="until" type="date" aria-label="结束日期" max="9999-12-31" @focus="showAuthors = false" />
              </div>
            </div>
            <label>本地分支
              <select v-model="draft.branch" name="branch" @focus="showAuthors = false">
                <option value="">{{ ui.graphScope === 'all' ? '全部分支' : '当前分支' }}</option>
                <option v-for="b in repo.localBranches" :key="b.name" :value="b.name">{{ b.name }}</option>
              </select>
            </label>
            <label>提交信息
              <input v-model="draft.message" name="message" @keydown.enter.prevent="!$event.isComposing && apply()" placeholder="标题或正文关键词" @focus="showAuthors = false" />
            </label>
          </fieldset>
          <p v-if="reversed || error" role="alert">{{ reversed ? '结束日期不能早于开始日期' : error }}</p>
          <div class="flex justify-end gap-2 border-t pt-2">
            <Button size="sm" variant="ghost" :disabled="applying" @click="apply(true)">清空</Button>
            <Button size="sm" variant="primary" @click="apply()" :disabled="!!reversed || applying" :busy="applying">应用</Button>
          </div>
        </div>
      </PopoverContent>
    </PopoverPortal>
  </PopoverRoot>
</template>

<style scoped>
.filter-trigger { position: relative; display: grid; place-items: center; flex: none; width: 30px; height: 30px; border-radius: 6px; color: var(--color-fg-muted); }
.filter-trigger:hover, .quiet:hover { color: var(--color-fg); background: var(--color-hover); }
.filter-trigger.active { color: var(--color-accent); background: var(--color-accent-soft); }
.filter-trigger span { position: absolute; top: -2px; right: -2px; min-width: 14px; border-radius: 8px; font-size: 10px; line-height: 14px; color: white; background: var(--color-accent-strong); }
:global(.history-filter) {
  width: min(340px, 100vw - 12px);
  max-height: min(100vh - 12px, var(--reka-popover-content-available-height));
  overflow: auto;
  overscroll-behavior: contain;
  color: var(--color-fg);
  color-scheme: dark;
  font-size: 12px;
}
:global([data-theme='light'] .history-filter) { color-scheme: light; }
.fields { display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; padding: 12px; }
label { display: grid; min-width: 0; grid-template-columns: minmax(0, 1fr); gap: 4px; }
input, select { width: 100%; min-width: 0; height: 30px; padding-inline: 7px; color: var(--color-fg); background: var(--color-panel); border: 1px solid var(--color-border-strong); border-radius: 6px; }
input[name=author] { padding-right: 30px; }
input:focus, select:focus { outline: none; border-color: var(--color-accent); }
.quiet { display: inline-flex; align-items: center; height: 22px; padding-inline: 5px; border-radius: 5px; color: var(--color-fg-muted); }
.authors { max-height: 106px; overflow: auto; margin-top: 4px; background: var(--color-panel); border-radius: 6px; }
.dates { display: grid; grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr); align-items: center; gap: 6px; }
input[type=date] { padding-inline: 3px; }
p { padding: 4px; color: var(--color-fg-muted); overflow-wrap: anywhere; }
p[role=alert] { color: var(--color-danger); }
@media (max-width: 330px) {
  .dates { grid-template-columns: minmax(0, 1fr); gap: 3px; }
  .dates span { justify-self: center; color: var(--color-fg-muted); }
}
</style>
