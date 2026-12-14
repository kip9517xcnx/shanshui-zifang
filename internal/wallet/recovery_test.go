package wallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDamagedWalletIsolationAndRecovery(t *testing.T) {
	for _, damage := range []string{"truncated", "keys-only"} {
		t.Run(damage, func(t *testing.T) {
			dir := t.TempDir()
			s := NewSession(dir, nil)
			defer s.Close()
			q := Command{Action: "import", Name: "first", Words: publicWords, Password: testPassword, Count: 2}
			original := run(t, s, q).(View)
			run(t, s, Command{Action: "rename-account", ID: original.Open.ID, Number: 2, Name: "fixture label"})
			other := q
			other.Extension = "second seed"
			other.Name = "healthy"
			healthy := run(t, s, other).(View)
			s.Close()
			path := filepath.Join(dir, original.Open.ID+".wallet")
			file, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			damaged := file[:len(file)/2]
			if damage == "keys-only" {
				var envelope diskWallet
				if err = json.Unmarshal(file, &envelope); err != nil {
					t.Fatal(err)
				}
				envelope.Keys = []byte("incomplete key envelope")
				damaged, err = json.Marshal(envelope)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err = os.WriteFile(path, damaged, 0600); err != nil {
				t.Fatal(err)
			}
			svc := NewService(dir, nil, nil)
			defer svc.Close()
			execute := func(q Command) View {
				t.Helper()
				value, err := svc.Execute(t.Context(), q)
				if err != nil {
					t.Fatal(q.Action, err)
				}
				return value.(View)
			}
			checkList := func(v View) {
				t.Helper()
				if len(v.Accounts) != 2 {
					t.Fatalf("%d wallets", len(v.Accounts))
				}
				for _, a := range v.Accounts {
					if a.Damaged != (a.ID == original.Open.ID) {
						t.Fatal("incorrect damage marker")
					}
				}
			}
			checkList(execute(Command{Action: "view"}))
			checkList(execute(Command{Action: "unlock", ID: healthy.Open.ID, Password: testPassword}))
			_, err = svc.Execute(t.Context(), q)
			var confirm *RepairRequired
			if !errors.As(err, &confirm) || confirm.ID != original.Open.ID {
				t.Fatalf("missing explicit repair request: %v", err)
			}
			q.RepairID = confirm.ID
			wrong := q
			wrong.Extension = other.Extension
			if _, err = svc.Execute(t.Context(), wrong); err == nil {
				t.Fatal("unrelated seed accepted")
			}
			before, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, damaged) {
				t.Fatal("unconfirmed repair changed original")
			}
			if err = preserveDamagedWallet(path, damaged); err != nil {
				t.Fatal(err)
			} // Simulate a stop after preserving the original.
			repaired := execute(q)
			if repaired.Open.ID != original.Open.ID || repaired.Addresses != original.Addresses || repaired.Count != 2 {
				t.Fatal("identity not restored")
			}
			if damage == "keys-only" && repaired.AccountNames[2] != "fixture label" {
				t.Fatal("recoverable journal was lost")
			}
			backups, err := filepath.Glob(path + ".damaged-*.bak")
			if err != nil || len(backups) != 1 {
				t.Fatalf("backups: %v %v", backups, err)
			}
			copy, err := os.ReadFile(backups[0])
			if err != nil || !bytes.Equal(copy, damaged) {
				t.Fatal("original bytes not preserved")
			}
			reopened := NewVault(dir)
			defer reopened.Lock()
			if err = reopened.Unlock(original.Open.ID, testPassword); err != nil {
				t.Fatal(err)
			}
			if err = reopened.Unlock(healthy.Open.ID, testPassword); err != nil {
				t.Fatal(err)
			}
		})
	}
}
