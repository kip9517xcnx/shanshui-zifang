package servermetrics

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

//go:embed linux.sh
var linuxScript string

var ErrInProgress = errors.New("上一轮采样尚未结束")

// The transport belongs to the route. Only the monitoring channel may be closed.
type Collector struct {
	slots    chan struct{}
	inFlight sync.Map // One pending channel open per transport, even if the peer stops answering.
}

func NewCollector() *Collector { return &Collector{slots: make(chan struct{}, 3)} }

func (c *Collector) Read(ctx context.Context, client *ssh.Client) (Sample, error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return Sample{}, ctx.Err()
	}
	defer func() { <-c.slots }()
	if _, busy := c.inFlight.LoadOrStore(client, struct{}{}); busy {
		return Sample{}, ErrInProgress
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	type result struct {
		sample Sample
		err    error
	}
	done := make(chan result, 1)
	go func() {
		session, err := client.NewSession()
		var s Sample
		if err == nil {
			s, err = readChannel(ctx, session)
		}
		c.inFlight.Delete(client)
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		return r.sample, r.err
	case <-ctx.Done():
		return Sample{}, ctx.Err()
	}
}

func readChannel(ctx context.Context, session *ssh.Session) (Sample, error) {
	defer session.Close()
	if err := ctx.Err(); err != nil {
		return Sample{}, err
	}
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	// Normalise local Windows checkouts before passing POSIX text to sh.
	session.Stdin = strings.NewReader(strings.ReplaceAll(linuxScript, "\r\n", "\n"))
	out, err := session.StdoutPipe()
	if err != nil {
		return Sample{}, err
	}
	if err = session.Start("sh -s"); err != nil {
		return Sample{}, err
	}
	const limit = 128 << 10
	body, err := io.ReadAll(io.LimitReader(out, limit+1))
	if err != nil {
		return Sample{}, err
	}
	if len(body) > limit {
		return Sample{}, errors.New("采样结果过长")
	}
	// Partial results are still useful when the remote login cannot read a counter.
	waitErr := session.Wait()
	s, err := parse(string(body))
	if err != nil && waitErr != nil {
		return Sample{}, waitErr
	}
	return s, err
}
