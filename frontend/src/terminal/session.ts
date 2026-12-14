import { Stream } from '@wailsio/runtime'
import type { Terminal } from '@xterm/xterm'

// Frame numbers are shared with internal/desktop/terminal_window.go.
const enum Frame { Input, Resize, Output, Status, Ready, Identity, Ended, Failure }
export type TerminalPhase = 'connecting' | 'ready' | 'offline' | 'ended'
export interface SessionStatus { phase: TerminalPhase; text: string }
export interface Identity { name: string; address: string }

export function terminalSession(term: Terminal, status: (s: SessionStatus) => void, identify: (server: Identity) => void) {
  const encoder = new TextEncoder(), decoder = new TextDecoder()
  let socket: ReturnType<typeof Stream> | null = null
  let phase: TerminalPhase = 'offline', previouslyReady = false
  let dimensions: { cols: number; rows: number } | null = null
  function change(next: TerminalPhase, text: string) {
    phase = next
    term.options.disableStdin = next !== 'ready'
    status({ phase: next, text })
  }
  function close() {
    if (socket) {
      socket.onmessage = socket.onopen = socket.onclose = socket.onerror = null
      socket.close()
      socket = null
    }
  }
  function sendSize() {
    if (!dimensions || !socket || socket.readyState !== socket.OPEN) return
    const frame = new DataView(new ArrayBuffer(5))
    frame.setUint8(0, Frame.Resize)
    frame.setUint16(1, dimensions.cols)
    frame.setUint16(3, dimensions.rows)
    socket.send(frame.buffer)
  }
  function resize(cols: number, rows: number) {
    if (dimensions?.cols === cols && dimensions.rows === rows) return
    dimensions = { cols, rows }
    sendSize()
  }
  function connect() {
    if (phase === 'ready' || phase === 'connecting') return
    close()
    change('connecting', '正在连接 SSH…')
    const s = Stream('ssh-terminal')
    socket = s
    s.binaryType = 'arraybuffer'
    s.onopen = sendSize
    s.onmessage = ({ data }) => {
      if (socket !== s) return
      const frame = new Uint8Array(data as ArrayBuffer), body = frame.subarray(1)
      switch (frame[0]) {
        case Frame.Identity: identify(JSON.parse(decoder.decode(body))); break
        case Frame.Output: term.write(body); break
        case Frame.Status: change('connecting', decoder.decode(body)); break
        case Frame.Ready:
          if (previouslyReady) {
            // End any interrupted escape sequence, return to the normal buffer,
            // and reset input/display modes without erasing the scrollback.
            term.write('\x18\x1b[?47l\x1b[?1000l\x1b[?1006l\x1b[?2026l\x1b[!p\r\n\x1b[90m── 新 SSH 会话 ──\x1b[0m\r\n')
          }
          previouslyReady = true
          change('ready', '已连接')
          if (document.hasFocus()) term.focus()
          break
        case Frame.Ended: change('ended', decoder.decode(body)); break
        case Frame.Failure: change('offline', decoder.decode(body)); break
      }
    }
    s.onerror = () => { if (phase === 'connecting' || phase === 'ready') change('offline', '终端连接失败') }
    s.onclose = () => { if (phase === 'connecting' || phase === 'ready') change('offline', 'SSH 会话已断开') }
  }
  function input(data: Uint8Array) {
    if (phase !== 'ready' || !socket || socket.readyState !== socket.OPEN) return
    const frame = new Uint8Array(data.length + 1)
    frame[0] = Frame.Input
    frame.set(data, 1)
    socket.send(frame)
  }
  term.onData(text => input(encoder.encode(text)))
  term.onBinary(text => input(Uint8Array.from(text, b => b.charCodeAt(0))))
  return { connect, close, resize, active: () => phase === 'ready' ? socket : null }
}
