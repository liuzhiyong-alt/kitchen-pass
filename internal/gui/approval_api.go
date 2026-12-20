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
		Discussion bool  `json:"discussion"`
		Allow      *bool `json:"allow"`
	}
	if Decode(w, r, &body) != nil || body.Allow == nil {
		fail(w, 400, "无效审批决定")
		return
	}
	// 连续讨论必须使用独立的原生确认，不能降级为普通单次授权。
	if body.Discussion {
		if !*body.Allow || a.Ops.ApproveDiscussion == nil || a.Ops.ApproveDiscussion(r.Context(), r.PathValue("id")) != nil {
			fail(w, 403, "未开启连续讨论，请检查草稿是否过期或已取消")
			return
		}
		a.complete(w, "approval.changed")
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

// retryApproval 只允许本机同源用户对过期且未尝试发送的草稿发起新审批。
func (a *API) retryApproval(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+r.Host {
		fail(w, 403, "需要本机界面操作")
		return
	}
	if a.Ops.RetryApproval == nil || a.Ops.RetryApproval(r.PathValue("id")) != nil {
		fail(w, 409, "该草稿已处理或不可重新审批")
		return
	}
	a.complete(w, "approval.changed")
}

// stopDiscussion 只接受本机同源撤销，不允许通过空 ID 批量操作。
func (a *API) stopDiscussion(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.Header.Get("Origin") != "http://"+r.Host || id == "" || a.Ops.StopDiscussion == nil {
		fail(w, 403, "需要本机操作")
		return
	}
	a.Ops.StopDiscussion(id)
	a.complete(w, "approval.changed")
}
