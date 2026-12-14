import { useState, type ReactNode } from 'react'
import { ConfirmDialog } from './ConfirmDialog'

export function useDirtyDialog(onClose: () => void, dirty: boolean) {
  const [confirming, setConfirming] = useState(false)
  const requestClose = () => {
    if (dirty) {
      setConfirming(true)
      return
    }
    onClose()
  }
  const confirmNode: ReactNode = confirming ? (
    <ConfirmDialog
      title="放弃未保存的修改"
      message="当前表单有未保存的修改，关闭后会丢失。确定关闭？"
      confirmLabel="放弃修改"
      onCancel={() => setConfirming(false)}
      onConfirm={() => {
        setConfirming(false)
        onClose()
      }}
    />
  ) : null
  return { requestClose, confirmNode }
}
