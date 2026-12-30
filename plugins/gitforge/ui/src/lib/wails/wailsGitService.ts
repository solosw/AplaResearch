import type {
  ActionEnvelope,
  BlameRequest,
  BlameResult,
  CommitPageInfo,
  CommitPageRequest,
  ConflictRequest,
  ConflictResult,
  DiffRequest,
  DiffResult,
  DiscoveredRepo,
  FileHistoryRequest,
  FileHistoryResult,
  ImagePreviewRequest,
  ImagePreviewResult,
  OperationProgress,
  RecentRepository,
  RepoChangeEvent,
  SearchQuery,
  SearchResults,
  SnapshotOptions,
  SnapshotScope,
  WireWorkingTreeFile,
} from '@shared/git/models'
import type { GitErrorCode, SerializedGitError } from '@shared/git/errors'
import type { RebaseCommitsRequest, RebaseCommitsResult } from '@shared/git/rebase'
import type { ActionResult, GitAction, RepositoryData } from '@/types/git'
import type { GitService, SnapshotRefreshOptions } from '../git/GitService'
import { wireSnapshotToRepositoryData, reviveCommits, reviveWorkingTreeFile } from '../git/wireAdapter'
import { invoke, cancelAction, wireFilter } from '../workspace'

export interface MenuActionEvent {
  action: string
  url?: string
  path?: string
}

function envelopeToResult(envelope: ActionEnvelope): ActionResult {
  if (envelope.error) {
    const err = envelope.error
    const detail = err.detail ? `: ${err.detail}` : ''
    return { ok: false, message: `${err.message}${detail}`, errorCode: err.code, commands: envelope.commands }
  }
  return { ok: envelope.ok, message: envelope.message, commands: envelope.commands }
}

function toSnapshotOptions(
  scopes?: SnapshotScope[],
  options?: SnapshotRefreshOptions,
): SnapshotOptions | undefined {
  if (!scopes && !options) return undefined
  return { scopes, ...options }
}

type OpenRepoResponse = {
  ok: boolean
  snapshot?: Parameters<typeof wireSnapshotToRepositoryData>[0]
  error?: SerializedGitError
}

// Keep GitForge's wire adapters. AplaResearch selects the single checkout.
export class WailsGitService implements GitService {
  private page: CommitPageInfo = { oldestSha: null, hasMore: false, total: null }
  private currentPath: string | null = null

  private invoker(command: string, body: object) {
    return invoke(command, { path: this.currentPath, ...body })
  }

  get commitPage(): CommitPageInfo {
    return this.page
  }

  async recentRepos(): Promise<RecentRepository[]> { return [] }
  async removeRecent(): Promise<RecentRepository[]> { return [] }

  async openRepository(
    path: string,
    options?: SnapshotRefreshOptions,
  ): Promise<{ ok: boolean; data?: RepositoryData; message: string; errorCode?: GitErrorCode }> {
    const result = (await this.invoker('git_open_repo', {
      path, options: { ...options, filter: path === this.currentPath ? wireFilter.value : undefined },
    })) as OpenRepoResponse
    return this.applyOpenedSnapshot(result)
  }

  private applyOpenedSnapshot(result: OpenRepoResponse): {
    ok: boolean
    data?: RepositoryData
    message: string
    errorCode?: GitErrorCode
  } {
    if (!result.ok || !result.snapshot) {
      return {
        ok: false,
        message: result.error?.message ?? 'Failed to open repository.',
        errorCode: result.error?.code,
      }
    }
    const data = wireSnapshotToRepositoryData(result.snapshot)
    // The snapshot carries the backend's canonical absolute path.
    this.currentPath = data.repository.path
    this.page = data.page
    return { ok: true, data, message: `Opened ${data.repository.name}` }
  }

  async pickAndOpenRepository() { return { ok: false, cancelled: true, message: '' } }
  async cloneRepository() { return { ok: false, message: '请在工作台打开已有的 Git 仓库' } }
  async initRepository() { return this.cloneRepository() }
  async discoverRepositories(): Promise<DiscoveredRepo[]> { return [] }
  async closeRepository() { this.currentPath = null }

