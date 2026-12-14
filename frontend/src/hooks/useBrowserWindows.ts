import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { useBrowserLaunchTimes } from './useBrowserLaunchTimes'

export type BrowserWindowState = 'starting' | 'open'
interface WindowSnapshot {
  revision: number
  windows: Record<string, BrowserWindowState>
}

// Keep launch state in the desktop shell even when the user leaves the page.
// The backend emits complete snapshots for tray opens, crashes and stop-all.
export function useBrowserWindows() {
  const [snapshot, setSnapshot] = useState<WindowSnapshot>({ revision: 0, windows: {} })
  const [pending, setPending] = useState<ReadonlySet<string>>(new Set())
  const jobs = useRef(new Map<string, Map<string, Promise<void>>>())
  useEffect(() => {
    const offWindows = Events.On('browser:windows', ({ data }: { data: unknown }) => {
      const update = data as WindowSnapshot
      if (update?.windows && Number.isSafeInteger(update.revision)) {
        setSnapshot(current => current.revision < update.revision ? update : current)
      }
    })
    const offStopped = Events.On('ui:stop-all', () => {
      jobs.current.clear()
      setPending(new Set())
    })
    return () => { offWindows(); offStopped(); jobs.current.clear() }
  }, [])

  const launch = useCallback((id: string, target: string, open: (active: () => boolean) => Promise<void>) => {
    const tasks = jobs.current.get(id) ?? new Map<string, Promise<void>>()
    const existing = tasks.get(target)
    if (existing) return existing
    jobs.current.set(id, tasks)
    setPending(new Set(jobs.current.keys()))
    const active = () => jobs.current.get(id) === tasks
    const operation = open(active).finally(() => {
      if (!active()) return
      tasks.delete(target)
      if (tasks.size === 0) {
        jobs.current.delete(id)
        setPending(new Set(jobs.current.keys()))
      }
    })
    tasks.set(target, operation)
    return operation
  }, [])
  const launchTimes = useBrowserLaunchTimes(snapshot.windows, pending)
  return { windows: snapshot.windows, pending, launchTimes, launch }
}
