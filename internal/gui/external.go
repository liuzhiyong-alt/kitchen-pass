package gui

import (
	"net/http"
	"regexp"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/update"
)

// 自定义更新清单也可能提供 URL，只允许仓库发布页和单个版本标签。
var releasePage = regexp.MustCompile(`^https://github\.com/liuzhiyong-alt/kitchen-pass/releases(/latest|/tag/[a-zA-Z0-9][a-zA-Z0-9._+-]*)?$`)

// openPage 只接受页面名称，授权地址由 loginT3 单独生成。
func (a *API) openPage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target string `json:"target"`
	}
	if Decode(w, r, &req) != nil {
		fail(w, 400, "打开请求无效")
		return
	}
	switch req.Target {
	case "feishu":
		a.openExternal(w, "https://open.feishu.cn/app")
	case "release":
		if a.Ops.UpdateStatus != nil {
			status, ok := a.Ops.UpdateStatus().(update.Status)
			if ok && releasePage.MatchString(status.URL) {
				a.openExternal(w, status.URL)
				return
			}
		}
		fail(w, 409, "发布页地址不可用，请重新检查更新")
	default:
		fail(w, 400, "不支持打开此页面")
	}
}

// openExternal 仅接收后端已确定的目标，浏览器模式由当前页面完成跳转。
func (a *API) openExternal(w http.ResponseWriter, target string) {
	if a.Ops.OpenBrowser == nil {
		JSON(w, 200, map[string]string{"url": target})
		return
	}
	if a.Ops.OpenBrowser(target) != nil {
		fail(w, 502, "无法打开系统浏览器，请检查默认浏览器后重试")
		return
	}
	JSON(w, 200, map[string]bool{"opened": true})
}
