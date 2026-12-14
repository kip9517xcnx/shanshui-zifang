import { useRef } from 'react'

export function useFormDirty(value: unknown) {
  const initial = useRef(JSON.stringify(value))
  return JSON.stringify(value) !== initial.current
}
