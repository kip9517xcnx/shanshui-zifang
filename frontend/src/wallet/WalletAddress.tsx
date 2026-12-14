import { Clipboard } from '@wailsio/runtime'
import { useLayoutEffect, useRef, useState } from 'react'
import { useNotice } from '../components/Toast'
import { Icon } from '../icons'

export function AddressText({ value }: { value: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const [visible, setVisible] = useState(value.length)

  useLayoutEffect(() => {
    const el = ref.current!
    const measure = document.createElement('canvas').getContext('2d')!
    function fit() {
      measure.font = getComputedStyle(el).font
      const width = el.getBoundingClientRect().width
      if (measure.measureText(value).width <= width) {
        setVisible(value.length)
        return
      }
      let low = 0
      let high = value.length - 1
      while (low < high) {
        const count = Math.ceil((low + high) / 2)
        const prefix = value.slice(0, Math.ceil(count / 2))
        const suffix = value.slice(value.length - Math.floor(count / 2))
        if (measure.measureText(prefix + '…' + suffix).width <= width) low = count
        else high = count - 1
      }
      setVisible(low)
    }
    fit()
    const observer = new ResizeObserver(fit)
    observer.observe(el)
    return () => observer.disconnect()
  }, [value])

  const left = Math.ceil(visible / 2)
  const right = value.length - Math.floor(visible / 2)
  return (
    <span className="wallet-address-text selectable-text" ref={ref} title={value} dir="ltr">
      {visible >= value.length ? value : <>
        {value.slice(0, left)}
        <span className="wallet-address-gap"><span>{value.slice(left, right)}</span></span>
        {value.slice(right)}
      </>}
    </span>
  )
}

function CopyValue({ value, label, title = '复制' + label }: { value: string; label: string; title?: string }) {
  const notify = useNotice()
  async function copy() {
    try {
      await Clipboard.SetText(value)
      notify(label + '已复制', 'success')
    } catch {
      notify('复制失败，请选中' + label + '复制', 'error')
    }
  }
  return (
    <button type="button" className="icon-btn" aria-label={title} title={title} onClick={() => void copy()}>
      <Icon name="copy" size={14} />
    </button>
  )
}

export function walletIdentifier(label: string, value: string) {
  return {
    label,
    value: value ? (
      <span className="wallet-identifier">
        <AddressText value={value} />
        <CopyValue label={label} value={value} />
      </span>
    ) : '—',
  }
}

export function WalletAddress({ value, compact = false }: { value: string; compact?: boolean }) {
  return (
    <div className={compact ? 'wallet-address wallet-address-compact' : 'wallet-address'}>
      <code className="selectable-text">{compact ? <AddressText value={value} /> : value}</code>
      <CopyValue label="收款地址" title="复制地址" value={value} />
    </div>
  )
}
