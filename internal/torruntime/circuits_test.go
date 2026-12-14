package torruntime

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCircuitsFromControlConnection(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	commands := make(chan []string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			commands <- nil
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		var got []string
		replies := []string{
			"250-PROTOCOLINFO 1\r\n250-AUTH METHODS=NULL\r\n250 OK\r\n",
			"250 OK\r\n",
			"250+circuit-status=\r\n42 BUILT $AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA~Entry,$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=Exit PURPOSE=GENERAL\r\n43 LAUNCHED PURPOSE=GENERAL\r\n.\r\n250 OK\r\n",
		}
		for _, reply := range replies {
			line, err := reader.ReadString('\n')
			if err != nil {
				commands <- got
				return
			}
			got = append(got, strings.TrimSpace(line))
			if _, err := fmt.Fprint(conn, reply); err != nil {
				commands <- got
				return
			}
		}
		commands <- got
	}()
	client := &Client{controlAddr: listener.Addr().String(), done: make(chan struct{})}
	circuits, err := client.Circuits()
	if err != nil {
		t.Fatal(err)
	}
	expected := []Circuit{
		{ID: "42", Status: "BUILT", Nodes: []CircuitNode{
			{Fingerprint: strings.Repeat("A", 40), Name: "Entry"},
			{Fingerprint: strings.Repeat("B", 40), Name: "Exit"},
		}},
		{ID: "43", Status: "LAUNCHED", Nodes: []CircuitNode{}},
	}
	if !reflect.DeepEqual(circuits, expected) {
		t.Fatalf("circuits = %#v", circuits)
	}
	if got := <-commands; !reflect.DeepEqual(got, []string{"PROTOCOLINFO", "AUTHENTICATE", "GETINFO circuit-status"}) {
		t.Fatalf("commands = %q", got)
	}
	close(client.done)
	if _, err := client.Circuits(); err == nil {
		t.Fatal("closed client returned circuits")
	}
}

// Opt-in test against the bundled Tor control port without external traffic.
func TestCircuitsFromRealControlPort(t *testing.T) {
	directory := os.Getenv("SHANSHUI_TEST_TOR_DIR")
	if directory == "" {
		t.Skip("official Tor bundle not configured")
	}
	stateRoot := os.Getenv("SHANSHUI_TEST_TOR_STATE")
	if stateRoot == "" {
		t.Skip("Tor test state directory not configured")
	}
	state, err := os.MkdirTemp(stateRoot, "tor-control-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	torrc := filepath.Join(state, "torrc")
	if err := os.WriteFile(torrc, nil, 0600); err != nil {
		t.Fatal(err)
	}
	controlFile := filepath.Join(state, "control-port")
	cmd := exec.Command(filepath.Join(directory, "tor", "tor.exe"), "-f", torrc,
		"--DataDirectory", state, "--SocksPort", "0", "--ControlPort", "auto",
		"--ControlPortWriteToFile", controlFile, "--CookieAuthentication", "1", "--DisableNetwork", "1")
	logFile, err := os.Create(filepath.Join(state, "tor.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	deadline := time.Now().Add(15 * time.Second)
	var addr string
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(controlFile)
		addr, _ = strings.CutPrefix(strings.TrimSpace(string(raw)), "PORT=")
		if loopbackAddress(addr) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !loopbackAddress(addr) {
		raw, _ := os.ReadFile(logFile.Name())
		t.Fatalf("Tor control port did not start: %s", raw)
	}
	client := &Client{controlAddr: addr, done: make(chan struct{})}
	circuits, err := client.Circuits()
	if err != nil || len(circuits) != 0 {
		t.Fatalf("offline Tor circuits = %+v, error = %v", circuits, err)
	}
}
