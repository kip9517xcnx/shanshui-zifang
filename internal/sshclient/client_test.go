package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"golang.org/x/crypto/ssh"
)

func TestKeepAliveRequests(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	serverConfig := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil },
	}
	serverConfig.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	var keepalives atomic.Int64
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				serverConn, chans, reqs, err := ssh.NewServerConn(c, serverConfig)
				if err != nil {
					c.Close()
					return
				}
				defer serverConn.Close()
				go func() {
					for req := range reqs {
						if req.Type == "keepalive@openssh.com" {
							keepalives.Add(1)
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							continue
						}
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
					}
				}()
				for ch := range chans {
					_ = ch.Reject(ssh.UnknownChannelType, "not used")
				}
			}(conn)
		}
	}()

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	client, err := Connect(context.Background(), Config{
		Target:          domain.SSHTarget{Host: host, Port: port, User: "test"},
		Auth:            domain.Auth{Password: "ignored"},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Dialer:          chain.Direct{},
		KeepAlive:       20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if keepalives.Load() >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("keepalive requests = %d, want >= 2", keepalives.Load())
}
