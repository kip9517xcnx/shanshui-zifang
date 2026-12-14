package mullvad

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// driver carries privileged browser-management commands. A single reader
// routes responses by ID so native window callbacks can reenter the UI thread.
type driver struct {
	conn     net.Conn
	reader   *bufio.Reader
	sequence atomic.Uint64
	mu       sync.Mutex
	pending  map[uint64]chan driverReply
	done     chan struct{}
}

type driverReply struct {
	problem json.RawMessage
	value   json.RawMessage
}

func connectDriver(ctx context.Context, address string) (*driver, error) {
	for {
		conn, err := (&net.Dialer{Timeout: 200 * time.Millisecond}).DialContext(ctx, "tcp", address)
		if err == nil {
			d := &driver{conn: conn, reader: bufio.NewReader(conn), pending: map[uint64]chan driverReply{}, done: make(chan struct{})}
			deadline, _ := ctx.Deadline()
			_ = conn.SetDeadline(deadline)
			var hello struct {
				Protocol int `json:"marionetteProtocol"`
			}
			err = d.read(&hello)
			if err != nil || hello.Protocol != 3 {
				conn.Close()
				if err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("不支持的 Mullvad 控制协议 %d", hello.Protocol)
			}
			_ = conn.SetDeadline(time.Time{})
			go d.receive()
			return d, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (d *driver) read(result any) error {
	prefix, err := d.reader.ReadString(':')
	if err != nil {
		return err
	}
	size, err := strconv.Atoi(prefix[:len(prefix)-1])
	if err != nil || size < 0 || size > 16<<20 {
		return fmt.Errorf("Mullvad 控制回复长度无效")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(d.reader, data); err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

func (d *driver) receive() {
	defer close(d.done)
	for {
		var message []json.RawMessage
		if err := d.read(&message); err != nil {
			return
		}
		if len(message) != 4 {
			return
		}
		var id uint64
		if json.Unmarshal(message[1], &id) != nil {
			return
		}
		d.mu.Lock()
		if reply := d.pending[id]; reply != nil {
			reply <- driverReply{problem: message[2], value: message[3]}
		}
		d.mu.Unlock()
	}
}

func (d *driver) call(ctx context.Context, method string, params any, result any, pump func()) error {
	id := d.sequence.Add(1)
	reply := make(chan driverReply, 1)
	d.mu.Lock()
	d.pending[id] = reply
	d.mu.Unlock()
	defer func() { d.mu.Lock(); delete(d.pending, id); d.mu.Unlock() }()
	payload, err := json.Marshal([]any{0, id, method, params})
	if err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	_ = d.conn.SetWriteDeadline(deadline)
	if _, err := fmt.Fprintf(d.conn, "%d:%s", len(payload), payload); err != nil {
		return err
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case message := <-reply:
			if string(message.problem) != "null" {
				var problem struct {
					Error   string `json:"error"`
					Message string `json:"message"`
				}
				_ = json.Unmarshal(message.problem, &problem)
				return fmt.Errorf("%s: %s (%s)", method, problem.Message, problem.Error)
			}
			if result != nil {
				return json.Unmarshal(message.value, result)
			}
			return nil
		case <-ticker.C:
			if pump != nil {
				pump()
			}
		case <-d.done:
			return fmt.Errorf("Mullvad 原生控制连接已结束")
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", method, ctx.Err())
		}
	}
}

func (s *Session) Chrome(ctx context.Context, script string, args []any, result any) error {
	var reply struct {
		Value json.RawMessage `json:"value"`
	}
	if args == nil {
		args = []any{}
	}
	if err := s.driver.call(ctx, "WebDriver:ExecuteScript", map[string]any{"script": script, "args": args, "newSandbox": true, "sandbox": "shanshui"}, &reply, s.pump); err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply.Value, result)
}
