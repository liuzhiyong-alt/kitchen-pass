package gui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// t3Login 仅在内存中保存本次 PKCE 挑战，新的授权替换尚未完成的旧流程。
type t3Login struct {
	origin, redirect, client, state, verifier string
	deadline                                  time.Time
}

// oauthPost 仅请求已验证的本机服务，不跨地址携带授权码，不向前端返回原始响应。
func oauthPost(ctx context.Context, endpoint, kind, body string, out any) error {
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", kind)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return errors.New("T3 未批准本次授权")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(out)
}

// loginT3 使用本机管理端口接收回调，用户在 T3 页面选择实际权限。
func (a *API) loginT3(w http.ResponseWriter, r *http.Request) {
	if a.Ops.Offline || a.Ops.T3 == nil {
		fail(w, 409, "离线模式无法授权")
		return
	}
	origin, err := a.Ops.T3().Origin()
	if err != nil {
		fail(w, 409, "请先启动本机 T3")
		return
	}
	l := &t3Login{origin: origin, redirect: "http://" + r.Host + "/t3/callback", state: rand.Text(), verifier: rand.Text() + rand.Text(), deadline: time.Now().Add(10 * time.Minute)}
	data, _ := json.Marshal(map[string]any{"client_name": "Kitchen Pass", "redirect_uris": []string{l.redirect}, "token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code"}, "response_types": []string{"code"}})
	var reg struct {
		ID string `json:"client_id"`
	}
	if oauthPost(r.Context(), origin+"/oauth/mcp/register", "application/json", string(data), &reg) != nil || reg.ID == "" {
		fail(w, 502, "无法向 T3 注册，请检查版本和连接")
		return
	}
	l.client = reg.ID
	sum := sha256.Sum256([]byte(l.verifier))
	values := url.Values{"response_type": {"code"}, "client_id": {l.client}, "redirect_uri": {l.redirect}, "state": {l.state}, "scope": {"orchestration:read orchestration:operate"}, "resource": {origin + "/mcp"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	a.configMu.Lock()
	a.login = l
	a.configMu.Unlock()
	JSON(w, 200, map[string]string{"url": origin + "/oauth/mcp/authorize?" + values.Encode()})
}

// finishT3 一次性消费授权码，只在原实例和原回调地址匹配时保存令牌。
func (a *API) finishT3(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	q := r.URL.Query()
	a.configMu.Lock()
	l := a.login
	if l == nil || l.state == "" || time.Now().After(l.deadline) || q.Get("state") != l.state || l.redirect != "http://"+r.Host+r.URL.Path || q.Get("iss") != "" && q.Get("iss") != l.origin {
		a.configMu.Unlock()
		http.Error(w, "授权链接无效或已过期", 400)
		return
	}
	// 标记已消费，断开连接或发起新授权后，旧回调不得重新写入令牌。
	l.state = ""
	a.configMu.Unlock()
	data := url.Values{"client_id": {l.client}, "code": {q.Get("code")}, "code_verifier": {l.verifier}, "resource": {l.origin + "/mcp"}, "grant_type": {"authorization_code"}, "redirect_uri": {l.redirect}}
	var token struct {
		Value     string `json:"access_token"`
		ExpiresIn int64  `json:"expires_in"`
	}
	if q.Get("code") == "" || oauthPost(r.Context(), l.origin+"/oauth/mcp/token", "application/x-www-form-urlencoded", data.Encode(), &token) != nil || token.Value == "" {
		http.Error(w, "未获得授权，请返回 Kitchen Pass 重试。", 403)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	origin, err := a.Ops.T3().Origin()
	if err != nil || origin != l.origin || a.login != l {
		http.Error(w, "授权目标已变化", 409)
		return
	}
	a.login = nil
	sec := a.Config.Secrets()
	// 按本次授权响应计算到期时间，旧令牌不猜测日期。
	sec.T3ExpiresAt = 0
	if token.ExpiresIn > 0 {
		sec.T3ExpiresAt = time.Now().Unix() + token.ExpiresIn
	}
	sec.T3Origin, sec.T3Token = l.origin, token.Value
	if a.Config.SaveSecrets(sec) != nil {
		http.Error(w, "保存授权失败", 500)
		return
	}
	if a.Ops.Recheck != nil {
		go a.Ops.Recheck(context.Background())
	}
	a.Events.Publish("status.changed")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "T3 授权成功。请回到 Kitchen Pass，点击刷新。")
}

// clearCredentials 仅忘记本机凭证，不撤销 T3 服务端授权，也不删除历史和配置。
func (a *API) clearCredentials(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope     string `json:"scope"`
		Confirmed bool   `json:"confirmed"`
	}
	if Decode(w, r, &body) != nil || !body.Confirmed || (body.Scope != "t3" && body.Scope != "all") {
		fail(w, 400, "请确认要清除的凭证")
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if h := a.health(); h.Active+h.Pending+h.MCPActive > 0 {
		fail(w, 409, "请先完成运行中的任务和待确认的回复")
		return
	}
	// 优先停止自动投递，避免重新授权后静默恢复旧目标。
	all := body.Scope == "all"
	if err := a.Config.Update(func(c *config.Config) error {
		c.Processing.Enabled = false
		if all {
			c.Listening = false
			c.Feishu.BotOpenID = ""
		}
		return nil
	}); err != nil {
		fail(w, 500, "关闭自动处理失败，凭证未清除")
		return
	}
	a.login = nil
	sec := a.Config.Secrets()
	sec.T3Origin, sec.T3Token, sec.T3ExpiresAt = "", "", 0
	if all {
		// 保留公开应用标识，换应用时仍能识别并解除旧会话绑定。
		sec = config.Secrets{AppID: sec.AppID}
		if a.Ops.CredentialsChanged != nil {
			a.Ops.CredentialsChanged()
		}
	}
	if a.Config.SaveSecrets(sec) != nil {
		fail(w, 500, "已停用自动处理，清除凭证失败，请重试")
		return
	}
	if a.Ops.Recheck != nil {
		go a.Ops.Recheck(context.Background())
	}
	a.complete(w, "status.changed")
}
