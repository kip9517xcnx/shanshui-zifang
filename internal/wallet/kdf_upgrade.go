package wallet

import (
	"log"

	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
)

// Keep the authenticated file and its journal usable until the replacement is on disk.
func (v *Vault) upgradeOnUnlock(keys *portablevault.Session, password, journalPass string) error {
	assetsChanged := v.data.migrateAssets()
	keyBytes, nextKeys, err := keys.UpgradeKDF(password)
	nextKeys.Close()
	if err != nil {
		return err
	}
	stateBytes, nextJournal, err := v.journal.UpgradeKDF(journalPass)
	if err != nil {
		return err
	}
	if keyBytes == nil && stateBytes == nil && !assetsChanged {
		return nil
	}
	next := *v
	if keyBytes != nil {
		next.file.Keys = keyBytes
	}
	if nextJournal != nil {
		next.file.State = stateBytes
		next.journal = nextJournal
	}
	if assetsChanged {
		err = next.saveState(next.data)
	} else {
		err = next.write(next.account.ID, next.file)
	}
	if err != nil {
		nextJournal.Close()
		return err
	}
	if nextJournal != nil {
		v.journal.Close()
	}
	*v = next
	return nil
}

func logKDFRetry(err error) {
	log.Printf("wallet: 加密参数升级未保存，将在下次验证时重试：%v", err)
}
