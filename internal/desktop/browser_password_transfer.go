package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpasswords"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/passwordcsv"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

type transferLoginView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Duplicate bool   `json:"duplicate,omitempty"`
}

func (d *desktopApp) handleBrowserPasswordTransfer(conn *application.StreamConn) {
	defer conn.Close()
	w := conn.Window()
	store := d.unlockedManagementStore(w)
	var open struct{ BrowserID, Mode string }
	if store == nil || conn.ReceiveJSON(&open) != nil {
		return
	}
	current := func() error {
		if err := conn.Context().Err(); err != nil {
			return err
		}
		_, active, err := d.passwordProfile(w, open.BrowserID)
		if err != nil {
			return err
		}
		if active != store {
			return errors.New("浏览器资料已切换，请重新打开")
		}
		return nil
	}
	err := current()
	if err == nil {
		switch open.Mode {
		case "import":
			err = d.importBrowserPasswords(conn, open.BrowserID, current)
		case "export":
			err = d.exportBrowserPasswords(conn, open.BrowserID, current)
		default:
			err = errors.New("无效的密码文件操作")
		}
	}
	if err != nil && conn.Context().Err() == nil {
		_ = conn.SendJSON(map[string]any{"error": err.Error(), "closed": true})
	}
}

func (d *desktopApp) transferPasswordViews(w application.Window, browserID string) (string, string, []BrowserPasswordView, error) {
	dir, store, err := d.passwordProfile(w, browserID)
	if err != nil {
		return "", "", nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", "", nil, err
	}
	runtimeDir := mullvadruntime.Directory(filepath.Dir(exe))
	views, err := browserPasswordViews(browserID, dir, runtimeDir, store.Sites())
	return dir, runtimeDir, views, err
}

func (d *desktopApp) passwordImportHost(browserID string) (*browserclient.Host, error) {
	d.browserMu.Lock()
	defer d.browserMu.Unlock()
	key, open := d.browserTunnelHost[browserID]
	slot := d.browserHosts[key]
	if !open || slot == nil || slot.browserID != browserID || slot.host == nil || !slot.host.Alive() {
		return nil, errors.New("请先在所选浏览器中打开一个保留登录状态的站点，再导入密码")
	}
	return slot.host, nil
}

func passwordImportPreview(entries []passwordcsv.Entry, existing []BrowserPasswordView) []transferLoginView {
	type identity struct{ origin, username string }
	seen := make(map[identity]bool, len(existing))
	for _, e := range existing {
		seen[identity{passwordcsv.Origin(e.Origin), e.Username}] = true
	}
	views := make([]transferLoginView, 0, len(entries))
	for i, e := range entries {
		key := identity{e.URL, e.Username}
		views = append(views, transferLoginView{ID: strconv.Itoa(i + 1), Name: e.Username, URL: e.URL, Duplicate: seen[key]})
		seen[key] = true
	}
	return views
}

func (d *desktopApp) importBrowserPasswords(conn *application.StreamConn, browserID string, current func() error) error {
	w := conn.Window()
	if err := awaitPasswordImportTarget(conn, current, func() error {
		host, err := d.passwordImportHost(browserID)
		if err != nil {
			return err
		}
		ready, err := host.PasswordImportReady(browserID)
		if err != nil {
			return errors.New("无法检查目标浏览器，请确认浏览器已打开后重试")
		}
		if !ready {
			return errors.New("请在所选浏览器中打开一个保留登录的站点，再点「重新检查」")
		}
		return nil
	}); err != nil {
		return err
	}
	path, err := d.app.Dialog.OpenFile().AttachToWindow(w).SetTitle("选择浏览器密码 CSV").AddFilter("密码 CSV", "*.csv").PromptForSingleSelection()
	if filePickerCancelled(path, err) {
		return conn.SendJSON(map[string]bool{"cancelled": true})
	}
	if err != nil {
		return err
	}
	if err = current(); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("无法打开所选密码 CSV")
	}
	entries, err := passwordcsv.Read(f)
	f.Close()
	if err != nil {
		return err
	}
	defer clear(entries)
	_, _, existing, err := d.transferPasswordViews(w, browserID)
	if err != nil {
		return err
	}
	return runPasswordImport(conn, entries, existing, current, func(e passwordcsv.Entry) (bool, error) {
		host, err := d.passwordImportHost(browserID)
		if err != nil {
			return false, err
		}
		return host.ImportPassword(browserID, e.URL, e.Username, e.Password)
	})
}

