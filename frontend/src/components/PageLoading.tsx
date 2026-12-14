interface PageLoadingProps {
  label: string
}

export function PageLoading({ label }: PageLoadingProps) {
  return (
    <div className="empty-state page-loading" role="status">
      <span className="loading-spinner" aria-hidden="true" />
      <p>{label}</p>
    </div>
  )
}
