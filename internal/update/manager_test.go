package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// fixtureExecutable 创建隔离的安装位置，不接触或执行实际应用。
func fixtureExecutable(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var exe string
	switch runtime.GOOS {
	case "windows":
		exe = filepath.Join(dir, "kitchen-pass.exe")
	case "darwin":
		exe = filepath.Join(dir, "Kitchen Pass.app", "Contents", "MacOS", "kitchen-pass")
	default:
		t.Skip("非发布平台")
	}
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	return exe
}

// TestManagerLifecycle 验证发现、手工下载、隐藏、重启恢复和新版本取消隐藏。
func TestManagerLifecycle(t *testing.T) {
	t.Setenv("KITCHEN_PASS_UPDATE_FEED", "")
	exe := fixtureExecutable(t)
	data := []byte("package fixture")
	version := "0.2.0"
	assetName := platformAsset(runtime.GOOS, runtime.GOARCH)
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/feed" {
			_ = json.NewEncoder(w).Encode(Release{Version: version, Notes: "release notes", URL: server.URL + "/release", Assets: map[string]Asset{assetName: {URL: server.URL + "/package", Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}}})
			return
		}
		if r.URL.Path == "/package" {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	opts := Options{Version: "0.1.0", DataDir: t.TempDir(), Executable: exe, Config: Config{CustomFeedURL: server.URL + "/feed"}}
	m, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	m.transport = func() http.RoundTripper { return server.Client().Transport }
	ctx := context.Background()
	if err = m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.State != "found" || s.NewVersion != version {
		t.Fatalf("状态错误：%+v", s)
	}
	if err = m.Dismiss(); err != nil {
		t.Fatal(err)
	}
	if !m.Status().Dismissed {
		t.Fatal("未隐藏更新")
	}
	if err = m.Download(ctx); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.State != "ready" || s.Progress != 100 || s.Bytes != int64(len(data)) {
		t.Fatalf("下载状态错误：%+v", s)
	}
	if err = m.Apply(ctx, false, func() error { t.Fatal("未确认却执行安装"); return nil }); err == nil {
		t.Fatal("未确认的安装应被拒绝")
	}
	restored, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	if s := restored.Status(); s.State != "ready" || !s.Dismissed {
		t.Fatalf("恢复失败：%+v", s)
	}
	// 暂存损坏后必须重新下载，不能直接进入 ready。
	if err = os.WriteFile(m.packagePath(), []byte("bad data"), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err = NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Status().State != "found" {
		t.Fatalf("损坏包仍可安装：%+v", restored.Status())
	}
	version = "0.3.0"
	opts.Config.AutoDownload = true
	restored.transport = m.transport
	if err = restored.SetConfig(opts.Config); err != nil {
		t.Fatal(err)
	}
	if err = restored.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if s := restored.Status(); s.State != "ready" || s.Dismissed || s.NewVersion != version {
		t.Fatalf("新版本状态错误：%+v", s)
	}
}

// TestSourceBuild 验证源码版本即使启用自动更新也不会发请求。
func TestSourceBuild(t *testing.T) {
	t.Setenv("KITCHEN_PASS_UPDATE_FEED", "")
	m, err := NewManager(Options{Version: "dev", DataDir: t.TempDir(), Config: Config{AutoCheck: true, AutoDownload: true}})
	if err != nil {
		t.Fatal(err)
	}
	m.transport = func() http.RoundTripper { t.Fatal("源码构建发起了请求"); return nil }
	if err = m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.State != "source" {
		t.Fatalf("源码状态：%+v", s)
	}
}

// TestVerifiedCopy 验证截断、超长和哈希不一致都不会通过。
func TestVerifiedCopy(t *testing.T) {
	data := []byte("fixture")
	a := Asset{Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	for _, tc := range []struct {
		name  string
		value []byte
		valid bool
	}{{"match", data, true}, {"short", data[:2], false}, {"large", append(bytes.Clone(data), 'x'), false}, {"hash", []byte("invalid"), false}} {
		t.Run(tc.name, func(t *testing.T) {
			var dst bytes.Buffer
			err := verifiedCopy(&dst, bytes.NewReader(tc.value), a, nil)
			if (err == nil) != tc.valid {
				t.Fatalf("验证结果：%v", err)
			}
			if tc.valid && !bytes.Equal(dst.Bytes(), data) {
				t.Fatal("复制内容错误")
			}
		})
	}
}

// TestTrustedSource 拒绝 HTTP、凭据、外部 origin 和跨源重定向。
func TestTrustedSource(t *testing.T) {
	t.Setenv("KITCHEN_PASS_UPDATE_FEED", "")
	for _, raw := range []string{"http://example.com/feed", "https://u:p@example.com/feed", "https://example.com/feed#fragment"} {
		if _, err := newSource(Config{CustomFeedURL: raw}); err == nil {
			t.Fatalf("接受非法来源 %s", raw)
		}
	}
	external := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("外部来源不应被访问") }))
	defer external.Close()
	trusted := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, external.URL, http.StatusFound) }))
	defer trusted.Close()
	s, err := newSource(Config{CustomFeedURL: trusted.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.check(context.Background(), func() http.RoundTripper { return trusted.Client().Transport }); err == nil || !strings.Contains(err.Error(), "可信来源") {
		t.Fatalf("未拒绝跨源重定向：%v", err)
	}
	if _, err = s.asset(Release{Version: "1.0.0", Assets: map[string]Asset{"fixture": {URL: external.URL, SHA256: strings.Repeat("0", 64), Size: 1}}}, "fixture"); err == nil {
		t.Fatal("接受外部包地址")
	}
}

// TestVersions 验证版本比较、同版本和降级处理。
func TestVersions(t *testing.T) {
	for _, tc := range []struct {
		next, current string
		newer         bool
	}{{"0.10.0", "0.9.9", true}, {"v1.1.0", "1.1.0", false}, {"0.1.0", "2.0.0", false}, {"dev", "1.0.0", false}, {"1.0.0-rc.1", "0.9.0", false}} {
		if got := newerVersion(tc.next, tc.current); got != tc.newer {
			t.Errorf("%s > %s = %v", tc.next, tc.current, got)
		}
	}
}

// TestDownloadRetryAndReconfirm 通过本机 TLS 服务验证校验失败后可以重试，刷新候选后必须重新确认。
func TestDownloadRetryAndReconfirm(t *testing.T) {
	t.Setenv("KITCHEN_PASS_UPDATE_FEED", "")
	exe := fixtureExecutable(t)
	payload := []byte("verified")
	var broken atomic.Bool
	broken.Store(true)
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed":
			asset := Asset{URL: server.URL + "/package", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
			_ = json.NewEncoder(w).Encode(Release{Version: "0.2.0", URL: server.URL + "/release", Assets: map[string]Asset{platformAsset(runtime.GOOS, runtime.GOARCH): asset}})
		case "/package":
			if broken.Load() {
				_, _ = w.Write([]byte("tampered"))
				return
			}
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m, err := NewManager(Options{Version: "0.1.0", DataDir: t.TempDir(), Executable: exe, Config: Config{CustomFeedURL: server.URL + "/feed"}})
	if err != nil {
		t.Fatal(err)
	}
	m.transport = func() http.RoundTripper { return server.Client().Transport }
	if err = m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = m.Download(t.Context()); err == nil || m.Status().State != "error" || !strings.Contains(m.Status().Error, "SHA-256") {
		t.Fatalf("损坏更新未被拒绝：%v %+v", err, m.Status())
	}
	broken.Store(false)
	if err = m.Download(t.Context()); err != nil {
		t.Fatal(err)
	}
	confirmed := m.Status()
	if confirmed.State != "ready" {
		t.Fatal(confirmed)
	}
	// 确认期间用户重新检查了同一版本，旧确认不能复用。
	if err = m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = m.ApplyApproved(t.Context(), confirmed, func() error { t.Fatal("不应启动另一候选"); return nil }); err == nil || m.Status().State != "ready" {
		t.Fatalf("未保留更新供重新确认：%v %+v", err, m.Status())
	}
}

// TestInstalledOffline 验证旧版更新后重启，检查断网也不会把安装结果改为失败。
func TestInstalledOffline(t *testing.T) {
	t.Setenv("KITCHEN_PASS_UPDATE_FEED", "")
	opts := Options{Version: "0.1.2", DataDir: t.TempDir(), Executable: fixtureExecutable(t)}
	old, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	old.disk.Release.Version = "0.1.3"
	if err = old.persist(); err != nil {
		t.Fatal(err)
	}
	opts.Version = "v0.1.3"
	current, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = current.Check(ctx); err == nil {
		t.Fatal("预期检查中断")
	}
	if s := current.Status(); s.State != "installed" || s.CheckError == "" || s.Error != "" || s.NewVersion != "" {
		t.Fatalf("错误的重启状态 %+v", s)
	}
}
