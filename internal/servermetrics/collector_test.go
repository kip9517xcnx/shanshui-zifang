package servermetrics

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestCollectorUsesIndependentExecChannel(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(key)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var count atomic.Int32
	received := make(chan struct{})
	resume := make(chan struct{})
	defer close(resume)
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		sc, chans, reqs, err := ssh.NewServerConn(raw, cfg)
		if err != nil {
			return
		}
		defer sc.Close()
		go ssh.DiscardRequests(reqs)
		for ch := range chans {
			channel, r, err := ch.Accept()
			if err != nil {
				return
			}
			go func() {
				defer channel.Close()
				for cmd := range r {
					var arg struct{ Command string }
					if cmd.Type != "exec" || ssh.Unmarshal(cmd.Payload, &arg) != nil || arg.Command != "sh -s" {
						_ = cmd.Reply(false, nil)
						continue
					}
					_ = cmd.Reply(true, nil)
					script, err := io.ReadAll(channel)
					if err != nil {
						return
					}
					if !strings.Contains(string(script), "/proc/stat") || strings.ContainsRune(string(script), '\r') {
						return
					}
					n := count.Add(1)
					if n == 1 {
						close(received)
						<-resume
					}
					fmt.Fprint(channel, "uptime 10\nMemTotal: 256\nMemAvailable: 64\n")
					_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
					return
				}
			}()
		}
	}()
	client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{User: "fixture", HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	collector := NewCollector()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failed := make(chan error, 1)
	go func() { _, e := collector.Read(ctx, client); failed <- e }()
	select {
	case <-received:
	case <-time.After(4 * time.Second):
		t.Fatal("remote probe did not start")
	}
	cancel()
	select {
	case e := <-failed:
		if e == nil {
			t.Fatal("cancelled probe succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("slow probe blocked page close")
	}
	// Even while that remote command ignores cancellation, the same SSH transport can open another channel.
	another, err := client.NewSession()
	if err != nil {
		t.Fatal("probe cancelled the shared connection", err)
	}
	another.Close()
}
