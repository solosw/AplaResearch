import { computed, ref } from 'vue'

declare global {
  interface Window {
    apla: {
      call<T>(method: string, params?: unknown): Promise<T>
      theme(): { kind: string }
    }
  }
}

export const startupError = ref('')

type RepositoryList = { root: string; repositories: string[]; truncated: boolean }
export const workspace = ref<RepositoryList>({ root: '', repositories: [], truncated: false })

export async function scanRepositories() {
  workspace.value = await window.apla.call<RepositoryList>('gitforge.repositories', {})
  return workspace.value.repositories
}

export const emptyFilter = { author: '', message: '', branch: '', since: '', until: '' }
export type HistoryFields = typeof emptyFilter
export const historyFilter = ref<HistoryFields>({ ...emptyFilter })

function midnight(day: string, next = false) {
  if (!day) return undefined
  const date = new Date(day + 'T00:00:00')
  if (next) date.setDate(date.getDate() + 1)
  return date.getTime() / 1000
}

export const wireFilter = computed(() => {
  const fields = historyFilter.value
  if (!Object.values(fields).some(Boolean)) return undefined
  return { ...fields, since: midnight(fields.since), until: midnight(fields.until, true) }
})

type Reply = { id: string; offset: number; done?: boolean; part?: string }
let pending: Promise<void> = Promise.resolve()
let actionId: string | undefined

// One command at a time per workspace, including the continuation calls for
// long operations and large diffs. Never repeat an action on transport errors.
export function invoke(command: string, body: object): Promise<unknown> {
  const job = pending.then(async () => {
    const decoder = new TextDecoder()
    let json = ''
    let result = await window.apla.call<Reply>('gitforge.call', { command, ...body })
    if (command === 'git_execute_action') actionId = result.id
    try {
      for (;;) {
        if (result.part) {
          const bytes = Uint8Array.from(atob(result.part), c => c.charCodeAt(0))
          json += decoder.decode(bytes, { stream: !result.done })
        }
        if (result.done) return JSON.parse(json)
        result = await window.apla.call<Reply>('gitforge.result', { id: result.id, offset: result.offset })
      }
    } finally {
      actionId = undefined
    }
  })
  pending = job.then(() => {}, () => {})
  return job
}

export async function cancelAction(): Promise<void> {
  if (actionId) await window.apla.call('gitforge.cancel', { id: actionId })
}
