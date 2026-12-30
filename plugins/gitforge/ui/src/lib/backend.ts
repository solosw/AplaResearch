export type NativeBackend = 'wails' | 'web'

declare global {
  interface Window {
    /** Set by the Go asset server when serving index.html (Wails mode). */
    __GITFORGE_BACKEND__?: 'wails'
  }
}

export function currentBackend(): NativeBackend {
  if (typeof window !== 'undefined' && window.__GITFORGE_BACKEND__ === 'wails') return 'wails'
  return 'web'
}

export async function detectWailsBackend() { return false }
export function relayLog(_source: string, _message: string) {}
