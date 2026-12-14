package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshkeys"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type localKeyView struct {
	sshkeys.Entry
	Name        string   `json:"name"`
	Unavailable bool     `json:"unavailable,omitempty"`
	Servers     []string `json:"servers,omitempty"`
}

type keyCatalog struct {
	names      map[string]string
	references map[string][]string
}

func newKeyCatalog(names map[string]string, servers []route.Server) keyCatalog {
	c := keyCatalog{names: map[string]string{}, references: map[string][]string{}}
	for path, name := range names {
		c.names[sshkeys.PathID(path)] = name
	}
	for _, server := range servers {
		if server.AuthType == route.AuthKey && server.KeyPath != "" {
			id := sshkeys.PathID(server.KeyPath)
			c.references[id] = append(c.references[id], server.Name)
		}
	}
	return c
}
func (c keyCatalog) view(e sshkeys.Entry) localKeyView {
	id := sshkeys.PathID(e.Path)
	name := c.names[id]
	if name == "" {
		name = filepath.Base(e.Path)
	}
	return localKeyView{Entry: e, Name: name, Servers: c.references[id], Unavailable: e.File == ""}
}

type keyRequest struct{ Action, Path, Directory, Filename, Name, Passphrase string }
type keyReply struct {
	Home      string        `json:"home,omitempty"`
	Directory string        `json:"directory,omitempty"`
	Entry     *localKeyView `json:"entry,omitempty"`
	Error     string        `json:"error,omitempty"`
	Warning   string        `json:"warning,omitempty"`
	Done      bool          `json:"done,omitempty"`
}

// Each scan or action has its own, management-window-only stream. Closing a
// long scan never delays the file picker or sends a passphrase to other windows.
func (d *desktopApp) handleSSHKeys(conn *application.StreamConn) {
	defer conn.Close()
	w := conn.Window()
	store := d.unlockedManagementStore(w)
	if store == nil {
		_ = conn.SendJSON(keyReply{Done: true, Error: "请在已解锁的主窗口管理本机密钥"})
		return
	}
	frame, err := conn.Receive()
	if err != nil {
		return
	}
	var req keyRequest
	err = json.Unmarshal(frame, &req)
	clear(frame)
	if err != nil {
		return
	}
	home, err := os.UserHomeDir()
	var result keyReply
	if err == nil {
		result, err = d.localKeyAction(conn, w, store, home, req)
	}
	if err != nil {
		result.Error = err.Error()
	}
	result.Done = true
	_ = conn.SendJSON(result)
}
func (d *desktopApp) localKeyAction(conn *application.StreamConn, w application.Window, store *profile.Store, home string, req keyRequest) (keyReply, error) {
	ctx := conn.Context()
	var result keyReply
	names := store.SSHKeyNames()
	catalog := newKeyCatalog(names, store.Servers())
	current := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.unlockedManagementStore(w) != store {
			return errors.New("密钥管理会话已结束，请重新打开")
		}
		return nil
	}
	if err := current(); err != nil {
		return result, err
	}
	if req.Action == "list" {
		if err := conn.SendJSON(keyReply{Home: home}); err != nil {
			return result, err
		}
		err := listLocalKeys(ctx, home, names, func(e sshkeys.Entry) error {
			if err := current(); err != nil {
				return err
			}
			v := catalog.view(e)
			return conn.SendJSON(keyReply{Entry: &v})
		})
		return result, err
	}
	if req.Action == "directory" || req.Action == "add" {
		dialog := d.app.Dialog.OpenFile().AttachToWindow(w).SetDirectory(home)
		if req.Action == "directory" {
			dialog.CanChooseDirectories(true).CanChooseFiles(false).SetTitle("选择密钥保存目录")
		} else {
			dialog.CanChooseFiles(true).SetTitle("添加已有 SSH 密钥")
		}
		selected, err := dialog.PromptForSingleSelection()
		if err != nil && err.Error() == "cancelled by user" {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		if selected == "" || selected == "." {
			return result, nil
		}
		if err = current(); err != nil {
			return result, err
		}
		if req.Action == "directory" {
			result.Directory = selected
			return result, nil
		}
		req.Path = selected
	}
	var e sshkeys.Entry
	var err error
	switch req.Action {
	case "add", "rename":
		if req.Action == "rename" {
			e, err = sshkeys.Lookup(req.Path)
		} else {
			e, err = sshkeys.Inspect(req.Path)
		}
		if err != nil {
			if _, known := catalog.names[sshkeys.PathID(req.Path)]; req.Action != "rename" || !known {
				return result, err
			}
			e = sshkeys.Entry{Path: req.Path}
		}
		if req.Action == "add" {
			req.Name = catalog.names[sshkeys.PathID(e.Path)]
		}
	case "generate":
		pass := []byte(req.Passphrase)
		defer clear(pass)
		e, err = sshkeys.Generate(req.Directory, req.Filename, pass, d.secretLedger)
		if err != nil {
			return result, err
		}
	default:
		return result, errors.New("未知的密钥操作")
	}
	if err = current(); err != nil {
		return result, err
	}
	name := strings.TrimSpace(req.Name)
	if err = store.SetSSHKeyName(e.Path, name); err != nil {
		if req.Action != "generate" {
			return result, err
		}
		result.Warning = "密钥已生成，但登记失败。请用「添加已有」重新选择该文件。"
	} else {
		catalog.names[sshkeys.PathID(e.Path)] = name
	}
	v := catalog.view(e)
	result.Entry = &v
	return result, nil
}

func listLocalKeys(ctx context.Context, home string, names map[string]string, send func(sshkeys.Entry) error) error {
	seen := map[string]bool{}
	emit := func(e sshkeys.Entry) error {
		id := sshkeys.PathID(e.Path)
		if seen[id] {
			return nil
		}
		seen[id] = true
		return send(e)
	}
	for path := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		e, err := sshkeys.Lookup(path)
		if err != nil {
			e = sshkeys.Entry{Path: path}
		}
		if err = emit(e); err != nil {
			return err
		}
	}
	return sshkeys.Scan(ctx, home, emit)
}
