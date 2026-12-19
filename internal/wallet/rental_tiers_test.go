package wallet

import (
	"bytes"
	"net/http"
	"slices"
	"testing"

	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

func tierTestAddress(octet byte) string {
	return address.Address(append([]byte{0x41}, bytes.Repeat([]byte{octet}, 20)...)).String()
}

func TestRentalTiersValidationAndSelection(t *testing.T) {
	owner, vendor, other := tierTestAddress(1), tierTestAddress(2), tierTestAddress(3)
	if old, err := normalizeRentalTiers(nil, owner); err != nil || old != nil {
		t.Fatal("legacy fixed rental settings changed")
	}
	input := []RentalTier{
		{Energy: 130000, Address: " " + other + " ", Amount: "2.000001"},
		{Energy: 65000, Address: vendor, Amount: " 002.100000 "},
		{Energy: 140000, Address: other, Amount: "2.000001"},
		{Energy: 64000, Address: vendor, Amount: "1"},
	}
	before := slices.Clone(input)
	tiers, err := normalizeRentalTiers(input, owner)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(input, before) || tiers[1].Amount != "2.1" || tiers[2].Address != other || tiers[0].Energy != 64000 || tiers[3].Energy != 140000 {
		t.Fatal("normalization or immutable copy failed")
	}
	for _, tc := range []struct {
		required int64
		expected int
	}{{64000, 0}, {64001, 2}, {65000, 2}, {130000, 2}, {130001, 3}} {
		got, err := pickRentalTier(tiers, tc.required)
		if err != nil || got != tiers[tc.expected] {
			t.Fatalf("wrong cheapest sufficient package for %d", tc.required)
		}
	}
	for _, required := range []int64{-1, 0, 140001} {
		if _, err := pickRentalTier(tiers, required); err == nil {
			t.Fatal("accepted uncovered or invalid energy")
		}
	}
	if _, err := pickRentalTier(nil, 65000); err == nil {
		t.Fatal("no package available")
	}
	for _, bad := range []RentalTier{
		{0, vendor, "1"}, {-5, vendor, "1"}, {1_000_000_001, vendor, "1"}, {1, owner, "1"},
		{1, "invalid", "1"}, {1, vendor, "-1"}, {1, vendor, "0"}, {1, vendor, "1.0000001"},
		{1, vendor, "9223372036854.775808"}, {64000, vendor, "2"},
	} {
		if _, err := normalizeRentalTiers([]RentalTier{tiers[0], bad}, owner); err == nil {
			t.Fatalf("accepted invalid package with capacity %d and amount %s", bad.Energy, bad.Amount)
		}
	}
	maxTiers := make([]RentalTier, 9)
	for i := range maxTiers {
		maxTiers[i] = RentalTier{int64(i + 1), vendor, "0.000001"}
	}
	if _, err := normalizeRentalTiers(maxTiers[:8], owner); err != nil {
		t.Fatal(err)
	}
	if _, err := normalizeRentalTiers(maxTiers, owner); err == nil {
		t.Fatal("accepted more than eight tiers")
	}
}

func TestRentalTiersPersistAndBindToTask(t *testing.T) {
	m, _, _ := fixtureClient(t, http.NotFoundHandler())
	s := NewSession(t.TempDir(), bridge(m))
	defer s.Close()
	populate(t, s)
	view := run(t, s, Command{Action: "network", Network: "tron"}).(View)
	settings := Command{Action: "set-rental", ID: view.Open.ID, Number: view.Number, Network: view.Network, To: tierTestAddress(1), Amount: "2", Auto: true,
		Tiers: []RentalTier{{130000, tierTestAddress(2), "4"}, {65000, tierTestAddress(3), "1.75"}}}
	saved := run(t, s, settings).(View)
	if saved.Rental.Amount != "2" || saved.Rental.Address != settings.To || !saved.Rental.Auto || len(saved.Rental.Tiers) != 2 || saved.Rental.Tiers[0].Amount != "1.75" {
		t.Fatal("fixed rental or optional tiers not persisted")
	}
	settings.Tiers[0].Amount = "0.000001"
	if s.rentalPreset().Tiers[1].Amount != "4" {
		t.Fatal("caller retained mutable access to saved tiers")
	}
	create := Command{Action: "batch-create", ID: settings.ID, Number: 1, Network: "tron", Name: "能量套餐", Batch: &BatchInput{Mode: "rent", FeeLimit: "25", Rows: []BatchItem{{To: tierTestAddress(4), Amount: "1"}}}}
	task := run(t, s, create).(BatchTask)
	if !slices.Equal(task.Tiers, saved.Rental.Tiers) || task.RentalAmount != "4" {
		t.Fatal("task did not retain all reviewed packages and maximum rental amount")
	}
	s.Close()
	reopened := run(t, s, Command{Action: "unlock", ID: settings.ID, Password: testPassword}).(View)
	waitRoute(t, s.link)
	if !slices.Equal(reopened.Rental.Tiers, task.Tiers) {
		t.Fatal("tiers lost on reopening")
	}
	settings.Tiers = nil
	plain := run(t, s, settings).(View)
	if len(plain.Rental.Tiers) != 0 || plain.Rental.Amount != "2" {
		t.Fatal("removing tiers damaged fixed payment settings")
	}
	rejects(t, s, Command{Action: "batch-start", ID: settings.ID, Number: 1, Network: "tron", TaskID: task.ID, Revision: task.Revision, PIN: testPIN})
	if len(s.vault.data.Payments) != 0 {
		t.Fatal("settings change caused an unapproved rental payment")
	}
}
