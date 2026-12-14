import type { Ref } from 'react'
import { Icon } from '../icons'
import './CompactBrowserList.css'

interface Props {
  label: string
  value: string
  onChange: (value: string) => void
  inputRef?: Ref<HTMLInputElement>
}

export function BrowserListSearch({ label, value, onChange, inputRef }: Props) {
  return <label className="desktop-search bcl-search">
    <Icon name="search" size={14} />
    <input ref={inputRef} type="search" aria-label={label} placeholder={label} value={value}
      onChange={event => onChange(event.target.value)} />
  </label>
}
