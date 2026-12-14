package route

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
)

func TestSOCKS5AfterTorWaitsForSlowTarget(t *testing.T) {
	t.Parallel()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "document ready") }))
	defer site.Close()
	exit := newSOCKS5TestServer(t, "", "", func(host string, port int) (string, error) {
		if host != "slow-route.test" || port != 80 {
			return "", fmt.Errorf("unexpected destination %s:%d", host, port)
		}
		time.Sleep(12 * time.Second) // The final proxy has accepted the request and is still connecting.
		return site.Listener.Addr().String(), nil
	})
	session, status := newTestSession(t, "slow-exit", []HopConfig{{Kind: HopTor, ID: HopTor}, proxyHopConfig(t, "exit", "exit", exit.addr, "", "")}, nil, nil)
	session.cfg.StartTor = func(_ context.Context, _ string, base chain.Dialer, _ bool, _ func(int, string)) (TorClient, error) {
		return &testTorClient{base: base, done: make(chan struct{})}, nil
	}
	session.Start(t.Context())
	defer session.Stop()
	status.waitState(t, StateReady, 3*time.Second)
	client := http.Client{Transport: &http.Transport{DialContext: session.DialContext, DisableKeepAlives: true}, Timeout: 24 * time.Second}
	resp, err := client.Get("http://slow-route.test/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || string(data) != "document ready" {
		t.Fatalf("body=%q error=%v", data, err)
	}
}

func TestCanceledSOCKS5ConnectKeepsRouteReady(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	exit := newSOCKS5TestServer(t, "", "", func(string, int) (string, error) { close(started); <-release; return "", errors.New("test complete") })
	session := newTargetReplySession(t, exit.addr)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		conn, err := session.DialContext(ctx, "tcp", "cancel.test:443")
		if conn != nil {
			conn.Close()
		}
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("SOCKS5 CONNECT did not reach the proxy")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || session.Status().State != string(StateReady) {
			t.Fatalf("canceled request: error=%v route=%s", err, session.Status().State)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled request did not return")
	}
}
