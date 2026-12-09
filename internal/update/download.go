package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// verifyFile 对本地包重新校验大小和 SHA-256，拒绝符号链接与非普通文件。
func verifyFile(path string, a Asset) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != a.Size {
		return errors.New("更新包大小或类型不合法")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return verifiedCopy(io.Discard, f, a, nil)
}

// verifiedCopy 在限制大小的同时流式计算完整性，只有精确匹配才成功。
func verifiedCopy(dst io.Writer, src io.Reader, a Asset, progress func(int64)) error {
	h := sha256.New()
	writer := io.MultiWriter(dst, h)
	var n int64
	buf := make([]byte, 64<<10)
	reader := io.LimitReader(src, a.Size+1)
	for {
		nr, err := reader.Read(buf)
		if nr > 0 {
			n += int64(nr)
			if n > a.Size {
				return errors.New("更新包超过声明大小")
			}
			if _, e := writer.Write(buf[:nr]); e != nil {
				return e
			}
			if progress != nil {
				progress(n)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if n != a.Size {
		return fmt.Errorf("更新包大小不一致：%d / %d", n, a.Size)
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), a.SHA256) {
		return errors.New("更新包 SHA-256 校验失败")
	}
	return nil
}

// download 下载至同目录临时文件，校验后再原子替换暂存包。
func (m *Manager) download(ctx context.Context) error {
	if m.state.State == "source" {
		return nil
	}
	if m.state.State == "ready" {
		return nil
	}
	if m.state.State != "found" && m.state.State != "error" {
		return errors.New("没有可下载的更新")
	}
	if !newerVersion(m.disk.Release.Version, m.options.Version) {
		return errors.New("没有可下载的更新")
	}
	a, err := m.source.asset(m.disk.Release, m.assetName)
	if err != nil {
		return m.fail(err)
	}
	if !canInstall(m.options.Executable) {
		return errors.New("当前安装位置不可替换")
	}
	m.mu.Lock()
	m.disk.Ready = false
	m.mu.Unlock()
	if err = m.persist(); err != nil {
		return m.fail(err)
	}
	m.change(func(s *Status) { s.State = "downloading"; s.Error = ""; s.Total = a.Size; s.Bytes = 0; s.Progress = 0 })
	if err = m.fetchPackage(ctx, a); err != nil {
		return m.fail(err)
	}
	m.mu.Lock()
	m.disk.Ready = true
	m.mu.Unlock()
	if err = m.persist(); err != nil {
		return m.fail(err)
	}
	m.change(func(s *Status) { s.State = "ready"; s.Bytes = a.Size; s.Progress = 100 })
	return nil
}

// fetchPackage 使用无总超时客户端，连续 30 秒无进度即取消。
func (m *Manager) fetchPackage(ctx context.Context, a Asset) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := m.source.client(m.transport, 0)
	defer c.CloseIdleConnections()
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	resp, err := m.source.request(ctx, c, a.URL, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("下载 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != a.Size {
		return errors.New("下载响应大小与清单不一致")
	}
	f, err := os.CreateTemp(m.options.DataDir, ".update-download-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	last := -1
	err = verifiedCopy(f, resp.Body, a, func(n int64) {
		timer.Reset(30 * time.Second)
		pct := int(n * 100 / a.Size)
		m.mu.Lock()
		m.state.Bytes = n
		m.state.Progress = pct
		m.mu.Unlock()
		if pct != last {
			last = pct
			m.notify()
		}
	})
	if err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), m.packagePath())
}
