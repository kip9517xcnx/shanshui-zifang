package route

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
)

func TestRetryWakesBackoffOnceAndLeavesReadySessionAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newTestSession(t, "manual-retry", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor"}}, nil, nil)
		var starts, ready int
		s.cfg.OnStatus = func(st Status) {
			if st.State == string(StateReady) {
				ready++
			}
		}
		s.cfg.StartTor = func(_ context.Context, _ string, base chain.Dialer, _ bool, progress func(int, string)) (TorClient, error) {
			starts++
			if starts == 1 {
				progress(10, "已连接中继")
				return nil, errors.New("timeout")
			}
			return &testTorClient{base: base, done: make(chan struct{})}, nil
		}
		s.Start(t.Context())
		defer s.Stop()
		synctest.Wait()
		if st := s.Status(); st.State != string(StateRetrying) || st.RetryAt <= time.Now().UnixMilli() {
			t.Fatal("expected an active backoff", st)
		}
		now := time.Now()
		s.Retry()
		synctest.Wait()
		if starts != 2 || ready != 1 || time.Now() != now {
			t.Fatal("manual retry waited for the timer or retried more than once", starts, ready)
		}
		s.Retry()
		s.Retry()
		time.Sleep(2 * initialRetryDelay)
		synctest.Wait()
		if starts != 2 || ready != 1 {
			t.Fatal("ready session was reset by duplicate retry", starts, ready)
		}
	})
}

func TestStoppingConnectingSessionDoesNotPublishRetryOrDuplicateStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newTestSession(t, "cancel-start", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor"}}, nil, nil)
		var retries, stops int
		s.cfg.OnStatus = func(st Status) {
			switch SessionState(st.State) {
			case StateRetrying:
				retries++
			case StateStopped:
				stops++
			}
		}
		s.cfg.StartTor = func(ctx context.Context, _ string, _ chain.Dialer, _ bool, progress func(int, string)) (TorClient, error) {
			progress(10, "已连接中继")
			<-ctx.Done()
			return nil, ctx.Err()
		}
		s.Start(t.Context())
		synctest.Wait()
		s.Stop()
		s.Stop()
		s.Retry()
		synctest.Wait()
		st := s.Status()
		if stops != 1 || retries != 0 || st.State != string(StateStopped) || st.RetryCount != 0 || st.RetryAt != 0 || st.Error != "" || st.Hops[0].Error != "" || st.Hops[0].Bootstrap != nil {
			t.Fatalf("stops=%d retries=%d status=%+v", stops, retries, st)
		}
	})
}

func TestRetryDropsPreviousBootstrapAndTimeoutDuringNewAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newTestSession(t, "new-attempt", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor"}}, nil, nil)
		var starts int
		var priorProgress func(int, string)
		s.cfg.StartTor = func(ctx context.Context, _ string, _ chain.Dialer, _ bool, progress func(int, string)) (TorClient, error) {
			starts++
			if starts == 1 {
				priorProgress = progress
				progress(10, "旧阶段")
				return nil, errors.New("旧连接超时")
			}
			progress(35, "新阶段")
			<-ctx.Done()
			return nil, ctx.Err()
		}
		s.Start(t.Context())
		defer s.Stop()
		synctest.Wait()
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		priorProgress(10, "旧阶段")
		st := s.Status()
		if st.State != string(StateConnecting) || st.Error != "" || st.Hops[0].BootstrapDetail != "新阶段" || st.Hops[0].Error != "" {
			t.Fatal("new attempt inherited stale error", st)
		}
	})
}

func TestSessionRetryBurstDoesNotSkipNextBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newTestSession(t, "retry-burst", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor"}}, nil, nil)
		starts := 0
		allowSecondFailure := make(chan struct{})
		s.cfg.StartTor = func(ctx context.Context, _ string, _ chain.Dialer, _ bool, _ func(int, string)) (TorClient, error) {
			starts++
			if starts == 2 {
				select {
				case <-allowSecondFailure:
				case <-ctx.Done():
				}
			}
			return nil, errors.New("offline")
		}
		s.Start(t.Context())
		defer s.Stop()
		synctest.Wait()
		s.Retry()
		s.Retry()
		close(allowSecondFailure)
		synctest.Wait()
		if starts != 2 {
			t.Fatal("duplicate click skipped the next backoff", starts)
		}
	})
}

func TestSessionCanceledProbeDoesNotReportDegraded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newTestSession(t, "cancel-probe", []HopConfig{proxyHopConfig(t, "exit", "exit", "127.0.0.1:1", "", "")}, nil,
			func(ctx context.Context, _ HopConfig, _ chain.Dialer) error {
				<-ctx.Done()
				return ctx.Err()
			})
		degraded := false
		s.cfg.OnStatus = func(st Status) {
			if st.State == string(StateDegraded) {
				degraded = true
			}
		}
		s.Start(t.Context())
		synctest.Wait()
		s.Stop()
		if degraded {
			t.Fatal("canceled probe produced a false degradation")
		}
	})
}
