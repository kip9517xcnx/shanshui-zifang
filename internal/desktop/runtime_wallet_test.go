package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/wallet"
)

func TestWalletPlaintextExport(t *testing.T) {
	const fixture = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	p := filepath.Join(t.TempDir(), "backup.txt")
	ledger := filepath.Join(t.TempDir(), "pending")
	choose := func() (string, error) { return p, nil }
	if saved, err := exportWalletWords(t.Context(), fixture, ledger, func() (string, error) { return "", errors.New("cancelled by user") }); err != nil || saved {
		t.Fatal("cancelled", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if saved, err := exportWalletWords(ctx, fixture, ledger, choose); err == nil || saved {
		t.Fatal("closed wallet wrote backup")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("unexpected file after cancellation")
	}
	if saved, err := exportWalletWords(t.Context(), fixture, ledger, choose); err != nil || !saved {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil || string(raw) != fixture+"\n" {
		t.Fatal("incorrect recovery phrase export")
	}
}

func TestWalletExplorerOpensOnlyValidatedServiceURL(t *testing.T) {
	q := wallet.Command{Action: "explore-transaction", ID: "wallet-id", Network: "ethereum", Number: 1, Hash: "synthetic-hash"}
	const validated = "https://etherscan.io/tx/0xsynthetic"
	var opened []string
	service := func(_ context.Context, got wallet.Command) (any, error) {
		if got != q {
			t.Fatalf("command changed: %+v", got)
		}
		return validated, nil
	}
	open := func(value string) error {
		opened = append(opened, value)
		return nil
	}
	value, err := executeWalletCommand(t.Context(), q, service, open)
	if err != nil || value != true || len(opened) != 1 || opened[0] != validated {
		t.Fatal("validated explorer link not opened exactly once", value, opened, err)
	}
	opened = nil
	urlOnly := q
	urlOnly.Action = "transaction-explorer-url"
	value, err = executeWalletCommand(t.Context(), urlOnly, service, open)
	if err != nil || value != validated || len(opened) != 0 {
		t.Fatal("URL request must only return the validated link", value, opened, err)
	}
	failedService := func(context.Context, wallet.Command) (any, error) {
		return nil, errors.New("transaction is outside the selected wallet")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	badValue := func(context.Context, wallet.Command) (any, error) { return map[string]string{"URL": validated}, nil }
	for _, command := range []wallet.Command{q, urlOnly} {
		if _, err := executeWalletCommand(t.Context(), command, failedService, open); err == nil || len(opened) != 0 {
			t.Fatal("service rejection opened the system browser", opened, err)
		}
		if _, err := executeWalletCommand(canceled, command, service, open); err == nil || len(opened) != 0 {
			t.Fatal("canceled click opened the system browser", opened, err)
		}
		if _, err := executeWalletCommand(t.Context(), command, badValue, open); err == nil || len(opened) != 0 {
			t.Fatal("untyped target opened the system browser", opened, err)
		}
	}
}
