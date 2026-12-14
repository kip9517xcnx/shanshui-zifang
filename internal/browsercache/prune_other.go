//go:build !windows

package browsercache

// Browser deployment depends on Windows' exclusive, non-following file handles.
func Prune(string, Layout) {}
