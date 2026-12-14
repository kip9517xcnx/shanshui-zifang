package mullvad

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsercache"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
)

//go:embed desktop/*
var desktopFiles embed.FS

var desktopCacheMu sync.Mutex

// A Gecko application directory is selected with -app. The official runtime stays
// read-only. Only the browser's own window loads the desktop integration module.
func prepareDesktopApp(runtimeDir, parent string) (*mullvadruntime.VerifiedRuntime, error) {
	source := filepath.Join(runtimeDir, "browser", "omni.ja")
	sum := sha256.New()
	if err := writeDesktopArchive(source, sum); err != nil {
		return nil, err
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	ini, err := os.ReadFile(filepath.Join(runtimeDir, "application.ini"))
	if err != nil {
		return nil, err
	}
	iniHash := sha256.Sum256(ini)
	expected := map[string]string{"application.ini": hex.EncodeToString(iniHash[:]), "omni.ja": digest}
	// Gecko keeps its startup cache keyed by application directory. Other tabs and
	// later launches of this version share the same read-only application files.
	cache := filepath.Join(parent, "desktop-ui")
	directory := filepath.Join(cache, digest)
	desktopCacheMu.Lock()
	defer desktopCacheMu.Unlock()
	if _, err := os.Lstat(directory); err == nil {
		if verified, e := mullvadruntime.VerifyApplication(directory, expected); e == nil {
			return verified, nil
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err = os.MkdirAll(cache, 0700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(cache, ".prepare-")
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, name := range []string{"application.ini", "omni.ja"} {
			_ = os.Remove(filepath.Join(stage, name))
		}
		_ = os.Remove(stage)
	}()
	if err = atomicfile.Write(filepath.Join(stage, "application.ini"), ini); err != nil {
		return nil, err
	}
	out, err := os.OpenFile(filepath.Join(stage, "omni.ja"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	err = writeDesktopArchive(source, out)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	// Validate the rebuilt cache before moving the damaged one. Both contain
	// derived resources only. Preserve unexpected contents rather than removing them.
	check, err := mullvadruntime.VerifyApplication(stage, expected)
	if err != nil {
		return nil, err
	}
	check.Close()
	if _, e := os.Lstat(directory); e == nil {
		if verified, err := mullvadruntime.VerifyApplication(directory, expected); err == nil {
			return verified, nil
		}
		old, e := os.MkdirTemp(cache, ".invalid-")
		if e != nil {
			return nil, e
		}
		oldDir := filepath.Join(old, "cache")
		if e = atomicfile.MoveDir(directory, oldDir); e != nil {
			_ = os.Remove(old)
			return nil, e
		}
		defer func() {
			info, e := os.Lstat(oldDir)
			if e == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				for _, name := range []string{"application.ini", "omni.ja"} {
					_ = os.Remove(filepath.Join(oldDir, name))
				}
			}
			_ = os.Remove(oldDir)
			_ = os.Remove(old)
		}()
	}
	if err = atomicfile.MoveDir(stage, directory); err != nil {
		if _, statErr := os.Stat(directory); statErr != nil {
			return nil, err
		}
	}
	verified, err := mullvadruntime.VerifyApplication(directory, expected)
	if err == nil {
		knownINI := append(mullvadruntime.ApplicationINIHashes(), expected["application.ini"])
		browsercache.Prune(directory, browsercache.Layout{
			"omni.ja": isDesktopArchive,
			"application.ini": func(f *os.File, _ string) bool {
				return browsercache.Matches(f, knownINI...)
			},
		})
	}
	return verified, err
}

func isDesktopArchive(f *os.File, digest string) bool {
	info, err := f.Stat()
	if err != nil || !browsercache.Matches(f, digest) {
		return false
	}
	archive, err := zip.NewReader(f, info.Size())
	if err != nil {
		return false
	}
	var hook, window bool
	for _, file := range archive.File {
		switch file.Name {
		case "chrome/browser/content/browser/shanshui-desktop.js":
			hook = true
		case "shanshui/StandaloneWindow.sys.mjs":
			window = true
		}
	}
	return hook && window
}

func writeDesktopArchive(source string, dest io.Writer) error {
	upstream, err := zip.OpenReader(source)
	if err != nil {
		return err
	}
	defer upstream.Close()
	const windowDoc = "chrome/browser/content/browser/browser.xhtml"
	const hook = `<script src="chrome://browser/content/shanshui-desktop.js"></script>`
	out := zip.NewWriter(dest)
	// Gecko ships thousands of entries. Reuse one buffer for their compressed
	// bytes instead of allocating a new io.Copy buffer for every ZIP member.
	copyBuffer := make([]byte, 32*1024)
	added := false
	for _, file := range upstream.File {
		if file.Name != windowDoc {
			raw, err := file.OpenRaw()
			if err != nil {
				return err
			}
			header := file.FileHeader
			writer, err := out.CreateRaw(&header)
			if err != nil {
				return err
			}
			if _, err := io.CopyBuffer(writer, raw, copyBuffer); err != nil {
				return err
			}
			continue
		}
		r, err := file.Open()
		if err != nil {
			return err
		}
		doc, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if bytes.Count(doc, []byte("</head>")) != 1 {
			return fmt.Errorf("无法定位 Mullvad 浏览器窗口")
		}
		if err := writeDesktopEntry(out, windowDoc, bytes.Replace(doc, []byte("</head>"), []byte(hook+"</head>"), 1)); err != nil {
			return err
		}
		added = true
	}
	if !added {
		return fmt.Errorf("Mullvad 浏览器缺少窗口资源")
	}
	files, err := desktopFiles.ReadDir("desktop")
	if err != nil {
		return err
	}
	for _, entry := range files {
		name := entry.Name()
		target := "shanshui/" + name
		if name == "window.js" {
			target = strings.TrimSuffix(windowDoc, "browser.xhtml") + "shanshui-desktop.js"
		}
		data, err := desktopFiles.ReadFile("desktop/" + name)
		if err != nil {
			return err
		}
		if err := writeDesktopEntry(out, target, data); err != nil {
			return err
		}
	}
	return out.Close()
}

// Gecko maps omni resources using the sizes in the local ZIP header. Go's
// streaming ZIP headers defer those sizes to a trailing data descriptor.
func writeDesktopEntry(out *zip.Writer, name string, data []byte) error {
	size := uint64(len(data))
	w, err := out.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Store, CRC32: crc32.ChecksumIEEE(data), CompressedSize64: size, UncompressedSize64: size, ReaderVersion: 20, CreatorVersion: 20})
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
