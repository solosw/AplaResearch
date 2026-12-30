import type { GitService } from './GitService'
import { WailsGitService } from '@/lib/wails/wailsGitService'

export const gitService: GitService = new WailsGitService()
