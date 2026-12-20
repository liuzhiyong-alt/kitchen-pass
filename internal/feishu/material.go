package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/xuri/excelize/v2"
)

const maxResource = 6 << 20

// limitedHTTP 在 SDK 将响应读入内存前限制大小，远端未声明长度时也生效。
type limitedHTTP struct{ client *http.Client }
type limitedBody struct {
	io.Reader
	io.Closer
}

// Do 保留原始请求的超时和禁止跳转策略。
func (h limitedHTTP) Do(req *http.Request) (*http.Response, error) {
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body = limitedBody{io.LimitReader(resp.Body, maxResource+1), resp.Body}
	return resp, nil
}

// Resource 仅下载原消息绑定的飞书附件，不访问消息正文里的任意地址。
func (c *Client) Resource(ctx context.Context, msg, key, kind string) ([]byte, error) {
	if !validID(msg) || !validID(key) || (kind != "image" && kind != "file") {
		return nil, errors.New("附件标识无效")
	}
	r, err := larkcore.Request(ctx, &larkcore.ApiReq{HttpMethod: http.MethodGet, ApiPath: "/open-apis/im/v1/messages/" + msg + "/resources/" + key, QueryParams: larkcore.QueryParams{"type": {kind}}, SupportedAccessTokenTypes: []larkcore.AccessTokenType{larkcore.AccessTokenTypeTenant}}, c.config)
	if err != nil || r.StatusCode != 200 || len(r.RawBody) == 0 || strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		return nil, errors.New("无法读取飞书附件，请检查机器人资源权限")
	}
	if len(r.RawBody) > maxResource {
		return nil, errors.New("附件超过 6 MiB")
	}
	return r.RawBody, nil
}

// Material 保存限量的可读文本或原始图像，不在磁盘落地。
type Material struct {
	Text  string
	Image []byte
}

// ReadMaterial 只解析文本、工作簿与可识别的图片，不执行宏或公式。
func (c *Client) ReadMaterial(ctx context.Context, e Event) (Material, error) {
	var info struct {
		Key   string `json:"file_key"`
		Name  string `json:"file_name"`
		Image string `json:"image_key"`
	}
	if json.Unmarshal([]byte(e.Content), &info) != nil {
		return Material{}, errors.New("附件描述无效")
	}
	if e.MessageType == "image" {
		info.Key = info.Image
	}
	data, err := c.Resource(ctx, e.MessageID, info.Key, e.MessageType)
	if err != nil {
		return Material{}, err
	}
	switch http.DetectContentType(data) {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return Material{Text: "原话题图片", Image: data}, nil
	}
	if e.MessageType == "file" {
		switch strings.ToLower(path.Ext(info.Name)) {
		case ".txt", ".md", ".csv", ".markdown":
			if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
				return Material{Text: info.Name + "\n" + excerpt(string(data), 8000)}, nil
			}
		case ".xlsx":
			s, err := workbook(data)
			return Material{Text: info.Name + "\n" + s}, err
		}
	}
	return Material{}, errors.New("无法解析附件，请使用 UTF-8 TXT、MD、CSV、XLSX 或 PNG、JPEG、GIF、WebP")
}

// workbook 流式读取前三张工作表的前 100 行和 32 列，限制压缩包展开量。
func workbook(data []byte) (string, error) {
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 32 << 20, UnzipXMLSizeLimit: 16 << 20})
	if err != nil {
		return "", errors.New("工作簿损坏、加密或展开后过大")
	}
	defer book.Close()
	var out strings.Builder
	for i, name := range book.GetSheetList() {
		if i >= 3 || out.Len() >= 16000 {
			out.WriteString("（其余内容已截断）")
			break
		}
		fmt.Fprintln(&out, "工作表", name)
		rows, err := book.Rows(name)
		if err != nil {
			return "", errors.New("无法读取工作表")
		}
		for n := 0; rows.Next(); n++ {
			if n >= 100 || out.Len() >= 16000 {
				out.WriteString("（其余行已截断）")
				break
			}
			cols, err := rows.Columns()
			if err != nil {
				rows.Close()
				return "", errors.New("无法读取工作表单元格")
			}
			if len(cols) > 32 {
				cols = append(cols[:32], "（其余列已截断）")
			}
			out.WriteString(excerpt(strings.Join(cols, "\t"), 1200) + "\n")
		}
		rows.Close()
		if rows.Error() != nil {
			return "", errors.New("无法完整读取工作表")
		}
	}
	return excerpt(out.String(), 8000), nil
}

// excerpt 标出截断，避免模型将片段视为完整文档。
func excerpt(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i] + "（已截断）"
		}
		n--
	}
	return s
}

var documentLink = regexp.MustCompile(`https://[A-Za-z0-9.-]+/(?:docx|wiki|sheets)/[A-Za-z0-9_-]+(?:\?[A-Za-z0-9_=&%-]+)?`)

// DocumentLinks 只收集官方域名的云文档地址，外部链接保持普通文本。
func DocumentLinks(text string) []string {
	var links []string
	for _, link := range documentLink.FindAllString(text, 8) {
		if _, _, err := documentToken(link); err == nil {
			links = append(links, link)
		}
	}
	return links
}

// readSheet 仅使用平台返回的工作表编号，读取所选工作表的有限区域。
func (c *Client) readSheet(ctx context.Context, token, raw string) (string, error) {
	var meta struct {
		Data struct {
			Sheets []struct {
				ID    string `json:"sheet_id"`
				Title string
			}
		}
	}
	if err := c.call(ctx, "sheet metadata", "GET", "/open-apis/sheets/v3/spreadsheets/"+token+"/sheets/query", nil, nil, &meta); err != nil {
		return "", err
	}
	u, _ := url.Parse(raw)
	for _, sheet := range meta.Data.Sheets {
		if !validID(sheet.ID) || u.Query().Get("sheet") != "" && sheet.ID != u.Query().Get("sheet") {
			continue
		}
		var result struct {
			Data struct{ ValueRange struct{ Values [][]any } }
		}
		if err := c.call(ctx, "read sheet", "GET", "/open-apis/sheets/v2/spreadsheets/"+token+"/values/"+sheet.ID+"!A1:Z100", url.Values{"valueRenderOption": {"FormattedValue"}}, nil, &result); err != nil {
			return "", err
		}
		return sheet.Title + " A1:Z100\n" + sheetRows(result.Data.ValueRange.Values), nil
	}
	return "", errors.New("没有可读取的工作表")
}

// sheetRows 去掉空行与行尾空格子，保留实际行号及内部空列。
func sheetRows(rows [][]any) string {
	var out strings.Builder
	for i, row := range rows {
		for len(row) > 0 && row[len(row)-1] == nil {
			row = row[:len(row)-1]
		}
		if len(row) == 0 {
			continue
		}
		data, _ := json.Marshal(row)
		fmt.Fprintf(&out, "%d %s\n", i+1, data)
	}
	return excerpt(out.String(), 8000)
}
