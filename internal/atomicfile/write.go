// Package atomicfile publishes complete files from a flushed staging file in the same directory.
package atomicfile

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func Write(path string, data []byte) error { return write(path, data, Replace) }

// Create publishes a new file. Another writer's destination is never overwritten.
func Create(path string, data []byte) error { return write(path, data, MoveNew) }

// CreateOrVerify preserves the first copy and accepts a retry with identical bytes.
func CreateOrVerify(path string, data []byte) error {
	existing, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		err = Create(path, data)
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		existing, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(existing, data) {
		return &os.PathError{Op: "preserve", Path: path, Err: os.ErrExist}
	}
	return nil
}

func write(path string, data []byte, publish func(string, string) error) error {
	tmp := filepath.Join(filepath.Dir(path), ".write-"+rand.Text()+".tmp")
	return stageAndPublish(tmp, path, data, publish, false)
}

func stageAndPublish(tmp, path string, data []byte, publish func(string, string) error, removeOnExit bool) error {
	f, err := openPrivate(tmp)
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	defer os.Remove(tmp)
	if removeOnExit {
		if err = removeOnClose(f, true); err != nil {
			f.Close()
			return err
		}
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err == nil && removeOnExit {
		err = removeOnClose(f, false)
	}
	closeErr := f.Close()
	if err != nil {
		return fmt.Errorf("write temporary file: %w", err)
	}
	if closeErr != nil {
		return closeErr
	}
	return publish(tmp, path)
}
