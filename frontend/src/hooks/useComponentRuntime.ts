import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { newRequestId, requestWithAck } from '../lib/requests'

export type ComponentRuntimePhase = 'checking' | 'missing' | 'update-available' | 'incompatible' | 'downloading' | 'verifying' | 'extracting' | 'testing' | 'installing' | 'ready' | 'failed' | 'cancelling' | 'cancelled'

export interface ComponentRuntimeState {
  phase: ComponentRuntimePhase
  version: string
  installedVersion?: string
  downloaded: number
  resumed?: boolean
  connections: number
  total: number
  error?: string
}

type Preparation = {
  promise: Promise<boolean>
  resolve: (ready: boolean) => void
}

type RuntimeKind = 'browser' | 'tor'

function updateKey(state: ComponentRuntimeState) {
  return state.phase === 'update-available' ? state.installedVersion + '/' + state.version : undefined
}

async function checkRuntime(kind: RuntimeKind) {
  const requestId = newRequestId()
  const result = await requestWithAck<{ runtime: ComponentRuntimeState }>({
    request: `${kind}:runtime-status-request`,
    payload: { requestId },
    successEvent: `${kind}:runtime-status`,
    errorEvent: `${kind}:runtime-status-error`,
    match: (data) => data?.requestId === requestId,
  })
  return result.runtime
}

export function useComponentRuntime(kind: RuntimeKind) {
  const [state, setState] = useState<ComponentRuntimeState>({ phase: 'checking', version: '', downloaded: 0, total: 0, connections: 1 })
  const [visible, setVisible] = useState(false)
  const pending = useRef<Preparation | null>(null)
  const startRequest = useRef<Promise<unknown>>(Promise.resolve())
  const revision = useRef(0)
  const postponed = useRef<string>()

  const finish = useCallback((ready: boolean) => {
    const task = pending.current
    pending.current = null
    setVisible(false)
    task?.resolve(ready)
  }, [])

  const prepare = useCallback(() => {
    setState((previous) => ({ ...previous, phase: 'checking', error: '' }))
    startRequest.current = Events.Emit(`${kind}:runtime-prepare`, {}).catch((error) => {
      setState((previous) => ({ ...previous, phase: 'failed', error: error instanceof Error ? error.message : '无法开始准备组件' }))
    })
  }, [kind])

  useEffect(() => {
    const offProgress = Events.On(`${kind}:runtime-progress`, (event: any) => {
      revision.current++
      const next = event.data as ComponentRuntimeState
      setState(next)
      if (next.phase === 'ready') finish(true)
      else if (next.phase === 'cancelled') finish(false)
      else if (pending.current) setVisible(true)
    })
    const offEnvironment = Events.On('app:env', () => {
      if (pending.current) return
      const current = ++revision.current
      void checkRuntime(kind).then(next => {
        if (current !== revision.current) return
        setState(next)
        if (kind === 'browser' && next.phase === 'update-available' && updateKey(next) !== postponed.current) setVisible(true)
      }).catch(() => {})
    })
    return () => {
      offProgress()
      offEnvironment()
      revision.current++
      pending.current?.resolve(false)
      pending.current = null
    }
  }, [finish, kind])

  const ensureReady = useCallback((showReady = false) => {
    if (pending.current) {
      if (showReady) setVisible(true)
      return pending.current.promise
    }
    let resolve!: (ready: boolean) => void
    const task = { promise: new Promise<boolean>((done) => { resolve = done }), resolve: (ready: boolean) => resolve(ready) }
    pending.current = task
    const current = ++revision.current
    void checkRuntime(kind).then((next) => {
      if (pending.current !== task || current !== revision.current) return
      setState(next)
      if (!showReady && (next.phase === 'ready' || (next.phase === 'update-available' && updateKey(next) === postponed.current))) {
        finish(true)
        return
      }
      setVisible(true)
    }).catch((error) => {
      if (pending.current !== task || current !== revision.current) return
      setVisible(true)
      setState((previous) => ({ ...previous, phase: 'failed', error: error instanceof Error ? error.message : '检测组件失败' }))
    })
    return task.promise
  }, [finish, kind])

  const cancel = useCallback(() => {
    if (state.phase === 'cancelling') return
    if (state.phase === 'ready' || state.phase === 'update-available') {
      if (state.phase === 'update-available') postponed.current = updateKey(state)
      finish(true)
      return
    }
    if (state.phase === 'failed' || state.phase === 'missing' || state.phase === 'incompatible' || state.phase === 'cancelled') {
      finish(false)
      return
    }
    const task = pending.current
    pending.current = null
    task?.resolve(false)
    setState((previous) => ({ ...previous, phase: 'cancelling' }))
    void startRequest.current.then(() => Events.Emit(`${kind}:runtime-cancel`, {})).catch(() => finish(false))
  }, [finish, kind, state])

  return { state, visible, ensureReady, download: prepare, cancel }
}
