package component

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	download "github.com/blacktop/go-download"
)

type downloadProgress struct {
	download.NopReporter
	bytes   atomic.Int64
	resumed atomic.Bool
}

func (p *downloadProgress) Start(info download.Info) {
	p.bytes.Store(info.Resumed)
	p.resumed.Store(info.Resumed > 0)
}

func (p *downloadProgress) ChunkProgress(_ int, count int, _ time.Duration) {
	p.bytes.Add(int64(count))
}

func (p *downloadProgress) ChunkRestart(_ int) {
	p.bytes.Store(0)
	p.resumed.Store(false)
}

func (m *Manager) download(ctx context.Context, archive string) error {
	if err := os.MkdirAll(filepath.Dir(archive), 0755); err != nil {
		return fmt.Errorf("创建组件下载目录失败：%w", err)
	}
	// Earlier releases stored a sequential prefix here. Completed packages also
	// use this path and are rechecked locally before extraction is retried.
	if _, err := os.Stat(archive); err == nil {
		return m.resumeSequential(ctx, archive)
	} else if !os.IsNotExist(err) {
		return err
	}
	progress := &downloadProgress{}
	client, err := download.New(&download.Options{
		Parts:          m.connections,
		MinParts:       m.connections,
		MinPartSize:    1 << 20,
		Timeout:        30 * time.Second,
		MaxRetries:     3,
		ExpectedSHA256: m.release.SHA256,
		Reporter:       progress,
	})
	if err != nil {
		return fmt.Errorf("初始化组件下载器失败：%w", err)
	}
	defer client.CloseIdleConnections()
	m.update("downloading", 0, m.release.Bytes, false)
	done := make(chan error, 1)
	go func() {
		result, err := client.Get(ctx, m.release.URL, archive)
		if err == nil && result.Size != m.release.Bytes {
			_ = os.Remove(archive)
			err = fmt.Errorf("安装包大小与所需版本不符，请重试下载")
		}
		done <- err
	}()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err != nil {
				return downloadError(err, archive)
			}
			m.update("verifying", m.release.Bytes, m.release.Bytes, progress.resumed.Load())
			return nil
		case <-ticker.C:
			phase := "downloading"
			if progress.bytes.Load() >= m.release.Bytes {
				phase = "verifying"
			}
			m.update(phase, progress.bytes.Load(), m.release.Bytes, progress.resumed.Load())
		}
	}
}
