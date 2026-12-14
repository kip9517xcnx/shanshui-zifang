import { JSONStream } from '@wailsio/runtime'
import { useEffect, useRef, useState } from 'react'
import { useNotice } from '../components/Toast'

export interface LocalKey {
  path: string
  file: string
  name: string
  algorithm?: string
  publicKey?: string
  fingerprint?: string
  hasPrivate: boolean
  unavailable?: boolean
  servers?: string[]
}
export type KeyCommand = { action: 'list' | 'directory' | 'add' } |
  { action: 'rename'; path: string; name: string } |
  { action: 'generate'; directory: string; filename: string; name: string; passphrase: string }
interface KeyReply { home?: string; directory?: string; entry?: LocalKey; error?: string; warning?: string; done?: boolean }

export const keyID = (path: string) => path.replace(/\//g, '\\').toLowerCase()

export function keyRequest(command: KeyCommand, signal: AbortSignal, onPart?: (part: KeyReply) => void): Promise<KeyReply> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) { reject(new DOMException('已取消', 'AbortError')); return }
    const conn = JSONStream('ssh-keys')
    const cleanup = () => {
      conn.onmessage = conn.onopen = conn.onerror = conn.onclose = null
      signal.removeEventListener('abort', abort)
      conn.close()
    }
    const fail = (error: Error) => { cleanup(); reject(error) }
    const abort = () => fail(new DOMException('已取消', 'AbortError'))
    signal.addEventListener('abort', abort, { once: true })
    conn.onopen = () => conn.send(command)
    conn.onclose = conn.onerror = () => fail(new Error('密钥管理连接已关闭，请重试'))
    conn.onmessage = ({ data }: MessageEvent<KeyReply>) => {
      if (data.error) { fail(new Error(data.error)); return }
      if (data.done) { cleanup(); resolve(data); return }
      onPart?.(data)
    }
  })
}

export function useKeyCatalog() {
  const [entries, setEntries] = useState<Record<string, LocalKey>>({})
  const [home, setHome] = useState('')
  const [scanning, setScanning] = useState(true)
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)
  const changed = useRef(new Set<string>())
  useEffect(() => {
    const ctrl = new AbortController()
    const found = new Set<string>()
    changed.current.clear()
    setScanning(true)
    setError('')
    void keyRequest({ action: 'list' }, ctrl.signal, part => {
      if (part.home) setHome(part.home)
      if (part.entry) {
        const entry = part.entry, id = keyID(entry.path)
        found.add(id)
        if (!changed.current.has(id)) setEntries(prev => ({ ...prev, [id]: entry }))
      }
    }).then(() => {
      if (!ctrl.signal.aborted) setEntries(prev => Object.fromEntries(
        Object.entries(prev).filter(([id]) => found.has(id) || changed.current.has(id)),
      ))
    }).catch(err => { if (!ctrl.signal.aborted) setError(err.message) })
      .finally(() => { if (!ctrl.signal.aborted) setScanning(false) })
    return () => ctrl.abort()
  }, [revision])
  const update = (entry: LocalKey) => {
    const id = keyID(entry.path)
    changed.current.add(id); setEntries(prev => ({ ...prev, [id]: entry }))
  }
  return { entries, home, scanning, error, refresh: () => setRevision(n => n + 1), update }
}

// File pickers and key generation use separate short-lived requests from discovery.
export function useKeyAction() {
  const notice = useNotice()
  const [busy, setBusy] = useState('')
  const operation = useRef<AbortController | null>(null)
  useEffect(() => () => operation.current?.abort(), [])
  const run = async (command: KeyCommand) => {
    if (operation.current) return
    const ctrl = new AbortController()
    operation.current = ctrl
    setBusy(command.action)
    try {
      const reply = await keyRequest(command, ctrl.signal)
      if (reply.warning) notice(reply.warning, 'error', { dismiss: 'click' })
      return reply
    } catch (err) {
      if (!ctrl.signal.aborted) notice(err instanceof Error ? err.message : '密钥操作失败', 'error')
    } finally {
      operation.current = null
      if (!ctrl.signal.aborted) setBusy('')
    }
  }
  return { busy, run }
}
