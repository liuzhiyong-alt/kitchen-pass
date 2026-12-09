//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"context"
	"crypto/rand"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

var noticeMu sync.Mutex
var noticeService *notifications.NotificationService

// Notify 仅在桌面窗口运行后按需初始化系统通知，不影响协作事件 ACK。通知正文不包含私人消息。
func Notify(title, body string) error {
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
						w.ExecJS("setView('activity')")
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
	return noticeService.SendNotification(notifications.NotificationOptions{ID: rand.Text(), Title: title, Body: body})
}
