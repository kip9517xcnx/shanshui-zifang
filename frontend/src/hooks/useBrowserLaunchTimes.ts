import { useLayoutEffect, useMemo, useRef } from 'react'
import type { BrowserWindowState } from './useBrowserWindows'

// Track only active launches. The desktop shell stays mounted between pages,
// while standalone browser lists can also track their own windows.
export function useBrowserLaunchTimes(windows: Record<string, BrowserWindowState>, pending: ReadonlySet<string>, inherited?: ReadonlyMap<string, number>) {
  const previous = useRef<ReadonlyMap<string, number>>(new Map())
  const times = useMemo(() => {
    if (inherited) return inherited
    const now = performance.now()
    const next = new Map<string, number>()
    for (const id of pending) next.set(id, previous.current.get(id) ?? now)
    for (const [id, state] of Object.entries(windows)) {
      if (state === 'starting') next.set(id, previous.current.get(id) ?? now)
    }
    return next
  }, [windows, pending, inherited])
  useLayoutEffect(() => { previous.current = times }, [times])
  return times
}