func awaitPasswordImportTarget(conn passwordTransferFrames, current, ready func() error) error {
	for {
		if err := current(); err != nil {
			return err
		}
		err := ready()
		if currentErr := current(); currentErr != nil {
			return currentErr
		}
		if err == nil {
			return conn.SendJSON(map[string]any{"choosing": true})
		}
		if err := conn.SendJSON(map[string]any{"waiting": err.Error()}); err != nil {
			return err
		}
		var action struct{ Action string }
		if err := conn.ReceiveJSON(&action); err != nil {
			return err
		}
		if action.Action != "check" {
			return errors.New("请先检查目标浏览器")
		}
	}
}

func runPasswordImport(conn passwordTransferFrames, entries []passwordcsv.Entry, existing []BrowserPasswordView, current func() error, write func(passwordcsv.Entry) (bool, error)) error {
	views := passwordImportPreview(entries, existing)
	if err := current(); err != nil {
		return err
	}
	if err := conn.SendJSON(map[string]any{"entries": views}); err != nil {
		return err
	}
	// Only acknowledged rows count. An interrupted import can retry the remainder.
	processed := make([]bool, len(entries))
	var imported, skipped int
	for {
		var action struct {
			Action string
			IDs    []string
		}
		if conn.ReceiveJSON(&action) != nil {
			return nil
		}
		if err := current(); err != nil {
			return err
		}
		if action.Action != "import" || len(action.IDs) == 0 {
			return errors.New("请选择要导入的账号")
		}
		indices := make([]int, 0, len(action.IDs))
		for _, id := range action.IDs {
			n, parseErr := strconv.Atoi(id)
			if parseErr != nil || n < 1 || n > len(views) || views[n-1].ID != id {
				return errors.New("选择已失效，请重新打开文件")
			}
			indices = append(indices, n-1)
		}
		var importErr error
		completed := make(map[string]string)
		for _, i := range indices {
			if processed[i] {
				continue
			}
			if err := current(); err != nil {
				return err
			}
			var added bool
			if !views[i].Duplicate {
				var writeErr error
				added, writeErr = write(entries[i])
				if writeErr != nil {
					importErr = fmt.Errorf("第 %d 条未确认保存：%w", i+1, writeErr)
					break
				}
			}
			processed[i] = true
			entries[i] = passwordcsv.Entry{}
			if added {
				imported++
				completed[views[i].ID] = "imported"
			} else {
				skipped++
				completed[views[i].ID] = "skipped"
			}
		}
		reply := map[string]any{"imported": imported, "skipped": skipped}
		if importErr == nil {
			reply["done"] = true
			return conn.SendJSON(reply)
		}
		reply["error"] = importErr.Error()
		reply["completed"] = completed
		if err := conn.SendJSON(reply); err != nil {
			return err
		}
	}
}

func (d *desktopApp) exportBrowserPasswords(conn *application.StreamConn, browserID string, current func() error) error {
	w := conn.Window()
	dir, runtimeDir, records, err := d.transferPasswordViews(w, browserID)
	if err != nil {
		return err
	}
	views := make([]transferLoginView, 0, len(records))
	for _, record := range records {
		views = append(views, transferLoginView{ID: record.ID, Name: record.Username, URL: record.Origin})
	}
	return runPasswordExport(conn, views, d.secretLedger, current,
		func(entry transferLoginView) bool { return d.confirmPasswordCSVEntry(w, entry) },
		func(id string) (string, error) { return browserpasswords.RevealMullvad(dir, runtimeDir, id) },
		func() (string, error) {
			return d.app.Dialog.SaveFile().AttachToWindow(w).SetFilename("passwords.csv").AddFilter("密码 CSV", "*.csv").PromptForSingleSelection()
		},
	)
}

