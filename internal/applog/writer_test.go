package applog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriterRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	writer, err := Open(path, 128)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	line := []byte(strings.Repeat("x", 100) + "\n")
	for i := 0; i < 3; i++ {
		if _, err := writer.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	backup, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("expected rotated backup: %v", err)
	}
	if len(backup) > 128 {
		t.Fatalf("backup exceeds bound: %d", len(backup))
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(current) > 128 {
		t.Fatalf("current log exceeds bound: %d", len(current))
	}
}
