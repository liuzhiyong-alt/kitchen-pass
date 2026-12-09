//go:build desktop_smoke && !headless && windows

package main

import (
	"context"
	"fmt"
	"os"
	"time"
	"unsafe"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"golang.org/x/sys/windows"
)

const smokeTitle = "Kitchen Pass · 仅本机对话框测试"

// confirmDialogs 仅操作当前离线烟测进程内指定测试标题的原生对话框，不接入业务、发送或更新。
func confirmDialogs() {
	for _, tc := range []struct {
		button uintptr
		allow  bool
	}{{7, false}, {6, true}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		done := make(chan bool, 1)
		go func() {
			done <- desktop.ConfirmAction(ctx, "仅本机对话框测试", "仅验证原生按钮，不执行任何操作。", "测试确认")
		}()
		var dialog windows.HWND
		waitFor("native confirmation dialog", func() bool { dialog = findTestDialog(); return dialog != 0 })
		user32 := windows.NewLazySystemDLL("user32.dll")
		message := user32.NewProc("SendMessageW")
		getItem := user32.NewProc("GetDlgItem")
		// DM_GETDEFID 验证操作系统的实际默认按钮 ID 为 IDNO。
		defaultID, _, _ := message.Call(uintptr(dialog), 0x0400, 0, 0)
		if defaultID&0xffff != 7 {
			fail(fmt.Sprintf("默认按钮不是拒绝: %d", defaultID&0xffff))
		}
		button, _, _ := getItem.Call(uintptr(dialog), tc.button)
		if button == 0 {
			fail("没有找到测试按钮")
		}
		message.Call(button, 0x00f5, 0, 0) // BM_CLICK 仅点击本烟测进程的测试按钮。
		select {
		case got := <-done:
			if got != tc.allow {
				fail(fmt.Sprintf("按钮返回 %t，预期 %t", got, tc.allow))
			}
		case <-ctx.Done():
			fail("原生确认未返回")
		}
		cancel()
		fmt.Printf("native confirmation: choice=%t default=No PASS\n", tc.allow)
	}
	// 取消原始请求后，已经显示的测试窗口不能再授权，也不能叠加第二个确认框。
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		done <- desktop.ConfirmAction(ctx, "仅本机对话框测试", "仅验证取消，不执行任何操作。", "测试确认")
	}()
	var dialog windows.HWND
	waitFor("native cancellation dialog", func() bool { dialog = findTestDialog(); return dialog != 0 })
	cancel()
	select {
	case got := <-done:
		if got {
			fail("取消请求被批准")
		}
	case <-time.After(time.Second):
		fail("取消未返回")
	}
	blocked, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if desktop.ConfirmAction(blocked, "仅本机对话框测试", "不应显示第二个窗口", "测试确认") {
		fail("重复确认未被拒绝")
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	button, _, _ := user32.NewProc("GetDlgItem").Call(uintptr(dialog), 7, 0, 0)
	if button == 0 {
		fail("取消后的测试按钮不存在")
	}
	user32.NewProc("SendMessageW").Call(button, 0x00f5, 0, 0)
	waitFor("cancelled dialog closed", func() bool { return findTestDialog() == 0 })
	fmt.Println("native confirmation: cancellation PASS")
}

// findTestDialog 严格按本进程 PID、原生对话框类与唯一测试标题定位窗口。
func findTestDialog() windows.HWND {
	var found windows.HWND
	titleProc := windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowTextW")
	callback := windows.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		var pid uint32
		_, _ = windows.GetWindowThreadProcessId(hwnd, &pid)
		if pid != uint32(os.Getpid()) {
			return 1
		}
		var class [64]uint16
		_, _ = windows.GetClassName(hwnd, &class[0], int32(len(class)))
		if windows.UTF16ToString(class[:]) != "#32770" {
			return 1
		}
		var title [256]uint16
		titleProc.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		if windows.UTF16ToString(title[:]) == smokeTitle {
			found = hwnd
			return 0
		}
		return 1
	})
	_ = windows.EnumWindows(callback, nil)
	return found
}