type passwordTransferFrames interface {
	SendJSON(any) error
	ReceiveJSON(any) error
}

// Keep one draft per open management dialog. Only its native, per-entry
// approval can add a secret; a native save dialog chooses the file to publish.
func runPasswordExport(conn passwordTransferFrames, views []transferLoginView, ledger string, current func() error, confirm func(transferLoginView) bool, readOne func(string) (string, error), chooseFile func() (string, error)) error {
	if err := conn.SendJSON(map[string]any{"entries": views}); err != nil {
		return err
	}
	draft := make(map[string]passwordcsv.Entry)
	defer clear(draft)
	for {
		var action struct{ Action, ID string }
		if conn.ReceiveJSON(&action) != nil {
			return nil
		}
		if err := current(); err != nil {
			return err
		}
		var reply map[string]any
		switch action.Action {
		case "add":
			var entry *transferLoginView
			for i := range views {
				if views[i].ID == action.ID {
					entry = &views[i]
					break
				}
			}
			if entry == nil {
				return errors.New("账号列表已失效，请重新打开")
			}
			reply = map[string]any{"added": entry.ID}
			if _, ok := draft[entry.ID]; ok {
				break
			}
			if !confirm(*entry) {
				reply = map[string]any{"addCancelled": entry.ID}
				break
			}
			if err := current(); err != nil {
				return err
			}
			value, readErr := readOne(entry.ID)
			if readErr != nil {
				reply = map[string]any{"error": readErr.Error()}
				break
			}
			if err := current(); err != nil {
				return err
			}
			draft[entry.ID] = passwordcsv.Entry{URL: entry.URL, Username: entry.Name, Password: value}
		case "remove":
			delete(draft, action.ID)
			reply = map[string]any{"removed": action.ID}
		case "save":
			if len(draft) == 0 {
				reply = map[string]any{"error": "请先选择要导出的账号"}
				break
			}
			filename, saveErr := chooseFile()
			if filePickerCancelled(filename, saveErr) {
				reply = map[string]any{"cancelled": true}
				break
			}
			if saveErr != nil {
				reply = map[string]any{"error": "无法选择导出位置"}
				break
			}
			if err := current(); err != nil {
				return err
			}
			var out bytes.Buffer
			ordered := make([]passwordcsv.Entry, 0, len(draft))
			for _, v := range views {
				if e, ok := draft[v.ID]; ok {
					ordered = append(ordered, e)
				}
			}
			saveErr = passwordcsv.Write(&out, ordered)
			clear(ordered)
			if saveErr == nil {
				saveErr = atomicfile.WriteSecret(filename, out.Bytes(), ledger)
			}
			clear(out.Bytes())
			if saveErr != nil {
				reply = map[string]any{"error": "密码 CSV 写入失败，请检查目标位置"}
				break
			}
			return conn.SendJSON(map[string]any{"done": true, "exported": len(draft)})
		default:
			return errors.New("未知的密码导出操作")
		}
		if err := conn.SendJSON(reply); err != nil {
			return err
		}
	}
}

func (d *desktopApp) confirmPasswordCSVEntry(w application.Window, entry transferLoginView) bool {
	message, err := windows.UTF16PtrFromString(fmt.Sprintf("将以下账号的密码加入本次明文 CSV 导出？\n\n网站：%s\n账号：%s", entry.URL, entry.Name))
	if err != nil {
		return false
	}
	title, _ := windows.UTF16PtrFromString("确认导出所选密码")
	return application.InvokeSyncWithResult(func() bool {
		parent := windows.HWND(uintptr(w.NativeWindow()))
		return confirmPasswordExport(parent, message, title)
	})
}

func confirmPasswordExport(parent windows.HWND, message, title *uint16) bool {
	if parent == 0 {
		return false
	}
	result, err := windows.MessageBox(parent, message, title, windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONQUESTION)
	const idYes = 6 // Win32 IDYES
	return err == nil && result == idYes
}
