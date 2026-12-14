import { Icon } from '../icons'
import { WalletMenu } from './WalletMenu'
import { WalletMark } from './WalletMark'
import { networkTitle, type Network } from './useWallet'

const group = (n: Network) => (n.ID.startsWith('evm-') ? '自定义网络' : n.Test ? '测试网' : '主网')
export function NetworkPicker({
  network,
  catalog,
  disabled,
  onChange,
  onAdd,
  onAPI,
  onRescan,
}: {
  network: Network
  catalog: Network[]
  disabled: boolean
  onChange: (id: string) => void
  onAdd: () => void
  onAPI?: () => void
  onRescan?: () => void
}) {
  const groups = ['主网', '测试网', '自定义网络'].map((label) => ({
    label,
    items: catalog
      .filter((n) => group(n) === label)
      .map((n) => ({ id: n.ID, label: networkTitle(n), detail: n.Native, mark: <WalletMark network={n} /> })),
  }))
  return (
    <WalletMenu
      label="钱包网络"
      caption={'网络 · ' + group(network)}
      value={networkTitle(network)}
      current={network.ID}
      disabled={disabled}
      mark={<WalletMark network={network} />}
      groups={groups}
      commands={[
        ...(onAPI ? [{ id: 'api', label: 'API 节点…', mark: <Icon name="settings" size={15} /> }] : []),
        ...(onRescan ? [{ id: 'rescan', label: '重新扫描历史记录', detail: '仅当前账户与网络', mark: <Icon name="refresh" size={15} /> }] : []),
        { id: 'add', label: '添加 EVM 网络…', mark: <Icon name="plus" size={15} /> },
      ]}
      onChoose={(id) => {
        if (id === 'rescan') onRescan?.()
        else if (id === 'api') onAPI?.()
        else if (id === 'add') onAdd()
        else onChange(id)
      }}
    />
  )
}
