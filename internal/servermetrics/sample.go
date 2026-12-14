// Package servermetrics samples a Linux host through an existing SSH transport.
package servermetrics

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

type cpuCounters struct{ Busy, Total uint64 }
type diskCounters struct{ busy, reads, writes uint64 }
type Sample struct {
	uptime   float64
	cpu      *cpuCounters
	memory   *Memory
	rootFree *uint64
	disks    map[string]diskCounters
}
type Memory struct {
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}
type Disk struct {
	Name  string  `json:"name"`
	Busy  float64 `json:"busy"`
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}
type Usage struct {
	CPU      *float64 `json:"cpu,omitempty"`
	Memory   *Memory  `json:"memory,omitempty"`
	Disk     *Disk    `json:"disk,omitempty"`
	RootFree *uint64  `json:"rootFree,omitempty"`
}

func counters(fields []string) ([]uint64, bool) {
	values := make([]uint64, len(fields))
	for i, field := range fields {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return nil, false
		}
		values[i] = n
	}
	return values, true
}

func parse(output string) (Sample, error) {
	s := Sample{disks: map[string]diskCounters{}}
	var total, available *uint64
	for line := range strings.Lines(output) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "uptime":
			s.uptime, _ = strconv.ParseFloat(f[1], 64)
		case "cpu":
			if len(f) < 9 {
				continue
			}
			ticks, ok := counters(f[1:9])
			if !ok {
				continue
			}
			cpu := cpuCounters{Busy: ticks[0] + ticks[1] + ticks[2] + ticks[5] + ticks[6]}
			for _, n := range ticks {
				cpu.Total += n
			}
			s.cpu = &cpu
		case "MemTotal:", "MemAvailable:", "root":
			n, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				continue
			}
			n *= 1024
			switch f[0] {
			case "MemTotal:":
				total = &n
			case "MemAvailable:":
				available = &n
			case "root":
				s.rootFree = &n
			}
		case "disk":
			if len(f) != 5 {
				continue
			}
			v, ok := counters(f[2:])
			if ok {
				s.disks[f[1]] = diskCounters{v[0], v[1], v[2]}
			}
		}
	}
	if total != nil && available != nil && *total > 0 && *available <= *total {
		s.memory = &Memory{*total - *available, *total}
	}
	if !(s.uptime > 0) || math.IsInf(s.uptime, 0) {
		return Sample{}, errors.New("缺少 Linux 运行时间")
	}
	return s, nil
}

// UsageSince compares two readings from the same SSH connection. Memory and
// free space are available even on the first reading.
func (s Sample) UsageSince(prev Sample) Usage {
	u := Usage{Memory: s.memory, RootFree: s.rootFree}
	elapsed := s.uptime - prev.uptime
	if prev.uptime <= 0 || elapsed <= 0 {
		return u
	}
	if a, b := s.cpu, prev.cpu; a != nil && b != nil && a.Total > b.Total && a.Busy >= b.Busy && a.Busy-b.Busy <= a.Total-b.Total {
		percent := 100 * float64(a.Busy-b.Busy) / float64(a.Total-b.Total)
		u.CPU = &percent
	}
	for name, now := range s.disks {
		old, ok := prev.disks[name]
		if !ok || now.busy < old.busy || now.reads < old.reads || now.writes < old.writes {
			continue
		}
		// Linux block statistics count 512-byte sectors and milliseconds of I/O.
		disk := Disk{Name: name, Busy: math.Min(100, float64(now.busy-old.busy)/(10*elapsed)), Read: float64(now.reads-old.reads) * 512 / elapsed, Write: float64(now.writes-old.writes) * 512 / elapsed}
		if u.Disk == nil || disk.Busy > u.Disk.Busy || (disk.Busy == u.Disk.Busy && name < u.Disk.Name) {
			u.Disk = &disk
		}
	}
	return u
}
