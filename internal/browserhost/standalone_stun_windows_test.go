//go:build windows

package browserhost

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

type localSTUNProbe struct {
	url      string
	family   string
	ifIndex  int
	port     int
	packets  atomic.Int64
	requests atomic.Int64
}

// Use one local destination per active interface and address family. Traffic
// to these addresses can stay inside Windows even for a non-loopback NIC.
func startLocalSTUNProbes(t *testing.T) []*localSTUNProbe {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatalf("enumerate STUN interfaces (%T)", err)
	}
	type destination struct {
		index int
		ip    netip.Addr
	}
	var targets []destination
	local := make(map[netip.Addr]bool)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			t.Fatalf("enumerate STUN addresses for interface %d (%T)", iface.Index, err)
		}
		selected := make(map[int]bool)
		for _, addr := range addrs {
			subnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(subnet.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			local[ip] = true
			if iface.Flags&net.FlagLoopback != 0 || selected[ip.BitLen()] {
				continue
			}
			if ip.IsGlobalUnicast() || (ip.Is4() && ip.IsLinkLocalUnicast()) {
				targets = append(targets, destination{iface.Index, ip})
				selected[ip.BitLen()] = true
			}
		}
	}
	if len(targets) == 0 {
		t.Skip("requires an active non-loopback IPv4 or non-link-local IPv6 address")
	}
	var probes []*localSTUNProbe
	for _, target := range targets {
		probes = append(probes, startLocalSTUNProbe(t, target.index, target.ip, local))
	}
	return probes
}

func startLocalSTUNProbe(t *testing.T, index int, ip netip.Addr, local map[netip.Addr]bool) *localSTUNProbe {
	t.Helper()
	family, network := "IPv4", "udp4"
	if ip.Is6() {
		family, network = "IPv6", "udp6"
	}
	bind := &net.UDPAddr{IP: ip.AsSlice()}
	conn, err := net.ListenUDP(network, bind)
	if err != nil {
		t.Fatalf("bind %s STUN observer on interface %d (%T)", family, index, err)
	}
	addr := conn.LocalAddr().(*net.UDPAddr)
	probe := &localSTUNProbe{url: "stun:" + addr.String(), family: family, ifIndex: index, port: addr.Port}
	// Exclude only this exact control transaction. Resetting live counters
	// after the round trip could erase a concurrent packet.
	control := [20]byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42}
	if _, err := rand.Read(control[8:]); err != nil {
		t.Fatalf("create %s STUN control for interface %d (%T)", family, index, err)
	}
	done := make(chan error, 1)
	go func() { done <- probe.serve(conn, local, control[:]) }()
	t.Cleanup(func() {
		conn.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("%s STUN observer on interface %d stopped unexpectedly (%T)", family, index, err)
		}
	})
	client, err := net.DialUDP(network, bind, addr)
	if err != nil {
		t.Fatalf("open %s STUN control on interface %d (%T)", family, index, err)
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set %s STUN deadline on interface %d (%T)", family, index, err)
	}
	if _, err := client.Write(control[:]); err != nil {
		t.Fatalf("send %s STUN control on interface %d (%T)", family, index, err)
	}
	var reply [64]byte
	n, err := client.Read(reply[:])
	if err != nil || n != 28+len(bind.IP) || binary.BigEndian.Uint16(reply[:2]) != 0x0101 || !bytes.Equal(reply[4:20], control[4:]) {
		t.Fatalf("%s STUN control failed on interface %d (%T)", family, index, err)
	}
	return probe
}

func (p *localSTUNProbe) serve(conn *net.UDPConn, local map[netip.Addr]bool, control []byte) error {
	var buf [65535]byte
	for {
		n, peer, err := conn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return err
		}
		ip := peer.Addr().Unmap().WithZone("")
		if !local[ip] {
			continue
		}
		isControl := bytes.Equal(buf[:n], control)
		if !isControl {
			p.packets.Add(1)
		}
		if n < 20 || n%4 != 0 || binary.BigEndian.Uint16(buf[:2]) != 1 ||
			int(binary.BigEndian.Uint16(buf[2:4])) != n-20 || binary.BigEndian.Uint32(buf[4:8]) != 0x2112a442 {
			continue
		}
		if !isControl {
			p.requests.Add(1)
		}
		// XOR-MAPPED-ADDRESS uses the cookie for IPv4 and the cookie plus
		// the entire transaction ID for IPv6.
		raw := ip.AsSlice()
		response := make([]byte, 28+len(raw))
		binary.BigEndian.PutUint16(response[:2], 0x0101)
		binary.BigEndian.PutUint16(response[2:4], uint16(len(response)-20))
		copy(response[4:20], buf[4:20])
		binary.BigEndian.PutUint16(response[20:22], 0x0020)
		binary.BigEndian.PutUint16(response[22:24], uint16(4+len(raw)))
		response[25] = 1
		if ip.Is6() {
			response[25] = 2
		}
		binary.BigEndian.PutUint16(response[26:28], peer.Port()^0x2112)
		for i, octet := range raw {
			response[28+i] = octet ^ buf[4+i]
		}
		if _, err := conn.WriteToUDPAddrPort(response, peer); err != nil {
			return err
		}
	}
}
