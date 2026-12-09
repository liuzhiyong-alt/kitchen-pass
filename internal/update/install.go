package update

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const maxExtractedSize uint64 = 1 << 30
const maxArchiveEntries = 10000
const bundleName = "Kitchen Pass.app"

// canInstall 检查安装目标是否正常及同级目录能否创建暂存目录。
func canInstall(exe string) bool {
	target, err := installTarget(exe)
	if err != nil {
		return false
	}
	st, err := os.Lstat(target)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".kitchen-pass-probe-")
	if err != nil {
		return false
	}
	_ = os.Remove(stage)
	return true
}

// install 将包复制到安装目标同卷，重新校验后才进行平台替换。
func install(ctx context.Context, exe, pkg string, a Asset, restart func() error) error {
	target, err := installTarget(exe)
	if err != nil {
		return err
	}
	if !canInstall(exe) {
		return errors.New("当前安装位置不可替换")
	}
	dir, err := os.MkdirTemp(filepath.Dir(target), ".kitchen-pass-update-")
	if err != nil {
		return err
	}
	// 平台回滚失败时保留暂存目录，以免误删仅存的旧版本。
	preserve := false
	defer func() {
		if !preserve {
			_ = os.RemoveAll(dir)
		}
	}()
	local := filepath.Join(dir, "package")
	if err = copyPackage(pkg, local, a); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	preserve, err = replaceInstalled(ctx, target, local, dir, restart)
	return err
}

// copyPackage 只将校验成功的字节交给平台安装逻辑。
func copyPackage(src, dst string, a Asset) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("暂存包不是普通文件")
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	err = verifiedCopy(out, f, a, nil)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	return errors.Join(err, closeErr)
}

// extractBundle 仅解包到新建目录内，拒绝路径越界、符号链接、特殊文件及过量解压。
func extractBundle(archive, dir string) (string, error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return "", err
	}
	defer z.Close()
	if len(z.File) > maxArchiveEntries {
		return "", errors.New("应用压缩包文件过多")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var total uint64
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) || (name != bundleName && !strings.HasPrefix(name, bundleName+"/")) {
			return "", errors.New("应用压缩包路径不合法")
		}
		if f.UncompressedSize64 > maxExtractedSize-total {
			return "", errors.New("应用压缩包解压大小超限")
		}
		total += f.UncompressedSize64
		if f.Mode().IsDir() {
			if err = root.MkdirAll(name, 0755); err != nil {
				return "", err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return "", errors.New("不允许应用压缩包含有链接或特殊文件")
		}
		if name == bundleName+"/Contents/MacOS/kitchen-pass" && f.Mode().Perm()&0111 == 0 {
			return "", errors.New("应用主程序不可执行")
		}
		if err = root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return "", err
		}
		if err = extractFile(root, name, f); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"Contents/Info.plist", "Contents/MacOS/kitchen-pass"} {
		st, e := root.Stat(bundleName + "/" + name)
		if e != nil || !st.Mode().IsRegular() {
			return "", fmt.Errorf("应用缺少 %s", name)
		}
	}
	return filepath.Join(dir, bundleName), nil
}

// extractFile 按 ZIP 声明大小限制实际解压量，独占创建以拒绝重复文件。
func extractFile(root *os.Root, name string, f *zip.File) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	perm := os.FileMode(0644)
	if f.Mode().Perm()&0111 != 0 {
		perm = 0755
	}
	w, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, io.LimitReader(r, int64(f.UncompressedSize64)+1))
	closeErr := w.Close()
	if err != nil {
		return err
	}
	if n != int64(f.UncompressedSize64) {
		return errors.New("应用解压大小不一致")
	}
	return closeErr
}
