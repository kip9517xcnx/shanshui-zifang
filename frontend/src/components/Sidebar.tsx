import { Icon, type IconName } from '../icons'
import type { PageKey } from '../types'

const groups: { label: string; items: { key: PageKey; label: string; icon: IconName }[] }[] = [
  {
    label: '网络资源',
    items: [
      { key: 'servers', label: '服务器', icon: 'server' },
      { key: 'proxies', label: '代理', icon: 'globe' },
      { key: 'tor', label: 'Tor 网络', icon: 'shield' },
      { key: 'routes', label: '链路', icon: 'chain' },
      { key: 'forwards', label: '转发', icon: 'forward' },
    ],
  },
  { label: '工作区', items: [{ key: 'browsers', label: '浏览器', icon: 'site' }, { key: 'wallet', label: '钱包', icon: 'wallet' }] },
  {
    label: '应用',
    items: [
      { key: 'logs', label: '日志', icon: 'logs' },
      { key: 'settings', label: '设置', icon: 'settings' },
    ],
  },
]

interface SidebarProps {
  page: PageKey
  onNavigate: (page: PageKey) => void
}

export function Sidebar({ page, onNavigate }: SidebarProps) {
  return (
    <aside className="sidebar">
      <nav className="nav" aria-label="主导航">
        {groups.map((group) => (
          <div className="nav-group" role="group" aria-label={group.label} key={group.label}>
            <div className="nav-group-label" aria-hidden="true">{group.label}</div>
            {group.items.map((item) => (
              <button
                key={item.key}
                className={`nav-item${page === item.key ? ' active' : ''}`}
                aria-current={page === item.key ? 'page' : undefined}
                onClick={() => onNavigate(item.key)}
              >
                <Icon name={item.icon} size={15} className="nav-icon" />
                <span className="nav-label">{item.label}</span>
              </button>
            ))}
          </div>
        ))}
      </nav>
    </aside>
  )
}
