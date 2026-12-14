package forward

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
)

func TestForwarderTrafficCounters(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	remoteHost, remotePortText, _ := net.SplitHostPort(echo.Addr().String())
	remotePort, _ := strconv.Atoi(remotePortText)

	traffic := &Traffic{}
	f, err := StartWithTraffic(context.Background(), domain.Forward{
		LocalHost: "127.0.0.1", LocalPort: 0,
		RemoteHost: remoteHost, RemotePort: remotePort,
	}, chain.Direct{}, traffic)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	client, err := net.Dial("tcp", f.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("hello-traffic")
	if _, err := client.Write(payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(client, buf); err != nil {
		t.Fatal(err)
	}
	_ = client.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		in, out := traffic.Snapshot()
		if in >= int64(len(payload)) && out >= int64(len(payload)) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	in, out := traffic.Snapshot()
	t.Fatalf("traffic in=%d out=%d, want at least %d each", in, out, len(payload))
}

type permanentFailListener struct{}

func (permanentFailListener) Accept() (net.Conn, error) {
	return nil, errors.New("permanent accept failure")
}
func (permanentFailListener) Close() error   { return nil }
func (permanentFailListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestAcceptPermanentErrorStopsLoop(t *testing.T) {
	f := &Forwarder{
		listener: permanentFailListener{},
		active:   map[net.Conn]struct{}{},
		done:     make(chan struct{}),
	}
	f.wg.Add(1)
	go f.acceptLoop(context.Background())
	select {
	case <-f.Done():
	case <-time.After(time.Second):
		t.Fatal("accept loop did not stop on a permanent error")
	}
	if f.Err() == nil {
		t.Fatal("permanent accept error was not recorded")
	}
	f.wg.Wait()
}
