import { ArrowDown, Check, GitBranch, GitCompare, Link, Pencil, Star, Trash2 } from '@lucide/vue'
import type { MenuItem } from '@/components/ui/menu'
import type { Branch } from '@/types/git'
import type { useRepositoryStore } from '@/stores/repository'

type RepositoryStore = ReturnType<typeof useRepositoryStore>

export function branchMenuItems(repo: RepositoryStore, branch: Branch): MenuItem[] {
  if (branch.kind === 'remote') {
    return [
      {
        label: '检出为本地分支',
        icon: Check,
        onSelect: () => repo.checkoutRemoteBranch(branch),
      },
      {
        label: '删除远程分支',
        icon: Trash2,
        danger: true,
        onSelect: () =>
          void repo.runAction({
            kind: 'delete-remote-branch',
            target: branch.name,
            meta: branch.remote ? { remote: branch.remote } : undefined,
          }),
      },
    ]
  }

  const items: MenuItem[] = [
    { label: '切换分支', icon: Check, onSelect: () => repo.checkoutBranch(branch.name) },
    {
      label: '从此处创建分支',
      icon: GitBranch,
      onSelect: () => repo.createBranch(branch.name),
    },
    { separator: true },
    { label: 'Rename', icon: Pencil, onSelect: () => repo.renameBranch(branch.name) },
    { label: 'Set Upstream', icon: Link, onSelect: () => repo.setUpstream(branch.name) },
  ]

  // GitKraken-style tracking pull: fast-forwards this branch from its
  // upstream without checking it out (the backend falls back to a regular
  // ff-only pull when the branch is HEAD).
  if (branch.upstream) {
    items.unshift({
      label: `Pull ${branch.upstream}`,
      icon: ArrowDown,
      onSelect: () =>
        void repo.runAction({
          kind: 'pull-branch',
          target: branch.name,
        }),
    })
  }

  items.push(
    {
      label: 'Compare with Current',
      icon: GitCompare,
      onSelect: () =>
        void repo.runAction({
          kind: 'compare-branches',
          target: branch.name,
          meta: { other: repo.currentBranch?.name },
        }),
    },
    {
      label: branch.isFavorite ? 'Unpin' : 'Pin to Favorites',
      icon: Star,
      onSelect: () => repo.toggleFavorite(branch.id),
    },
    { separator: true },
    {
      label: 'Delete',
      icon: Trash2,
      danger: true,
      onSelect: () => repo.deleteBranch(branch.name),
    },
  )

  return items
}
