import { Events } from '@wailsio/runtime'

export function newRequestId() {
  return `${Date.now()}-${Math.random().toString(36).slice(2)}`
}

interface AckOptions {
  request: string
  payload: unknown
  successEvent: string
  errorEvent: string
  match: (data: any) => boolean
  timeoutMs?: number
}

/**
 * Sends a Wails event and waits for a matching success/error acknowledgement.
 * The request and response names are passed in so feature modules do not need
 * to know about each other's event contracts.
 */
export function requestWithAck<T = any>(options: AckOptions): Promise<T> {
  const { request, payload, successEvent, errorEvent, match, timeoutMs = 20000 } = options
  return new Promise((resolve, reject) => {
    let done = false
    let timer = 0
    let offSuccess = () => {}
    let offError = () => {}

    const cleanup = () => {
      if (done) return
      done = true
      offSuccess()
      offError()
      window.clearTimeout(timer)
    }

    offSuccess = Events.On(successEvent, (event: any) => {
      const data = event?.data
      if (!match(data)) return
      cleanup()
      resolve(data as T)
    })
    offError = Events.On(errorEvent, (event: any) => {
      const data = event?.data
      if (!match(data)) return
      cleanup()
      reject(new Error(typeof data?.message === 'string' ? data.message : '操作失败'))
    })
    timer = window.setTimeout(() => {
      if (done) return
      cleanup()
      reject(new Error('请求超时'))
    }, timeoutMs)

    Events.Emit(request, payload).catch((error) => {
      if (done) return
      cleanup()
      reject(error instanceof Error ? error : new Error('请求发送失败'))
    })
  })
}