  async refreshSnapshot(
    scopes?: SnapshotScope[],
    options?: SnapshotRefreshOptions,
  ): Promise<RepositoryData> {
    if (!this.currentPath) {
      // Matches the backend's own error for a repo-scoped call without a
      // current repository.
      throw new Error('No repository open')
    }
    const snapshot = (await this.invoker('git_snapshot', {
      path: this.currentPath,
      options: { ...toSnapshotOptions(scopes, options), filter: wireFilter.value },
    })) as Parameters<typeof wireSnapshotToRepositoryData>[0]
    const data = wireSnapshotToRepositoryData(snapshot)
    this.page = data.page
    return data
  }

  async loadMoreCommits(request: CommitPageRequest): Promise<{
    commits: RepositoryData['commits']
    page: CommitPageInfo
  }> {
    if (!this.currentPath) {
      // Nothing more to page for a repository that was never opened; an empty
      // page keeps the infinite-scroll path from looping.
      return { commits: [], page: { oldestSha: null, hasMore: false, total: null } }
    }
    const result = (await this.invoker('git_commit_page', {
      // The Go `CommitPageRequest` carries the repo path separately from the
      // Tauri variant, which relies on backend-side "current repo" state.
      request: { path: this.currentPath, ...request, filter: wireFilter.value },
    })) as {
      commits: Parameters<typeof reviveCommits>[0]
      page: CommitPageInfo
    }
    this.page = result.page
    return { commits: reviveCommits(result.commits), page: result.page }
  }

  /** @deprecated Use openRepository / refreshSnapshot instead. */
  async load(): Promise<RepositoryData> {
    return this.refreshSnapshot()
  }

  async execute(action: GitAction): Promise<ActionResult> {
    const envelope = (await this.invoker('git_execute_action', {
      path: this.currentPath,
      action,
    })) as ActionEnvelope
    return envelopeToResult(envelope)
  }

  async getDiff(request: DiffRequest): Promise<DiffResult> {
    // `request.path` is a path INSIDE the repository; the repo itself travels
    // in the top-level body `path` field.
    return (await this.invoker('git_get_diff', {
      path: this.currentPath,
      request,
    })) as DiffResult
  }

  async getImagePreview(request: ImagePreviewRequest): Promise<ImagePreviewResult> {
    return (await this.invoker('git_get_image_preview', {
      path: this.currentPath,
      request,
    })) as ImagePreviewResult
  }

  async getBlame(request: BlameRequest): Promise<BlameResult> {
    return (await this.invoker('git_get_blame', {
      path: this.currentPath,
      request,
    })) as BlameResult
  }

  async getFileHistory(request: FileHistoryRequest): Promise<FileHistoryResult> {
    return (await this.invoker('git_get_file_history', {
      path: this.currentPath,
      request,
    })) as FileHistoryResult
  }

  async getConflict(request: ConflictRequest): Promise<ConflictResult> {
    return (await this.invoker('git_get_conflict', { path: this.currentPath, request })) as ConflictResult
  }

  async getCommitFiles(sha: string): Promise<RepositoryData['workingTree']> {
    const wire = (await this.invoker('git_get_commit_files', {
      path: this.currentPath,
      request: { sha },
    })) as WireWorkingTreeFile[]
    return wire.map(reviveWorkingTreeFile)
  }

  async getCompareFiles(fromSha: string, toSha: string): Promise<RepositoryData['workingTree']> {
    const wire = (await this.invoker('git_get_compare_files', {
      path: this.currentPath,
      request: { fromSha, toSha },
    })) as WireWorkingTreeFile[]
    return wire.map(reviveWorkingTreeFile)
  }

  async search(query: SearchQuery): Promise<SearchResults> {
    return (await this.invoker('git_search', { path: this.currentPath, request: query })) as SearchResults
  }

  async getRebaseCommits(request: RebaseCommitsRequest): Promise<RebaseCommitsResult> {
    return (await this.invoker('git_get_rebase_commits', {
      path: this.currentPath,
      request,
    })) as RebaseCommitsResult
  }

  async openTerminal() { return false }
  async revealPath() {}
  async cancelActiveOperation() { await cancelAction() }
  onWindowFocused(cb: () => void) {
    window.addEventListener('focus', cb)
    return () => window.removeEventListener('focus', cb)
  }
  onRepositoryChanged(_cb: (event: RepoChangeEvent) => void) { return () => {} }
  onProgress(_cb: (progress: OperationProgress) => void) { return () => {} }
}
