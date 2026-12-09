package update

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// zipFixture 生成完全位于测试临时目录内的最小应用归档。
func zipFixture(t *testing.T, extra string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bundle.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	add := func(name string, mode os.FileMode) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, e := z.CreateHeader(h)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte("fixture")); e != nil {
			t.Fatal(e)
		}
	}
	add(bundleName+"/Contents/Info.plist", 0644)
	add(bundleName+"/Contents/MacOS/kitchen-pass", 0755)
	if extra != "" {
		add(extra, mode)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestExtractBundle 验证安全解包的目录边界与普通文件约束。
func TestExtractBundle(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		mode        os.FileMode
		valid       bool
	}{
		{"valid", "", 0, true}, {"outside", "unrelated.txt", 0644, false}, {"link", bundleName + "/Contents/link", os.ModeSymlink | 0777, false}, {"duplicate", bundleName + "/Contents/Info.plist", 0644, false}, {"nested parent", bundleName + "/../invalid", 0644, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := extractBundle(zipFixture(t, tc.extra, tc.mode), dir)
			if (err == nil) != tc.valid {
				t.Fatalf("解包结果：%v", err)
			}
		})
	}
}
