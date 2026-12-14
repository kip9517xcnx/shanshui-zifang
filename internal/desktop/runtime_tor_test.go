package desktop

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

type torPageTestClient struct {
	done chan struct{}
	once sync.Once
}

func (c *torPageTestClient) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, nil
}
func (c *torPageTestClient) Done() <-chan struct{} { return c.done }
func (c *torPageTestClient) Close()                { c.once.Do(func() { close(c.done) }) }

func TestTorPageSessionsTrackIndependentUsers(t *testing.T) {
	manager := route.NewManager(nil)
	manager.SetSnapshot(route.NewSnapshot(nil, nil, []route.Route{{ID: "route", Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}}}}, nil, nil))
	manager.SetTorStarter(func(_ context.Context, _ string, _ chain.Dialer, _ bool, progress func(int, string)) (route.TorClient, error) {
		progress(100, "线路已建立")
		return &torPageTestClient{done: make(chan struct{})}, nil
	})
	first, err := manager.Acquire("brw:first", "route", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Acquire("brw:second", "route", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.CloseAll()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (first.TorClient(0) == nil || second.TorClient(0) == nil) {
		time.Sleep(10 * time.Millisecond)
	}
	firstClient, secondClient := first.TorClient(0), second.TorClient(0)
	if firstClient == nil || secondClient == nil || firstClient == secondClient {
		t.Fatal("sessions do not have distinct ready Tor clients")
	}
	if first.TorClient(-1) != nil || first.TorClient(1) != nil {
		t.Fatal("invalid hop accepted")
	}
	app := &desktopApp{routeManager: manager}
	sessions := app.torSessions()
	if len(sessions) != 2 || sessions[0].SessionKey != "brw:first" || sessions[1].SessionKey != "brw:second" {
		t.Fatalf("sessions = %+v", sessions)
	}
	manager.Release("brw:first")
	if first.TorClient(0) != nil {
		t.Fatal("released Tor client is still visible")
	}
	sessions = app.torSessions()
	if len(sessions) != 1 || sessions[0].SessionKey != "brw:second" || second.TorClient(0) != secondClient {
		t.Fatalf("remaining session = %+v", sessions)
	}
}
