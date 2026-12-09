package gui

import "net/http"

// approvals 返回本机等待用户确认的普通发送草稿。
func (a *API) approvals(w http.ResponseWriter, r *http.Request) {
	if a.Ops.PendingApprovals == nil {
		JSON(w, 200, []any{})
		return
	}
	JSON(w, 200, a.Ops.PendingApprovals())
}

// approve 仅接受本机同源界面的明确决定，不接受无 Origin 的程序调用。
func (a *API) approve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+r.Host {
		fail(w, 403, "需要本机界面确认")
		return
	}
	var body struct {
		Allow *bool `json:"allow"`
	}
	if Decode(w, r, &body) != nil || body.Allow == nil {
		fail(w, 400, "无效审批决定")
		return
	}
	if a.Ops.DecideApproval == nil {
		fail(w, 503, "审批不可用")
		return
	}
	if *body.Allow && (a.Ops.ConfirmApproval == nil || !a.Ops.ConfirmApproval(r.Context(), r.PathValue("id"))) {
		fail(w, 403, "用户未在原生窗口确认发送")
		return
	}
	if err := a.Ops.DecideApproval(r.PathValue("id"), *body.Allow); err != nil {
		fail(w, 409, "确认请求已结束")
		return
	}
	a.complete(w, "approval.changed")
}
