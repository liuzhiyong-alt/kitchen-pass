package runner

import "golang.org/x/sys/windows"

// processAlive 以只读查询和同步权限验证进程尚未退出，不终止或修改进程。
func processAlive(pid int) bool {
	if pid <= 0 || int64(pid) > 1<<32-1 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	state, err := windows.WaitForSingleObject(handle, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT)
}
