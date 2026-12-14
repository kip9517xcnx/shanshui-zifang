// Package browsercache retires obsolete content-addressed browser components.
package browsercache

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"slices"
)

// Layout names every permitted file. Each check receives an open file and the
// version directory's SHA-256 digest. Only an exact match can be reclaimed.
type Layout map[string]func(*os.File, string) bool

func Matches(f *os.File, digests ...string) bool {
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	return err == nil && n > 0 && slices.Contains(digests, hex.EncodeToString(sum.Sum(nil)))
}
