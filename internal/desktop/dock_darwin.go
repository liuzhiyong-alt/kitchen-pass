//go:build !headless && darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
static void setDockVisible(int visible) {
 [NSApp setActivationPolicy:visible ? NSApplicationActivationPolicyRegular : NSApplicationActivationPolicyAccessory];
 if (visible) [NSApp activateIgnoringOtherApps:YES];
}
*/
import "C"

// setDockVisible 切换应用激活策略，关窗时移除 Dock 图标而不是退出进程。
func setDockVisible(visible bool) {
	if visible {
		C.setDockVisible(1)
	} else {
		C.setDockVisible(0)
	}
}
