import { useNotice } from '../components/Toast'
import { useState, type FormEvent } from 'react'
import { makeChallenge, MnemonicBackup, WordPicker } from './MnemonicBackup'
import { Modal } from '../components/Modal'
import { WalletRepairError, errorText, type Account, type Request, type WalletView } from './useWallet'

export function AccessDialog({
  mode,
  account,
  request,
  onOpen,
  onClose,
}: {
  mode: 'create' | 'import' | 'repair' | 'unlock' | 'backup'
  account?: Account
  request: Request
  onOpen: (v: WalletView) => void
  onClose: () => void
}) {
  const [repairID, setRepairID] = useState('')
  const repair = mode === 'repair' || !!repairID
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [words, setWords] = useState('')
  const [count, setCount] = useState(1)
  const [extension, setExtension] = useState('')
  const [challenge, setChallenge] = useState<ReturnType<typeof makeChallenge> | null>(null)
  const [picks, setPicks] = useState<number[]>([])
  const [step, setStep] = useState<'form' | 'words' | 'verify'>('form')
  const [busy, setBusy] = useState(false)
  const notify = useNotice()
  const [hasExtension, setHasExtension] = useState(false)
  const importing = mode === 'import' || mode === 'repair'
  const setup = mode === 'create' || importing
  const title = {
    create: '创建钱包',
    import: '导入或恢复钱包',
    repair: '从助记词恢复损坏的钱包',
    unlock: `解锁 · ${account?.Name ?? ''}`,
    backup: '备份助记词',
  }[mode]
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy) return

    setBusy(true)
    try {
      if (mode === 'backup') {
        if (step === 'words') {
          onClose()
          return
        }
        const data = await request<{ Words: string; HasExtension: boolean }>('backup', { Password: password })
        setWords(data.Words)
        setHasExtension(data.HasExtension)
        setPassword('')
        setStep('words')
        return
      }
      if (setup && (password !== repeat || [...password].length < 10))
        throw new Error('请两次输入相同的钱包密码，至少 10 个字符')
      if (mode === 'create' && step === 'form') {
        setWords(await request<string>('generate'))
        setStep('words')
        return
      }
      if (mode === 'create' && step === 'words') {
        setChallenge(makeChallenge(words))
        setPicks([])
        setStep('verify')
        return
      }
      if (mode === 'create' && step === 'verify') {
        const list = words.split(' ')
        if (!challenge || !challenge.positions.every((pos, i) => list[picks[i]] === list[pos]))
          throw new Error('助记词顺序不符，请核对备份')
      }
      const data = await request<WalletView>(importing ? 'import' : mode, {
        RepairID: mode === 'repair' ? (account?.ID ?? '') : repairID,
        ID: account?.ID ?? '',
        Name: name,
        Words: words,
        Extension: extension,
        Password: password,
        Count: importing ? count : 1,
      })
      onOpen(data)
    } catch (err) {
      if (err instanceof WalletRepairError && importing) setRepairID(err.id)
      notify(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }
  const submitLabel = busy
    ? '处理中…'
    : mode === 'create'
      ? { form: '生成助记词', words: '核对备份', verify: '创建钱包' }[step]
      : mode === 'backup'
        ? step === 'words'
          ? '完成'
          : '查看助记词'
        : mode === 'unlock'
          ? '解锁'
          : repair ? '保留原件并恢复' : '导入钱包'
  return (
    <Modal
      title={title}
      onClose={() => {
        if (!busy) onClose()
      }}
      dismissible={!busy}
      width={480}
      footer={
        <>
          <button className="btn btn-secondary" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button
            className="btn btn-primary"
            type="submit"
            form="wallet-access-form"
            disabled={busy || (step === 'verify' && picks.length !== 3)}
          >
            {submitLabel}
          </button>
        </>
      }
    >
      <form id="wallet-access-form" className="wallet-form" onSubmit={submit} autoComplete="off">
        {step === 'form' && (
          <>
            {repair && <p>将保留损坏原件。请输入原助记词和使用过的附加口令，并核对要恢复的账户数量。本地备注和交易记录可能无法恢复。</p>}
            {setup && (
              <label>
                钱包名称
                <input autoFocus required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} />
              </label>
            )}
            {importing && (
              <>
                <label>
                  英文 BIP39 助记词
                  <textarea
                    required
                    rows={3}
                    autoCapitalize="none"
                    autoComplete="off"
                    spellCheck={false}
                    value={words}
                    onChange={(e) => setWords(e.target.value)}
                  />
                </label>
                <details>
                  <summary>BIP39 附加口令（可选）</summary>
                  <label>
                    原钱包的附加口令
                    <input type="password" value={extension} onChange={(e) => setExtension(e.target.value)} />
                  </label>
                </details>
                <label>
                  恢复到账户编号
                  <input
                    type="number"
                    min={1}
                    max={2147483648}
                    step={1}
                    required
                    value={count || ''}
                    onChange={(e) => setCount(Number(e.target.value))}
                  />
                </label>
                {!repair && <p className="desktop-muted">相同助记词和附加口令会保留本机记录并更新钱包密码。</p>}
              </>
            )}
            <label>
              {setup ? '设置钱包密码' : '钱包密码'}
              <input
                type="password"
                required
                minLength={setup ? 10 : undefined}
                autoFocus={!setup}
                autoComplete="off"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </label>
            {setup && (
              <label>
                确认钱包密码
                <input
                  type="password"
                  required
                  autoComplete="off"
                  value={repeat}
                  onChange={(e) => setRepeat(e.target.value)}
                />
              </label>
            )}
          </>
        )}
        {step === 'words' && <MnemonicBackup words={words} hasExtension={hasExtension} request={request} />}
        {step === 'verify' && challenge && (
          <WordPicker
            words={words.split(' ')}
            challenge={challenge}
            picks={picks}
            onChange={(next) => {
              setPicks(next)
            }}
          />
        )}
      </form>
    </Modal>
  )
}
