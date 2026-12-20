//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

var noticeMu sync.Mutex
var noticeService *notifications.NotificationService

// Notify 仅在桌面窗口运行后按需初始化系统通知，不影响协作事件 ACK。通知正文不包含私人消息。
func Notify(title, body string) error {
	return NotifyTopic(title, body, "")
}

// NotifyTopic 只将随机编号交给系统。话题标识仅保存在本进程内。
func NotifyTopic(title, body, threadID string) error {
	if active.Load() == nil {
		return nil
	}
	noticeMu.Lock()
	defer noticeMu.Unlock()
	if noticeService == nil {
		service := notifications.New()
		if err := application.InvokeSyncWithError(func() error { return service.ServiceStartup(context.Background(), application.ServiceOptions{}) }); err != nil {
			return err
		}
		service.OnNotificationResponse(func(r notifications.NotificationResult) {
			if r.Error == nil && r.Response.ActionIdentifier == notifications.DefaultActionIdentifier && Show() {
				application.InvokeAsync(func() {
					if w, ok := application.Get().Window.GetByName("main"); ok {
						w.ExecJS(noticeScript(r.Response.ID))
					}
				})
			}
		})
		noticeService = service
	}
	allowed, err := noticeService.CheckNotificationAuthorization()
	if err != nil {
		return err
	}
	if !allowed {
		allowed, err = noticeService.RequestNotificationAuthorization()
		if err != nil || !allowed {
			return err
		}
	}
	id := rand.Text()
	if threadID != "" {
		noticeTargets.Lock()
		// 仅保留近期通知，过期记录回到总览。
		if len(noticeTargets.threads) >= 128 {
			delete(noticeTargets.threads, noticeTargets.order[0])
			noticeTargets.order = noticeTargets.order[1:]
		}
		noticeTargets.threads[id] = threadID
		noticeTargets.order = append(noticeTargets.order, id)
		noticeTargets.Unlock()
	}
	return noticeService.SendNotification(notifications.NotificationOptions{ID: id, Title: title, Body: body})
}

// noticeTargets 将系统回调与本地话题关联，避免响应处理和系统通知服务共用锁。
var noticeTargets = struct {
	sync.Mutex
	threads map[string]string
	order   []string
}{threads: make(map[string]string)}

// noticeScript 用 JSON 字符串传入外部话题 ID，避免将消息标识当成脚本指令。
func noticeScript(id string) string {
	noticeTargets.Lock()
	thread := noticeTargets.threads[id]
	noticeTargets.Unlock()
	if thread == "" {
		return "setView('overview')"
	}
	quoted, _ := json.Marshal(thread)
	return "resetTopicFilters();setView('activity');openTopic(" + string(quoted) + ")"
}
