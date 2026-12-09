package appdir

import "os"

// Ensure 创建专用应用数据目录，并限制访问权限。调用者应传入 Kitchen Pass 专用目录。
func Ensure(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return privatePath(dir, true)
}

// PrivateFile 将凭据和数据库文件限制为当前用户访问。
func PrivateFile(path string) error { return privatePath(path, false) }
