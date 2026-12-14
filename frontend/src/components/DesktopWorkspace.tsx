import type { ReactNode } from 'react'
import { PageLoading } from './PageLoading'

interface DesktopWorkspaceProps {
  title: string
  description: string
  toolbar?: ReactNode
  children: ReactNode
  details?: ReactNode
  loading?: boolean
  loadingLabel?: string
  className?: string
}

export function DesktopWorkspace({
  title,
  description,
  toolbar,
  children,
  details,
  loading = false,
  loadingLabel,
  className = '',
}: DesktopWorkspaceProps) {
  return (
    <section className={`desktop-workspace${className ? ` ${className}` : ''}`} aria-label={title} aria-description={description}>
      <div className="desktop-toolbar" role="group" aria-label={`${title}操作`}>
        <h1 className="workspace-title">{title}</h1>
        {toolbar}
      </div>
      <div className={`desktop-workspace-body${details !== undefined ? ' has-details' : ' is-single scroll-area'}`}>
        <section className="desktop-list-pane scroll-area" aria-label={`${title}列表`}>
          {loading ? (
            <PageLoading label={loadingLabel ?? `正在加载${title}…`} />
          ) : (
            <div className="desktop-list-content">{children}</div>
          )}
        </section>
        {details !== undefined && (
          <aside className="desktop-detail-pane scroll-area" aria-label={`${title}详情`}>
            <div className="desktop-detail-content">{details}</div>
          </aside>
        )}
      </div>
    </section>
  )
}

interface DetailSectionProps {
  title: string
  children: ReactNode
}

export function DetailSection({ title, children }: DetailSectionProps) {
  return (
    <section className="desktop-detail-section">
      <h3>{title}</h3>
      {children}
    </section>
  )
}

interface DetailRowsProps {
  rows: Array<{ label: string; value: ReactNode; mono?: boolean }>
}

export function DetailRows({ rows }: DetailRowsProps) {
  return (
    <dl className="desktop-detail-rows">
      {rows.map((row) => (
        <div className="desktop-detail-row" key={row.label}>
          <dt>{row.label}</dt>
          <dd className={row.mono ? 'mono' : undefined}>{row.value}</dd>
        </div>
      ))}
    </dl>
  )
}
