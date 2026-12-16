package desktop

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"
)

const terminalWindowPrefix = "ssh-terminal:"

// Frames carry a one-byte kind followed by raw terminal bytes, a UTF-8 status,
// or a pair of big-endian uint16 values for columns and rows.
const (
	terminalInput byte = iota
	terminalResize
	terminalOutput
	terminalStatus
	terminalReady
	terminalIdentity
	terminalEnded
	terminalFailure
)

type terminalStream interface {
	Context() context.Context
	Send([]byte) error
	Receive() ([]byte, error)
}

func (d *desktopApp) registerTerminal(app *application.App) {
	app.Event.On("terminal:open", d.onTerminalOpen)
	app.HandleStream("ssh-terminal", d.runTerminal)
}

func (d *desktopApp) onTerminalOpen(event *application.CustomEvent) {
	if event.Sender != d.mainWindow.Name() {
		return
	}
	data, _ := eventMap(event.Data)
	requestID := stringValue(data["requestId"])
	if d.portableLocked || d.routeManager == nil {
		d.emitRuntimeError("terminal:open-error", requestID, "请先解锁配置")
		return
	}
	server, ok := d.findServer(stringValue(data["id"]))
	if !ok {
		d.emitRuntimeError("terminal:open-error", requestID, "服务器不存在")
		return
	}
	name := server.Name
	if name == "" {
		name = server.Host
	}
	d.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:  newRuntimeID(terminalWindowPrefix) + ":" + server.ID,
		Title: name + " · SSH 终端",
		URL:   "/#ssh-terminal",
		Width: 900, Height: 540,
		MinWidth: 480, MinHeight: 300,
		Frameless:                  true,
		BackgroundColour:           application.NewRGB(0, 0, 0),
		DefaultContextMenuDisabled: true,
		Windows:                    application.WindowsWindow{NonClientRegionSupport: true},
	})
	d.app.Event.Emit("terminal:opened", map[string]any{"requestId": requestID})
}

func (d *desktopApp) runTerminal(stream *application.StreamConn) {
	window := stream.Window()
	if window == nil || !strings.HasPrefix(window.Name(), terminalWindowPrefix) {
		return
	}
	_, serverID, _ := strings.Cut(strings.TrimPrefix(window.Name(), terminalWindowPrefix), ":")
	server, ok := d.findServer(serverID)
	if !ok {
		_ = stream.Send(append([]byte{terminalFailure}, "服务器不存在"...))
		return
	}
	name := server.Name
	if name == "" {
		name = server.Host
	}
	host := server.Host
	if server.Port != 22 {
		host = net.JoinHostPort(host, strconv.Itoa(server.Port))
	}
	identity, _ := json.Marshal(map[string]string{"name": name, "address": server.User + "@" + host})
	if err := stream.Send(append([]byte{terminalIdentity}, identity...)); err != nil {
		return
	}
	size, err := stream.Receive()
	if err != nil {
		return
	}
	rows, cols, ok := terminalDimensions(size)
	if !ok {
		return
	}
	if err := d.serveTerminal(stream, window, serverID, rows, cols); err != nil && stream.Context().Err() == nil {
		_ = stream.Send(append([]byte{terminalFailure}, err.Error()...))
	}
}

