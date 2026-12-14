package servermetrics

import (
	"math"
	"testing"
)

func TestLinuxSamples(t *testing.T) {
	first, err := parse("uptime 100\ncpu 100 5 40 500 10 2 3 0 80 1\nMemTotal: 1024\nMemAvailable: 768\nroot 0\ndisk sda 150 20 12\ndisk vdb 50 10 6\n")
	if err != nil {
		t.Fatal(err)
	}
	base := first.UsageSince(Sample{})
	if base.CPU != nil || base.Disk != nil || base.Memory.Used != 256*1024 || base.RootFree == nil || *base.RootFree != 0 {
		t.Fatalf("first sample: %+v", base)
	}
	next, err := parse("uptime 105\ncpu 120 5 50 560 20 2 3 0 96 1\nMemTotal: 1024\nMemAvailable: 0\nroot 4096\ndisk sda 1150 130 52\ndisk vdb 3050 210 406\n")
	if err != nil {
		t.Fatal(err)
	}
	u := next.UsageSince(first)
	if u.CPU == nil || math.Abs(*u.CPU-30) > .001 || u.Memory.Used != u.Memory.Total || *u.RootFree != 4096*1024 {
		t.Fatal("unexpected CPU, memory or free space", u)
	}
	if u.Disk == nil || u.Disk.Name != "vdb" || u.Disk.Busy != 60 || u.Disk.Read != 20480 || u.Disk.Write != 40960 {
		t.Fatalf("disk = %+v", u.Disk)
	}
	if reset := first.UsageSince(next); reset.CPU != nil || reset.Disk != nil {
		t.Fatal("compared counters across a restart")
	}
	partial, err := parse("uptime 106\nMemTotal: 1024\nroot 48\n")
	if err != nil {
		t.Fatal(err)
	}
	u = partial.UsageSince(next)
	if u.Memory != nil || u.Disk != nil || u.CPU != nil || *u.RootFree != 48*1024 {
		t.Fatal("unavailable metric reported as zero")
	}
	if _, err = parse("shell unavailable"); err == nil {
		t.Fatal("accepted an unsupported environment")
	}
	idle, err := parse("uptime 105\ndisk sda 150 20 12\n")
	if err != nil {
		t.Fatal(err)
	}
	if d := idle.UsageSince(first).Disk; d == nil || d.Busy != 0 {
		t.Fatal("zero disk load must be reportable")
	}
}
