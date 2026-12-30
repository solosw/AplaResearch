import type { GitAction } from '@/types/git'

export { scopesForAction } from '@shared/git/snapshotScopes'

export function describeAction(action: GitAction): string {
  const target = action.target ? ` "${action.target}"` : ''
  switch (action.kind) {
    case 'force-push':
    case 'commit-and-force-push':
      return '确认使用 --force-with-lease 强制推送？远程分支历史可能被改写。'
    case 'discard-file':
      return `确认丢弃 ${target} 的全部更改？暂存内容也会丢失，未跟踪文件会被删除。`
    case 'discard-all':
      return '确认丢弃所有已跟踪文件的更改？包括暂存的内容和新增文件。未跟踪的文件会保留。'
    case 'discard-patch':
      return `确认永久丢弃${target} 中所选的更改？`
    case 'delete-remote-branch':
      return `确认从远程仓库 ${action.meta?.remote ?? ''} 删除分支${target}？`
    case 'reset-hard':
      return `确认硬重置到${target}？暂存区和工作区的更改将永久丢失。`
    case 'amend':
      return '确认修改上一次提交？这会改写提交历史。'
    default:
      return `确认执行 ${action.kind}${target}？此操作无法撤销。`
  }
}

export function isBranchSwitchAction(kind: GitAction['kind']): boolean {
  return (
    kind === 'checkout' ||
    kind === 'checkout-commit' ||
    kind === 'checkout-tag' ||
    kind === 'create-branch'
  )
}

export function labelForOperation(action: GitAction): string | null {
  switch (action.kind) {
    case 'fetch':
    case 'fetch-all':
      return 'Fetching...'
    case 'pull':
      return 'Pulling...'
    case 'pull-branch':
      return `Pulling into ${action.target ?? 'branch'}...`
    case 'push':
      return 'Pushing...'
    case 'push-upstream':
      return 'Creating remote branch and pushing...'
    case 'force-push':
      return 'Force-pushing (with lease)...'
    case 'sync':
      return 'Syncing...'
    case 'commit-and-push':
      return 'Committing and pushing...'
    case 'commit-and-force-push':
      return 'Committing and force-pushing (with lease)...'
    case 'rebase':
    case 'interactive-rebase':
    case 'rebase-from-here':
      return 'Rebasing...'
    case 'merge':
      return 'Merging...'
    case 'lfs-track':
    case 'lfs-untrack':
    case 'lfs-prune':
      return 'Updating Git LFS...'
    case 'bisect-start':
    case 'bisect-good':
    case 'bisect-bad':
    case 'bisect-skip':
    case 'bisect-reset':
      return 'Bisecting...'
    case 'checkout':
      return `Switching to ${action.target ?? 'branch'}...`
    case 'checkout-commit':
      return 'Checking out commit...'
    case 'checkout-tag':
      return `Checking out ${action.target ?? 'tag'}...`
    case 'create-branch':
      return `Switching to ${String(action.meta?.name ?? 'branch')}...`
    default:
      return null
  }
}