func (d *desktopApp) serveTerminal(stream terminalStream, window application.Window, serverID string, rows, cols int) error {
	manager := d.routeManager
	if manager == nil || d.portableLocked {
		return errors.New("请先解锁配置")
	}
	ctx := stream.Context()
	key := newRuntimeID(terminalWindowPrefix) + ":" + serverID
	changed := make(chan struct{}, 1)
	session, err := manager.AcquireServer(key, serverID, func(route.Status) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return err
	}
	// Closing the window also interrupts SSH channel or PTY setup in progress.
	release := sync.OnceFunc(func() { manager.Release(key) })
	stopRelease := context.AfterFunc(ctx, release)
	defer func() {
		stopRelease()
		release()
	}()

	prompted, err := d.waitTerminalRoute(stream, session, changed)
	if err != nil {
		return err
	}
	shell, err := session.OpenSSHSession()
	if err != nil {
		return fmt.Errorf("打开 SSH 会话失败：%w", err)
	}
	defer shell.Close()
	stdin, err := shell.StdinPipe()
	if err != nil {
		return err
	}
	ready := make(chan struct{})
	allowOutput := sync.OnceFunc(func() { close(ready) })
	defer allowOutput()
	output := terminalWriter{stream: stream, ready: ready}
	shell.Stdout, shell.Stderr = output, output
	if err := shell.RequestPty("xterm-256color", rows, cols, nil); err != nil {
		return fmt.Errorf("远端终端分配失败：%w", err)
	}
	if err := shell.Shell(); err != nil {
		return fmt.Errorf("启动远端命令行失败：%w", err)
	}
	// Announce readiness before forwarding the shell's first bytes.
	err = stream.Send([]byte{terminalReady})
	allowOutput()
	if err != nil {
		return err
	}
	if prompted && d.mainWindow != nil && d.mainWindow.IsFocused() {
		window.Focus()
	}
	go receiveTerminalInput(stream, shell, stdin)
	if err := shell.Wait(); err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			return stream.Send(append([]byte{terminalEnded}, fmt.Sprintf("会话已结束（退出码 %d）", exit.ExitStatus())...))
		}
		return errors.New("SSH 会话已断开")
	}
	return stream.Send(append([]byte{terminalEnded}, "会话已结束"...))
}

func (d *desktopApp) waitTerminalRoute(stream terminalStream, session *route.Session, changed <-chan struct{}) (bool, error) {
	var pendingKey string
	var retryMessage string
	ctx := stream.Context()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		status := session.Status()
		switch route.SessionState(status.State) {
		case route.StateReady:
			return pendingKey != "", nil
		case route.StateWaitingHostKey:
			if status.Error != pendingKey {
				pendingKey = status.Error
				d.broadcastHostKeyPending()
				d.showMain()
				if err := stream.Send(append([]byte{terminalStatus}, "请在主窗口确认主机指纹"...)); err != nil {
					return false, err
				}
			}
		case route.StateRetrying:
			message := fmt.Sprintf("连接暂未就绪，等待第 %d 次自动重试（%s）", status.RetryCount, status.Error)
			if message != retryMessage {
				if err := stream.Send(append([]byte{terminalStatus}, message...)); err != nil {
					return false, err
				}
				retryMessage = message
			}
		case route.StateConnecting:
			if retryMessage != "" {
				if err := stream.Send(append([]byte{terminalStatus}, "正在重新连接 SSH…"...)); err != nil {
					return false, err
				}
				retryMessage = ""
			}
		case route.StateFailed, route.StateStopped:
			if pendingKey != "" && status.Error == pendingKey {
				return false, errors.New("主机指纹未获确认")
			}
			if status.Error != "" {
				return false, fmt.Errorf("连接失败：%s", status.Error)
			}
			return false, errors.New("SSH 连接已停止")
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-changed:
		}
	}
}

func terminalDimensions(frame []byte) (rows, cols int, ok bool) {
	if len(frame) != 5 || frame[0] != terminalResize {
		return 0, 0, false
	}
	cols = int(binary.BigEndian.Uint16(frame[1:3]))
	rows = int(binary.BigEndian.Uint16(frame[3:5]))
	return rows, cols, rows > 0 && cols > 0
}

func receiveTerminalInput(stream terminalStream, shell *ssh.Session, stdin io.Writer) {
	for {
		frame, err := stream.Receive()
		if err != nil {
			return
		}
		if len(frame) == 0 {
			continue
		}
		switch frame[0] {
		case terminalInput:
			if _, err := stdin.Write(frame[1:]); err != nil {
				return
			}
		case terminalResize:
			if rows, cols, ok := terminalDimensions(frame); ok {
				_ = shell.WindowChange(rows, cols)
			}
		}
	}
}

type terminalWriter struct {
	stream terminalStream
	ready  <-chan struct{}
}

func (w terminalWriter) Write(data []byte) (int, error) {
	<-w.ready
	if err := w.stream.Send(append([]byte{terminalOutput}, data...)); err != nil {
		return 0, err
	}
	return len(data), nil
}
