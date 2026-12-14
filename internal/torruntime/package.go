// Package torruntime prepares the upstream Windows x64 Tor Expert Bundle.
package torruntime

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/shanshuiapi/shanshui-zifang/internal/component"
)

const BundleVersion = "16.0.3"

// The release directory removes older bundles. Pinned components use the
// official archive so an application build keeps a stable download source.
const bundleURL = "https://archive.torproject.org/tor-package-archive/torbrowser/" + BundleVersion + "/tor-expert-bundle-windows-x86_64-" + BundleVersion + ".tar.gz"

// SHA-256 from the Tor Project's sha256sums-signed-build.txt for this release.
const bundleHash = "b70cabe2b93b5b1fd144466e42afaabe7a1a470228912657b3b5776e9cb7a9f1"

var files = map[string]string{
	"tor/tor.exe": "a6fddb8087ece9e931b565a7289ed9e4da593c4d76db2ce16406884e83dd82b9",
	"data/geoip":  "f4c082786dcf75f97c49c99a9dcb223f7db41ff625359fe3f2bfbd03e6ee0b3d",
	"data/geoip6": "609d6c039be905a1b9900df487235d600f62d08ca07612dacbd5c59cea648502",
}

func Directory(base string) string { return filepath.Join(base, "runtime", "tor", "client") }
func New(directory string, notify func(component.Progress)) *component.Manager {
	return newManager(directory, notify, bundleURL)
}

func newManager(directory string, notify func(component.Progress), sourceURL string) *component.Manager {
	return component.New(directory, component.Package{Version: BundleVersion, URL: sourceURL, SHA256: bundleHash, Bytes: 23806019, ArchivePrefix: "tor", Extension: ".tar.gz", Root: "client", Check: Check, Extract: extract}, notify)
}

func Check(directory string) error {
	for name, want := range files {
		f, err := os.Open(filepath.Join(directory, filepath.FromSlash(name)))
		if err != nil {
			return fmt.Errorf("请在设置中准备 Tor 网络组件：%w", err)
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != want {
			return fmt.Errorf("Tor 组件文件 %s 校验失败，请重新下载", name)
		}
	}
	return nil
}

func extract(ctx context.Context, archive, stage string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Typeflag != tar.TypeReg {
			continue
		}
		switch entry.Name {
		case "docs/tor.txt", "docs/zlib.txt", "docs/openssl.txt", "docs/libevent.txt":
		default:
			if _, ok := files[entry.Name]; !ok {
				continue
			}
		}
		dst := filepath.Join(stage, "client", filepath.FromSlash(entry.Name))
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, tr)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
}
