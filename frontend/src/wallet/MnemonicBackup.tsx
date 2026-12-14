import { useNotice } from '../components/Toast'
import { useState } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { errorText, type Request } from './useWallet'

export function MnemonicBackup({
  words,
  hasExtension,
  request,
}: {
  words: string
  hasExtension: boolean
  request: Request
}) {
  const notify = useNotice()
  const [saving, setSaving] = useState(false)
  async function backup(file: boolean) {
    setSaving(true)
    try {
      if (file) {
        if (await request<boolean>('export-words', { Words: words })) notify('助记词已导出到所选文件', 'success')
      } else {
        await Clipboard.SetText(words)
        notify('助记词已复制到剪贴板', 'success')
      }
    } catch (err) {
      notify(errorText(err), 'error')
    } finally {
      setSaving(false)
    }
  }
  return (
    <>
      <p className="wallet-notice">
        剪贴板和导出的文件都会保存明文助记词，请妥善保管。{hasExtension && '恢复时还需要原来的 BIP39 附加口令。'}
      </p>
      <ol className="wallet-words">
        {words.split(' ').map((word, i) => (
          <li key={i}>
            <small>{i + 1}</small>
            {word}
          </li>
        ))}
      </ol>
      <div className="wallet-inline-actions">
        <button type="button" className="btn btn-secondary" disabled={saving} onClick={() => void backup(false)}>
          复制助记词
        </button>
        <button type="button" className="btn btn-secondary" disabled={saving} onClick={() => void backup(true)}>
          导出明文文件…
        </button>
      </div>
    </>
  )
}

function shuffled<T>(values: T[]) {
  const result = [...values]
  for (let i = result.length - 1; i > 0; i--) {
    const j = crypto.getRandomValues(new Uint32Array(1))[0] % (i + 1)
    ;[result[i], result[j]] = [result[j], result[i]]
  }
  return result
}

export function makeChallenge(words: string) {
  const indices = words.split(' ').map((_, i) => i)
  return {
    positions: shuffled(indices)
      .slice(0, 3)
      .sort((a, b) => a - b),
    choices: shuffled(indices),
  }
}

export function WordPicker({
  words,
  challenge,
  picks,
  onChange,
}: {
  words: string[]
  challenge: ReturnType<typeof makeChallenge>
  picks: number[]
  onChange: (p: number[]) => void
}) {
  return (
    <>
      <div className="wallet-answer-slots">
        {challenge.positions.map((pos, i) => (
          <button
            key={pos}
            type="button"
            className="btn btn-secondary"
            disabled={i >= picks.length}
            onClick={() => onChange(picks.slice(0, i))}
          >
            <small>第 {pos + 1} 词</small>
            {i < picks.length ? words[picks[i]] : '待选择'}
          </button>
        ))}
      </div>
      <div className="wallet-word-options" aria-label="候选助记词">
        {challenge.choices.map((i) => (
          <button
            key={i}
            type="button"
            className="btn btn-secondary"
            disabled={picks.includes(i) || picks.length === challenge.positions.length}
            onClick={() => onChange([...picks, i])}
          >
            {words[i]}
          </button>
        ))}
      </div>
    </>
  )
}
