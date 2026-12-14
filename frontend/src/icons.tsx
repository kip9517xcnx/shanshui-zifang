import type { CSSProperties, SVGProps } from 'react'

export type IconName =
  | 'tunnel'
  | 'server'
  | 'terminal'
  | 'chain'
  | 'site'
  | 'lock'
  | 'key'
  | 'logs'
  | 'settings'
  | 'search'
  | 'plus'
  | 'refresh'
  | 'back'
  | 'forward'
  | 'more'
  | 'edit'
  | 'trash'
  | 'chevronRight'
  | 'chevronDown'
  | 'chevronUp'
  | 'check'
  | 'warning'
  | 'stop'
  | 'play'
  | 'close'
  | 'globe'
  | 'home'
  | 'external'
  | 'wallet'
  | 'accounts'
  | 'coin'
  | 'copy'
  | 'eye'
  | 'eyeOff'
  | 'receive'
  | 'send'
  | 'import'
  | 'shield'

const paths: Record<IconName, JSX.Element> = {
  key: <><circle cx="8" cy="9" r="4.5"/><path d="m11.5 12.5 7.5 7.5 2-2-2-2 1.5-1.5-2-2-1.5 1.5-3.5-3.5"/></>,
  tunnel: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18" />
    </>
  ),
  server: (
    <>
      <rect x="4" y="4" width="16" height="6" rx="2" />
      <rect x="4" y="14" width="16" height="6" rx="2" />
      <path d="M8 7h.01M8 17h.01" />
    </>
  ),
  terminal: (
    <>
      <rect x="3" y="5" width="18" height="14" rx="2" />
      <path d="m7 9 3 3-3 3m6 0h4" />
    </>
  ),
  chain: (
    <>
      <path d="M10 13a5 5 0 0 0 7.07 0l2.12-2.12a5 5 0 0 0-7.07-7.07L11 4.93" />
      <path d="M14 11a5 5 0 0 0-7.07 0L4.81 13.12a5 5 0 0 0 7.07 7.07L13 19.07" />
    </>
  ),
  site: (
    <>
      <path d="M6 3h9l4 4v14H6z" />
      <path d="M15 3v4h4M9 12h6M9 16h6" />
    </>
  ),
  lock: (
    <>
      <rect x="5" y="10" width="14" height="11" rx="2" />
      <path d="M8 10V7a4 4 0 0 1 8 0v3M12 14v3" />
    </>
  ),
  logs: (
    <>
      <path d="M5 5h14M5 12h14M5 19h9" />
    </>
  ),
  settings: (
    <>
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.7 1.7 0 0 0 .34 1.88l.06.06-1.42 1.42-.06-.06A1.7 1.7 0 0 0 16.44 18a1.7 1.7 0 0 0-1 .08 1.7 1.7 0 0 0-1 1.56V19.7h-2v-.06a1.7 1.7 0 0 0-1-1.56 1.7 1.7 0 0 0-1.88.34l-.06.06L8.08 17.06l.06-.06A1.7 1.7 0 0 0 8.48 15a1.7 1.7 0 0 0-1.56-1H6.86v-2h.06a1.7 1.7 0 0 0 1.56-1 1.7 1.7 0 0 0-.34-1.88l-.06-.06L9.5 7.64l.06.06A1.7 1.7 0 0 0 11.44 8a1.7 1.7 0 0 0 1-1.56V6.4h2v.04a1.7 1.7 0 0 0 1 1.56 1.7 1.7 0 0 0 1.88-.34l.06-.06 1.42 1.42-.06.06A1.7 1.7 0 0 0 18.4 11a1.7 1.7 0 0 0 1.56 1h.04v2h-.06a1.7 1.7 0 0 0-1.54 1Z" />
    </>
  ),
  search: (
    <>
      <circle cx="11" cy="11" r="6.5" />
      <path d="m16 16 4 4" />
    </>
  ),
  plus: <path d="M12 5v14M5 12h14" />,
  refresh: (
    <>
      <path d="M20 12a8 8 0 1 1-2.34-5.66" />
      <path d="M20 4v5h-5" />
    </>
  ),
  back: <path d="M15 5l-7 7 7 7" />,
  forward: <path d="M9 5l7 7-7 7" />,
  more: (
    <>
      <circle cx="5" cy="12" r="1.6" fill="currentColor" stroke="none" />
      <circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none" />
      <circle cx="19" cy="12" r="1.6" fill="currentColor" stroke="none" />
    </>
  ),
  edit: (
    <>
      <path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3Z" />
      <path d="m14.5 6.5 3 3" />
    </>
  ),
  trash: (
    <>
      <path d="M4 7h16M9 7V5h6v2M6 7l1 13h10l1-13" />
      <path d="M10 11v5M14 11v5" />
    </>
  ),
  chevronRight: <path d="m9 6 6 6-6 6" />,
  chevronDown: <path d="m6 9 6 6 6-6" />,
  chevronUp: <path d="m6 15 6-6 6 6" />,
  check: <path d="m5 13 4 4 10-10" />,
  warning: (
    <>
      <path d="M12 3 2.5 20h19L12 3Z" />
      <path d="M12 9v5M12 17.5v.5" />
    </>
  ),
  stop: <rect x="6" y="6" width="12" height="12" rx="2" />,
  play: <path d="m8 5 11 7-11 7V5Z" />,
  close: <path d="m6 6 12 12M18 6 6 18" />,
  globe: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18" />
    </>
  ),
  home: (
    <>
      <path d="m4 11 8-7 8 7v9H4z" />
      <path d="M9 20v-6h6v6" />
    </>
  ),
  external: (
    <>
      <path d="M14 4h6v6M20 4l-9 9" />
      <path d="M19 14v6H4V5h6" />
    </>
  ),
  accounts: <><rect x="3" y="5" width="18" height="14" rx="3"/><circle cx="9" cy="11" r="2"/><path d="M5.8 16a3.5 3.5 0 0 1 6.4 0M15 10h3m-3 4h3"/></>,
  coin: <><circle cx="12" cy="12" r="8.3"/><path d="M16 8.5a5.4 5.4 0 0 0-8.5 6"/></>,
  copy: <><rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15.5 5.2V4.7A1.7 1.7 0 0 0 13.8 3H5a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h.5"/></>,
  eye: <><path d="M2 12s3.6-6 10-6 10 6 10 6-3.6 6-10 6S2 12 2 12Z"/><circle cx="12" cy="12" r="2.5"/></>,
  eyeOff: <><path d="m3 3 18 18M10.6 10.6a2 2 0 0 0 2.8 2.8"/><path d="M9.9 5.2A10.9 10.9 0 0 1 12 5c6.4 0 10 7 10 7a17 17 0 0 1-3 3.7M6.2 6.2C3.6 8 2 12 2 12s3.6 7 10 7a10 10 0 0 0 4-.8"/></>,
  receive: <path d="m17 5-11 11m0-7v7h7M18 15v4H5"/>,
  send: <path d="M6 17 17 6m-7 0h7v7M5 8v11h11"/>,
  import: <path d="M12 3v11m-4-4 4 4 4-4M4 15v4a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-4"/>,
  wallet: (<><rect x="3" y="6" width="18" height="14" rx="2" /><path d="M4 6l12-3v3M16 11h5v4h-5z" /></>),
  shield: (
    <>
      <path d="M12 3 5 6v5c0 4.5 3 8.5 7 10 4-1.5 7-5.5 7-10V6l-7-3Z" />
      <path d="m9 12 2 2 4-4" />
    </>
  ),
}

interface IconProps extends SVGProps<SVGSVGElement> {
  name: IconName
  size?: number
}

export function Icon({ name, size = 16, ...rest }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.8}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...rest}
    >
      {paths[name]}
    </svg>
  )
}

export function BrandMark({ size = 28, style }: { size?: number; style?: CSSProperties }) {
  return (
    <svg width={size} height={size} viewBox="0 0 48 48" style={style} aria-hidden="true">
      <rect width="48" height="48" rx="10" fill="var(--accent)" />
      <path
        d="M9 32 18 17l7 9 6-12 9 18"
        fill="none"
        stroke="var(--accent-on)"
        strokeWidth="2.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path
        d="M10 37.5c2.5-2 4.5-2 7 0s4.5 2 7 0 4.5-2 7 0 4.5 2 7 0"
        fill="none"
        stroke="var(--accent-on)"
        strokeWidth="2.2"
        strokeLinecap="round"
      />
    </svg>
  )
}
