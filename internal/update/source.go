package update

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const maxFeedSize = 2 << 20
const maxPackageSize int64 = 512 << 20
const githubAPI = "https://api.github.com/repos/liuzhiyong-alt/kitchen-pass/releases/latest"

var versionPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// validVersion 只允许正式 SemVer 版本参与升级。
func validVersion(v string) bool { return len(v) <= 64 && versionPattern.MatchString(v) }

// newerVersion 逐段比较版本，拒绝无效版本和降级。
func newerVersion(next, current string) bool {
	if !validVersion(next) || !validVersion(current) {
		return false
	}
	a, b := strings.Split(strings.TrimPrefix(next, "v"), "."), strings.Split(strings.TrimPrefix(current, "v"), ".")
	for i := range a {
		if a[i] != b[i] {
			if len(a[i]) != len(b[i]) {
				return len(a[i]) > len(b[i])
			}
			return a[i] > b[i]
		}
	}
	return false
}

type transportFactory func() http.RoundTripper

// source 固定可信 origin；不接受清单或跳转中引入的任意主机。
type source struct {
	feed, mirror string
	origins      map[string]bool
	github       bool
	etag         string
	cached       Release
}

// httpsURL 校验 HTTPS URL，不允许 URL 中内嵌身份凭据。
func httpsURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return nil, errors.New("更新来源必须是可信 HTTPS 地址")
	}
	return u, nil
}

// origin 返回精确协议和主机端口。
func origin(u *url.URL) string { return strings.ToLower(u.Scheme + "://" + u.Host) }

// newSource 由本机设置和构建默认值建立来源白名单。
func newSource(cfg Config) (*source, error) {
	feed := strings.TrimSpace(os.Getenv("KITCHEN_PASS_UPDATE_FEED"))
	if feed == "" {
		feed = strings.TrimSpace(cfg.CustomFeedURL)
	}
	if feed == "" {
		feed = defaultFeed
	}
	u, err := httpsURL(feed)
	if err != nil {
		return nil, err
	}
	s := &source{feed: feed, origins: map[string]bool{origin(u): true}, github: feed == defaultFeed}
	if s.github {
		for _, h := range []string{"api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"} {
			s.origins["https://"+h] = true
		}
	}
	if prefix := strings.TrimSpace(cfg.MirrorPrefix); prefix != "" {
		m, err := httpsURL(prefix)
		if err != nil {
			return nil, err
		}
		if m.RawQuery != "" {
			return nil, errors.New("镜像前缀不能包含查询参数")
		}
		s.mirror = strings.TrimRight(prefix, "/") + "/"
		s.origins[origin(m)] = true
	}
	return s, nil
}

// trusted 校验每个目标及重定向，GitHub 静态资产 CDN 为默认发布地址的固定依赖。
func (s *source) trusted(raw string) error {
	u, err := httpsURL(raw)
	if err != nil {
		return err
	}
	if !s.origins[origin(u)] {
		return errors.New("更新地址不属于已配置的可信来源")
	}
	if s.github && u.Host == "github.com" && !strings.HasPrefix(u.Path, "/liuzhiyong-alt/kitchen-pass/releases/") {
		return errors.New("非本项目发布地址")
	}
	return nil
}

// mirrored 将 GitHub 请求经用户配置的镜像发送。
func (s *source) mirrored(raw string) string {
	if s.github && s.mirror != "" && strings.HasPrefix(raw, "https://github.com/") {
		return s.mirror + raw
	}
	return raw
}

// client 保留 TLS 校验，限制重定向并设置连接/响应头超时。
func (s *source) client(factory transportFactory, timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 15 * time.Second
	tr.DisableCompression = true
	var rt http.RoundTripper = tr
	if factory != nil {
		rt = factory()
	}
	return &http.Client{Transport: rt, Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("更新重定向过多")
		}
		return s.trusted(req.URL.String())
	}}
}

// request 发起受来源限制的 HTTPS GET。
func (s *source) request(ctx context.Context, c *http.Client, raw, etag string) (*http.Response, error) {
	if err := s.trusted(raw); err != nil {
		return nil, err
	}
	raw = s.mirrored(raw)
	if err := s.trusted(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	req.Header.Set("Accept-Encoding", "identity")
	return c.Do(req)
}

// readJSON 限制清单体积，拒绝非成功响应。
func readJSON(resp *http.Response, out any) error {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("版本检查 HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedSize+1))
	if err != nil {
		return err
	}
	if len(b) > maxFeedSize {
		return errors.New("版本清单过大")
	}
	return json.Unmarshal(b, out)
}

// check 优先静态清单，仅默认 GitHub 清单缺失时回退原生 Release API。
func (s *source) check(ctx context.Context, factory transportFactory) (Release, error) {
	c := s.client(factory, 15*time.Second)
	defer c.CloseIdleConnections()
	resp, err := s.request(ctx, c, s.feed, "")
	if err != nil {
		return Release{}, err
	}
	if (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) && s.github {
		resp.Body.Close()
		return s.fallback(ctx, c)
	}
	var r Release
	err = readJSON(resp, &r)
	return r, err
}

// fallback 使用 GitHub 官方资产 digest；缺失哈希时拒绝安装而不降级安全要求。
func (s *source) fallback(ctx context.Context, c *http.Client) (Release, error) {
	resp, err := s.request(ctx, c, githubAPI, s.etag)
	if err != nil {
		return Release{}, err
	}
	if resp.StatusCode == http.StatusNotModified {
		resp.Body.Close()
		return s.cached, nil
	}
	var body struct {
		Tag    string `json:"tag_name"`
		Notes  string `json:"body"`
		URL    string `json:"html_url"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err = readJSON(resp, &body); err != nil {
		return Release{}, err
	}
	r := Release{Version: strings.TrimPrefix(body.Tag, "v"), Notes: body.Notes, URL: body.URL, Assets: map[string]Asset{}}
	for _, a := range body.Assets {
		if strings.HasPrefix(a.Digest, "sha256:") {
			r.Assets[a.Name] = Asset{URL: a.URL, Size: a.Size, SHA256: strings.TrimPrefix(a.Digest, "sha256:")}
		}
	}
	s.etag = resp.Header.Get("ETag")
	s.cached = r
	return r, nil
}

// asset 选定当前平台资产，检查其来源、哈希和大小。
func (s *source) asset(r Release, name string) (Asset, error) {
	a, ok := r.Assets[name]
	if !ok || name == "" {
		return Asset{}, errors.New("当前平台没有发布包")
	}
	if s.github {
		want := "https://github.com/liuzhiyong-alt/kitchen-pass/releases/download/v" + strings.TrimPrefix(r.Version, "v") + "/" + name
		if a.URL != want {
			return Asset{}, errors.New("GitHub 发布包不属于当前项目版本")
		}
	}
	if err := s.trusted(a.URL); err != nil {
		return Asset{}, err
	}
	if r.URL != "" {
		if err := s.trusted(r.URL); err != nil {
			return Asset{}, err
		}
	}
	sum, err := hex.DecodeString(a.SHA256)
	if err != nil || len(sum) != 32 || a.Size <= 0 || a.Size > maxPackageSize {
		return Asset{}, errors.New("发布包校验信息不合法")
	}
	return a, nil
}
