import { useEffect, useRef, useState } from 'react'
import { JSONStream, Window } from '@wailsio/runtime'
import type { ServerView } from '../types'

interface Target { id: string; connectedAt: number }
export interface Reading extends Target {
  cpu?: number
  memory?: { used: number; total: number }
  disk?: { name: string; busy: number; read: number; write: number }
  rootFree?: number
}

export function useServerResources(servers: ServerView[]) {
  const [visible, setVisible] = useState(!document.hidden)
  const [readings, setReadings] = useState<Record<string, Reading>>({})
  const [attempt, setAttempt] = useState(0)
  const socket = useRef<ReturnType<typeof JSONStream> | null>(null)
  const wanted = useRef<Target[]>([])
  const eligible = servers.filter(s => s.status === 'connected' && s.connectedAt)
  const visibleIDs = new Set(eligible.map(s => s.id))
  const signature = JSON.stringify(eligible.map(s => ({ id: s.id, connectedAt: s.connectedAt })))
  const enabled = visible && signature !== '[]'

  useEffect(() => {
    let version = 0
    const refresh = () => {
      const current = ++version
      if (document.hidden) { setVisible(false); return }
      void Window.IsMinimised().then(minimised => {
        if (current === version) setVisible(!minimised && !document.hidden)
      }).catch(() => { if (version === current) setVisible(!document.hidden) })
    }

    refresh()
    document.addEventListener('visibilitychange', refresh)
    window.addEventListener('resize', refresh)
    window.addEventListener('focus', refresh)
    return () => {
      version++
      window.removeEventListener('resize', refresh)
      document.removeEventListener('visibilitychange', refresh)
      window.removeEventListener('focus', refresh)
    }
  }, [])

  useEffect(() => {
    const targets: Target[] = JSON.parse(signature)
    const generations = new Map(targets.map(t => [t.id, t.connectedAt]))
    setReadings(previous => Object.fromEntries(Object.entries(previous).filter(([id, reading]) =>
      generations.get(id) === reading.connectedAt)))
    wanted.current = targets
    const s = socket.current
    if (document.hidden) {
      setVisible(false)
      return
    }
    if (s && s.readyState === s.OPEN) s.send(wanted.current)
  }, [signature])

  useEffect(() => {
    setReadings({})
    if (!enabled) return
    const s = JSONStream('server-resources')
    socket.current = s
    let timer: number | undefined
    s.onopen = () => {
      if (document.hidden) setVisible(false)
      else s.send(wanted.current)
    }
    s.onmessage = ({ data }: MessageEvent<Reading>) => {
      if (wanted.current.some(t => t.id === data.id && t.connectedAt === data.connectedAt)) {
        setReadings(old => ({ ...old, [data.id]: data }))
      }
    }
    s.onclose = () => {
      setReadings({})
      timer = window.setTimeout(() => setAttempt(n => n + 1), 5000)
    }
    return () => {
      window.clearTimeout(timer)
      s.onopen = s.onmessage = s.onclose = null
      socket.current = null
      s.close()
    }
  }, [enabled, attempt])

  return (s: ServerView) => {
    const r = readings[s.id]
    return enabled && visibleIDs.has(s.id) && r?.connectedAt === s.connectedAt ? r : undefined
  }
}
