package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type ProfileBackupView struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Portable bool   `json:"portable,omitempty"`
}

type RestoreProfileRequest struct {
	Name      string `json:"name"`
	RequestID string `json:"requestId,omitempty"`
}

func profileBackupName(base, name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && strings.HasPrefix(name, base+".pre-") && strings.HasSuffix(name, ".bak")
}

func (d *desktopApp) profileBackupViews() []ProfileBackupView {
	if d == nil || d.portablePath == "" {
		return nil
	}
	dir, base := filepath.Split(d.portablePath)
	entries, _ := os.ReadDir(dir)
	var out []ProfileBackupView
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !profileBackupName(base, entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		portable, err := profile.IsPortableFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		out = append(out, ProfileBackupView{Name: entry.Name(), Size: info.Size(), Modified: info.ModTime().Format(time.DateTime), Portable: portable})
	}
	return out
}

func (d *desktopApp) onProfileBackupsRequest(_ *application.CustomEvent) {
	if d.app == nil {
		return
	}
	d.app.Event.Emit("profile:backups", d.profileBackupViews())
}

func parseRestoreProfileRequest(data any) (RestoreProfileRequest, bool) {
	if req, ok := data.(RestoreProfileRequest); ok {
		return req, true
	}
	m, ok := data.(map[string]any)
	if !ok {
		return RestoreProfileRequest{}, false
	}
	return RestoreProfileRequest{Name: stringValue(m["name"]), RequestID: stringValue(m["requestId"])}, true
}

func (d *desktopApp) onProfileRestore(event *application.CustomEvent) {
	req, ok := parseRestoreProfileRequest(event.Data)
	if !ok || req.Name == "" {
		d.emitProfileRestoreError("", "缺少备份文件")
		return
	}
	if err := d.stageProfileBackup(req.Name, ""); err != nil {
		d.emitProfileRestoreError(req.RequestID, err.Error())
		return
	}
	if d.app != nil {
		d.app.Event.Emit("profile:restore-scheduled", map[string]any{
			"requestId": req.RequestID, "name": req.Name,
			"message": "已安排恢复，请退出并重新打开山水·子房",
		})
	}
}

func (d *desktopApp) emitProfileRestoreError(requestID, message string) {
	if d.app != nil {
		d.app.Event.Emit("profile:restore-error", map[string]any{"requestId": requestID, "message": message})
	}
}

func (d *desktopApp) stageProfileBackup(name, password string) error {
	if d.portablePath == "" || !profileBackupName(filepath.Base(d.portablePath), name) {
		return errors.New("备份文件名无效")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(d.portablePath), name))
	if err != nil {
		return fmt.Errorf("读取备份失败：%w", err)
	}
	return profile.StageRestore(d.portablePath, raw, password)
}

// The password for an older backup may differ from the active vault password.
func (d *desktopApp) handleProfileRestore(c *application.StreamConn) {
	defer c.Close()
	if w := c.Window(); w == nil || d.mainWindow == nil || w.ID() != d.mainWindow.ID() {
		return
	}
	var q struct{ Name, Password string }
	if c.ReceiveJSON(&q) != nil {
		return
	}
	err := d.stageProfileBackup(q.Name, q.Password)
	reply := map[string]string{}
	if err != nil {
		reply["error"] = err.Error()
	}
	_ = c.SendJSON(reply)
}
