package sshkeys

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Scan never follows links. Check loose home files and .ssh first, then walk
// the rest of this user's tree. Closing the dialog cancels the walk.
func Scan(ctx context.Context, home string, found func(Entry) error) error {
	if !filepath.IsAbs(home) {
		return errors.New("无法确定用户目录")
	}
	root, err := os.ReadDir(home)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	visit := func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil || !availableLocally(info) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		name := strings.ToLower(d.Name())
		if name == "authorized_keys" || name == "known_hosts" || name == "config" || strings.HasSuffix(name, "-cert.pub") {
			return nil
		}
		// OpenSSH filenames have no required extension. Probe the header of small
		// files as well as conventionally named keys; leave large documents alone.
		ext := filepath.Ext(name)
		if info.Size() > 2*maxPublicBytes && ext != ".pem" && ext != ".key" && ext != ".pub" && !strings.HasPrefix(name, "id_") {
			return nil
		}
		id := PathID(path)
		if ext == ".pub" {
			id = strings.TrimSuffix(id, filepath.Ext(id))
		}
		if seen[id] {
			return nil
		}
		e, err := Inspect(path)
		if err != nil {
			return nil
		}
		seen[id] = true
		return found(e)
	}
	for _, d := range root {
		if d.IsDir() {
			continue
		}
		if err := visit(filepath.Join(home, d.Name()), d, nil); err != nil {
			return err
		}
	}
	for _, priority := range []bool{true, false} {
		for _, d := range root {
			if !d.IsDir() || d.Type()&os.ModeSymlink != 0 || strings.EqualFold(d.Name(), ".ssh") != priority {
				continue
			}
			if err := filepath.WalkDir(filepath.Join(home, d.Name()), visit); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
