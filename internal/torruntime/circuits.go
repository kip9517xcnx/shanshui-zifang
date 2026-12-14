package torruntime

import (
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"time"

	"github.com/cretz/bine/control"
)

type CircuitNode struct {
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name,omitempty"`
}

type Circuit struct {
	ID     string        `json:"id"`
	Status string        `json:"status"`
	Nodes  []CircuitNode `json:"nodes"`
}

// Circuits reads a snapshot using a separate control connection so an
// inspection cannot interfere with the session's owner connection.
func (c *Client) Circuits() ([]Circuit, error) {
	select {
	case <-c.done:
		return nil, fmt.Errorf("Tor 连接已关闭")
	default:
	}
	conn, err := net.DialTimeout("tcp", c.controlAddr, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("读取 Tor 线路失败：%w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	controller := control.NewConn(textproto.NewConn(conn))
	if err := controller.Authenticate(""); err != nil {
		return nil, fmt.Errorf("读取 Tor 线路失败：%w", err)
	}
	info, err := controller.GetInfo("circuit-status")
	if err != nil {
		return nil, fmt.Errorf("读取 Tor 线路失败：%w", err)
	}
	for _, entry := range info {
		if entry.Key == "circuit-status" {
			return parseCircuits(entry.Val), nil
		}
	}
	return []Circuit{}, nil
}

func parseCircuits(value string) []Circuit {
	circuits := make([]Circuit, 0)
	for _, line := range strings.Split(value, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		circuit := Circuit{ID: fields[0], Status: fields[1], Nodes: []CircuitNode{}}
		for _, field := range fields[2:] {
			if strings.HasPrefix(field, "$") {
				for _, relay := range strings.Split(field, ",") {
					relay = strings.TrimPrefix(relay, "$")
					fingerprint, name, found := strings.Cut(relay, "~")
					if !found {
						fingerprint, name, _ = strings.Cut(relay, "=")
					}
					circuit.Nodes = append(circuit.Nodes, CircuitNode{Fingerprint: fingerprint, Name: name})
				}
			}
		}
		circuits = append(circuits, circuit)
	}
	return circuits
}
