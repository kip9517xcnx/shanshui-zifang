import { useEffect, useState } from 'react'

export function useStatusClock() {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [])
  return now
}

export function retrySeconds(retryAt: number | undefined, now: number) {
  return retryAt ? Math.max(0, Math.ceil((retryAt - now) / 1000)) : 0
}

export function elapsedLabel(connectedAt: number, now: number) {
  const seconds = Math.max(0, Math.floor((now - connectedAt) / 1000))
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map((value) => String(value).padStart(2, '0'))
    .join(':')
}
