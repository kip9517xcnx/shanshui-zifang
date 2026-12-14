package component

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	download "github.com/blacktop/go-download"
	"github.com/cavaliergopher/grab/v3"
)

// A stable, release-specific path allows a new Manager or application process
// to resume the same file. Extraction failures retain the verified package.
func (m *Manager) archivePath() string {
	return filepath.Join(filepath.Dir(m.directory), ".downloads", m.release.ArchivePrefix+"-"+m.release.Version+"-"+m.release.SHA256+m.release.Extension+".part")
}

// resumeSequential preserves downloads written by earlier application versions.
func (m *Manager) resumeSequential(ctx context.Context, archive string) error {
	checksum, err := hex.DecodeString(m.release.SHA256)
	if err != nil {
		return fmt.Errorf("读取组件校验信息失败：%w", err)
	}
	request, err := grab.NewRequest(archive, m.release.URL)
	if err != nil {
		return err
	}
	request = request.WithContext(ctx)
	request.Size = m.release.Bytes
	request.SetChecksum(sha256.New(), checksum, true)
	request.BeforeCopy = func(response *grab.Response) error {
		m.update("downloading", response.BytesComplete(), response.Size(), response.DidResume)
		return nil
	}
	request.AfterCopy = func(response *grab.Response) error {
		m.update("verifying", response.BytesComplete(), response.Size(), response.DidResume)
		return nil
	}
	var cached int64
	if info, err := os.Stat(archive); err == nil {
		cached = info.Size()
	}
	m.update("downloading", cached, m.release.Bytes, cached > 0)
	response := m.client.Do(request)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-response.Done:
			if err := response.Err(); err != nil {
				return downloadError(err, archive)
			}
			m.update("verifying", response.BytesComplete(), m.release.Bytes, response.DidResume)
			return nil
		case <-ticker.C:
			m.update("downloading", response.BytesComplete(), response.Size(), response.DidResume)
		}
	}
}

func downloadError(err error, archive string) error {
	var checksumError *download.ChecksumError
	if errors.As(err, &checksumError) {
		if discardErr := download.Discard(context.Background(), archive); discardErr != nil {
			return fmt.Errorf("清理校验失败的安装包失败：%w", discardErr)
		}
		return fmt.Errorf("安装包 SHA-256 校验失败，请重试下载")
	}
	if errors.Is(err, grab.ErrBadChecksum) {
		return fmt.Errorf("安装包 SHA-256 校验失败，请重试下载")
	}
	if errors.Is(err, grab.ErrBadLength) {
		_ = os.Remove(archive)
		return fmt.Errorf("安装包大小与所需版本不符，请重试下载")
	}
	var parallelStatus download.StatusError
	var sequentialStatus grab.StatusCodeError
	status := 0
	switch {
	case errors.As(err, &parallelStatus):
		status = int(parallelStatus)
	case errors.As(err, &sequentialStatus):
		status = int(sequentialStatus)
	}
	if status == http.StatusNotFound || status == http.StatusGone {
		return fmt.Errorf("组件下载地址已失效（HTTP %d），请更新软件后重试", status)
	}
	var requestError *url.Error
	if errors.As(err, &requestError) {
		err = requestError.Err
	}
	return fmt.Errorf("下载组件失败，已保留下载进度，可重试继续（%w）", err)
}
