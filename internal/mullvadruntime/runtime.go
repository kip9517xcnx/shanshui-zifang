// Package mullvadruntime prepares the pinned Mullvad Browser distribution.
package mullvadruntime

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/component"
)

//go:embed release.json
var releaseJSON []byte

//go:embed release-16.0.3.json
var previousJSON []byte

type Release struct {
	Files              map[string]string `json:"files"`
	Bytes              int64             `json:"bytes"`
	Version            string            `json:"version"`
	ApplicationVersion string            `json:"applicationVersion"`
	BuildID            string            `json:"buildId"`
	URL                string            `json:"url"`
	SHA256             string            `json:"sha256"`
}

func Required() Release {
	return decodeRelease(releaseJSON)
}

// ApplicationINIHashes identifies application metadata copied by supported
// browser versions, including a previous kernel after an upgrade.
func ApplicationINIHashes() []string {
	return []string{Required().Files["application.ini"], decodeRelease(previousJSON).Files["application.ini"]}
}

func decodeRelease(data []byte) Release {
	var release Release
	if err := json.Unmarshal(data, &release); err != nil {
		panic(err)
	}
	return release
}

// The version in the untrusted file is only a hint for choosing a trusted
// manifest. It never authorizes loading an executable or library.
func installedVersion(dir string) string {
	f, err := openPinned(filepath.Join(dir, "version.json"), false)
	if err != nil {
		return ""
	}
	defer f.Close()
	var meta struct{ Version string }
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &meta) != nil || len(meta.Version) > 32 || strings.Trim(meta.Version, "0123456789.") != "" {
		return ""
	}
	return meta.Version
}

func compatibleRelease(directory string) (Release, error) {
	version := installedVersion(directory)
	for _, data := range [][]byte{releaseJSON, previousJSON} {
		r := decodeRelease(data)
		if version == r.Version {
			return r, nil
		}
	}
	if version == "" {
		return Release{}, fmt.Errorf("无法读取浏览器版本，请在设置中修复内核")
	}
	return Release{}, fmt.Errorf("当前山水尚未验证 Mullvad Browser %s，请在设置中修复为支持版本", version)
}

func Directory(base string) string {
	if directory := os.Getenv("SHANSHUI_MULLVAD_DIR"); directory != "" {
		return directory
	}
	return filepath.Join(base, "runtime", "mullvad", "Browser")
}

// Check verifies the installed tree against the pinned official archive.
func Check(directory string) error { return checkRelease(directory, Required()) }

func checkRelease(directory string, release Release) error {
	files, err := verifyRuntime(directory, release, nil)
	if err == nil {
		files.Close()
	}
	return err
}

type Progress = component.Progress

func New(directory string, notify func(Progress), testPrepared func(context.Context, string) error) *component.Manager {
	return newManager(directory, Required(), notify, testPrepared)
}

func newManager(directory string, r Release, notify func(Progress), testPrepared func(context.Context, string) error) *component.Manager {
	return component.New(directory, component.Package{
		Version: r.Version, Bytes: r.Bytes, URL: r.URL, SHA256: r.SHA256, ArchivePrefix: "mullvad", Extension: ".exe", Root: "Browser",
		Check: func(dir string) error { return checkRelease(dir, r) },
		Inspect: func(dir string, checkErr error) (string, string, error) {
			version := installedVersion(dir)
			if version == "" || version == r.Version {
				return "failed", version, checkErr
			}
			old := decodeRelease(previousJSON)
			if version != old.Version {
				return "incompatible", version, fmt.Errorf("已安装版本 %s 与当前山水支持的版本不匹配", version)
			}
			if err := checkRelease(dir, old); err != nil {
				return "failed", version, err
			}
			return "update-available", version, nil
		}, Extract: extractArchive, TestPrepared: testPrepared,
	}, notify)
}
