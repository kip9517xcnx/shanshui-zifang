import { useNotice } from '../components/Toast'
import { useRef, useState } from 'react'
import { WalletMenu } from './WalletMenu'
import { WalletMark } from './WalletMark'
import { Icon } from '../icons'
import { Modal } from '../components/Modal'
import { DetailRows } from '../components/DesktopWorkspace'
import {
  assetKey,
  networkTitle,
  errorText,
  type Asset,
  type Network,
  type Request,
  type WalletView,
} from './useWallet'

export function ImportTokenDialog({
  network,
  suggestions,
  connected,
  request,
  onClose,
  onAdded,
}: {
  network: Network
  suggestions: Asset[]
  connected: boolean
  request: Request
  onClose: () => void
  onAdded: (v: WalletView, key: string) => void
}) {
  const contractInput = useRef<HTMLInputElement>(null)
  const [contract, setContract] = useState(''),
    [token, setToken] = useState<Asset | null>(null)
  const [busy, setBusy] = useState(false)
  const notify = useNotice()
  const setAddress = (value: string) => {
    setContract(value)
    setToken(null)
  }
  const candidate = suggestions.find((a) =>
    network.Tron ? a.Contract === contract.trim() : a.Contract.toLowerCase() === contract.trim().toLowerCase(),
  )
  return (
    <Modal
      title={'导入代币 · ' + networkTitle(network)}
      width={470}
      dismissible={!busy}
      onClose={() => {
        if (!busy) onClose()
      }}
      footer={
        <>
          <button className="btn btn-secondary" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button
            className="btn btn-primary"
            form="wallet-token"
            type="submit"
            disabled={busy || !contract.trim() || (!candidate && !connected)}
          >
            {busy ? '处理中…' : token ? '添加代币' : '核对合约'}
          </button>
        </>
      }
    >
      <form
        id="wallet-token"
        className="wallet-form"
        onSubmit={async (e) => {
          e.preventDefault()
          if (busy) return
          setBusy(true)

          try {
            if (token) {
              const view = await request<WalletView>('add-token', {
                Network: network.ID,
                Contract: token.Contract,
              })
              onAdded(view, assetKey(token))
            } else {
              const a = await request<Asset>('inspect-token', { Network: network.ID, Contract: contract.trim() })
              setToken(a)
            }
          } catch (err) {
            notify(errorText(err), 'error')
          } finally {
            setBusy(false)
          }
        }}
      >
        {suggestions.length > 0 && (
          <div className="wallet-field">
            <span>已收录代币</span>
            <WalletMenu
              label="已收录代币"
              current={candidate?.Contract ?? ''}
              disabled={busy}
              value={candidate ? candidate.Symbol + ' · ' + candidate.Source : '选择代币，或填写合约'}
              onChoose={(address) => {
                setAddress(address)
                if (!address) contractInput.current?.focus()
              }}
              mark={<WalletMark asset={candidate} icon="coin" />}
              groups={[{
                items: suggestions.map((a) => ({
                  id: a.Contract, label: a.Symbol, detail: a.Source, mark: <WalletMark asset={a} />,
                })),
              }]}
              commands={candidate ? [{ id: '', label: '填写其他合约', mark: <Icon name="edit" size={15} /> }] : []}
            />
          </div>
        )}
        <label>
          代币合约地址
          <input
            ref={contractInput}
            autoFocus={!suggestions.length}
            required
            spellCheck={false}
            autoComplete="off"
            disabled={busy}
            value={contract}
            onChange={(e) => setAddress(e.target.value)}
          />
        </label>
        {token && (
          <DetailRows
            rows={[
              { label: '名称', value: token.Name },
              { label: '简称', value: token.Symbol },
              { label: '精度', value: String(token.Decimals) },
              { label: '来源', value: token.Source || '用户导入（名称由合约提供）' },
              { label: '合约', value: token.Contract },
            ]}
          />
        )}
        {!candidate && !connected && <p className="desktop-muted">绑定链路后可读取自定义合约。</p>}
      </form>
    </Modal>
  )
}

export function AddNetworkDialog({
  active,
  connected,
  request,
  onClose,
  onAdded,
}: {
  active: string
  connected: boolean
  request: Request
  onClose: () => void
  onAdded: (v: WalletView) => void
}) {
  const [busy, setBusy] = useState(false)
  const notify = useNotice()
  return (
    <Modal
      title="添加 EVM 网络"
      width={440}
      dismissible={!busy}
      onClose={() => {
        if (!busy) onClose()
      }}
      footer={
        <>
          <button className="btn btn-secondary" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button type="submit" form="wallet-network" className="btn btn-primary" disabled={busy || !connected}>
            {busy ? '正在验证…' : '验证并添加'}
          </button>
        </>
      }
    >
      <form
        id="wallet-network"
        className="wallet-form"
        onSubmit={async (e) => {
          e.preventDefault()
          if (busy) return
          const data = new FormData(e.currentTarget)
          setBusy(true)

          try {
            onAdded(
              await request<WalletView>('add-network', {
                Network: active,
                Name: String(data.get('name')),
                Chain: String(data.get('chain')),
                Native: String(data.get('native')),
                RPC: String(data.get('rpc')),
              }),
            )
          } catch (err) {
            notify(errorText(err), 'error')
          } finally {
            setBusy(false)
          }
        }}
      >
        <label>
          网络名称
          <input name="name" required autoFocus maxLength={60} />
        </label>
        <label>
          Chain ID
          <input name="chain" required pattern="[0-9]+" inputMode="numeric" />
        </label>
        <label>
          手续费币种
          <input name="native" required maxLength={16} />
        </label>
        <label>
          HTTPS RPC 地址
          <input name="rpc" type="url" required spellCheck={false} />
        </label>
        <p className="desktop-muted">
          适用于原生币 18 位精度、使用标准 EVM 执行费的网络。可同步已添加代币的转账、授权和本机发送记录。
        </p>
        {!connected && <p className="desktop-muted">请先绑定链路，再验证节点。</p>}
      </form>
    </Modal>
  )
}
