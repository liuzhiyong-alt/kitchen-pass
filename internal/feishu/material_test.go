package feishu

import (
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// TestSheetRows 确保空白表格不会挤掉后续资料，保留内部空列。
func TestSheetRows(t *testing.T) {
	got := sheetRows([][]any{{nil, nil}, {"南厅", nil, 36, nil}, {nil}})
	if got != "2 [\"南厅\",null,36]\n" {
		t.Fatal(got)
	}
}

// TestDocumentLinks 外部地址及仿冒域名不能触发资料下载。
func TestDocumentLinks(t *testing.T) {
	links := DocumentLinks("https://x.feishu.cn/docx/Test1 https://feishu.cn.bad.test/wiki/X https://example.org/docx/X https://a.larksuite.com/sheets/T?sheet=X")
	if len(links) != 2 || links[0] != "https://x.feishu.cn/docx/Test1" || !strings.HasSuffix(links[1], "?sheet=X") {
		t.Fatal(links)
	}
}

// TestWorkbookLimits 实际创建工作簿，检查边界、坏文件和截断提示。
func TestWorkbookLimits(t *testing.T) {
	b := excelize.NewFile()
	defer b.Close()
	for k, v := range map[string]string{"A1": "南厅", "AF100": "末列", "AG100": "越界", "A101": "越界"} {
		if err := b.SetCellStr("Sheet1", k, v); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := b.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	v, err := workbook(buf.Bytes())
	if err != nil || !strings.Contains(v, "南厅") || !strings.Contains(v, "末列") || strings.Contains(v, "越界") || !strings.Contains(v, "已截断") {
		t.Fatal(v, err)
	}
	if _, err := workbook([]byte("broken")); err == nil {
		t.Fatal("损坏的工作簿被接受")
	}
}
