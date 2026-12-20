package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// sendImages 只向当前已验证的本机 T3 上传图片。附件工具不支持请求去重，提交不明时绝不重试。
func (c *mcpClient) sendImages(ctx context.Context, r TurnRequest, args map[string]any, result *TurnResponse) error {
	if r.FreshContext {
		return errors.New("固定会话的全新上下文暂不支持图片，请选择续聊或新建会话")
	}
	var attachments []map[string]any
	var pending []string
	defer func() {
		if len(pending) == 0 {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, id := range pending {
			_ = c.tool(cleanup, "t3_attachment_discard", map[string]any{"attachmentId": id}, &struct{}{})
		}
	}()
	for i, image := range r.Images {
		mime := http.DetectContentType(image)
		ext := map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/gif": "gif", "image/webp": "webp"}[mime]
		if ext == "" || len(image) > 6<<20 || i >= 4 {
			return errors.New("图片格式或大小不支持")
		}
		meta := map[string]any{"type": "image", "mimeType": mime, "name": fmt.Sprintf("topic-%d.%s", i+1, ext), "sizeBytes": len(image)}
		var upload struct{ AttachmentID, RelativeURL, UploadURL string }
		if err := c.tool(ctx, "t3_attachment_prepare_upload", map[string]any{"upload": meta}, &upload); err != nil {
			return err
		}
		if upload.AttachmentID == "" {
			return errors.New("T3 未返回图片编号")
		}
		pending = append(pending, upload.AttachmentID)
		target := upload.RelativeURL
		if target == "" {
			target = upload.UploadURL
		}
		if err := c.uploadImage(ctx, target, mime, image); err != nil {
			return err
		}
		meta["id"] = upload.AttachmentID
		attachments = append(attachments, meta)
	}
	pending = nil
	// 新会话在同一启动请求中携带附件，保留受监督权限、模型、工作区和请求编号。
	if r.ThreadID == "" {
		args["attachments"] = attachments
		return c.tool(ctx, "t3_thread_launch", args, result)
	}
	return c.tool(ctx, "t3_thread_send_attachments", map[string]any{"threadId": r.ThreadID, "message": r.Prompt, "attachments": attachments}, result)
}

// uploadImage 仅向相同协议、地址和端口提交原始文件，禁止跟随外部重定向。
func (c *mcpClient) uploadImage(ctx context.Context, target, mime string, data []byte) error {
	origin, _ := url.Parse(c.endpoint)
	u, err := origin.Parse(target)
	if err != nil || target == "" || u.Scheme != origin.Scheme || u.Host != origin.Host || u.User != nil || !strings.HasPrefix(u.Path, "/") {
		return errors.New("T3 上传地址无效")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(data))
	if err != nil {
		return errors.New("图片请求创建失败")
	}
	req.Header.Set("Content-Type", mime)
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("T3 图片上传连接失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("T3 图片上传失败（HTTP %d）", resp.StatusCode)
	}
	return nil
}
