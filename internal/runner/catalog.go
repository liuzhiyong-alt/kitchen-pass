package runner

import (
	"context"
	"errors"
	"os"
)

// Catalog 只提供配置所需的本机元数据，不传递会话正文和模型密钥。
type Catalog struct {
	Projects  []CatalogItem `json:"projects"`
	Threads   []CatalogItem `json:"threads"`
	Models    []CatalogItem `json:"models"`
	Worktrees []CatalogItem `json:"worktrees"`
}

// CatalogItem 中的 ID 来自 T3。模型由 Provider 和 ID 共同确定。
type CatalogItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Model       string `json:"model,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	RuntimeMode string `json:"runtime_mode,omitempty"`
}

// projectInfo 用于检查项目归属、默认模型和根工作副本。
type projectInfo struct {
	ID, Title, WorkspaceRoot string
	ArchivedAt, DeletedAt    string
	DefaultModelSelection    struct{ InstanceID, Model string }
}

// threadInfo 过滤已归档或不可写的会话，固定会话继承原模型和运行权限。
type threadInfo struct {
	ActiveRunID                                                                                      string
	ThreadID, ProjectID, Title, ProviderInstanceID, Model, RuntimeMode, WorktreePath, ParentThreadID string
	Archived, ReadOnly                                                                               bool
	PendingRequestCount                                                                              int
}

// Catalog 不指定项目时只读项目和模型。选定项目后追加其会话及已检出的工作树。
func (r *T3CodeRunner) Catalog(ctx context.Context, projectID string) (Catalog, error) {
	cat := Catalog{Projects: []CatalogItem{}, Threads: []CatalogItem{}, Models: []CatalogItem{}, Worktrees: []CatalogItem{}}
	c, err := r.connect(ctx)
	if err != nil {
		return cat, err
	}
	defer c.close()
	var root string
	args := map[string]any{"limit": 100}
	for {
		var page struct {
			Projects   []projectInfo
			NextCursor *int
		}
		if err := c.tool(ctx, "t3_project_list", args, &page); err != nil {
			return cat, err
		}
		for _, p := range page.Projects {
			if p.ArchivedAt != "" || p.DeletedAt != "" || p.ID == "" {
				continue
			}
			cat.Projects = append(cat.Projects, CatalogItem{ID: p.ID, Name: p.Title, Provider: p.DefaultModelSelection.InstanceID, Model: p.DefaultModelSelection.Model})
			if p.ID == projectID {
				root = p.WorkspaceRoot
			}
		}
		if page.NextCursor == nil {
			break
		}
		if previous, _ := args["cursor"].(int); previous >= *page.NextCursor {
			return cat, errors.New("T3 项目分页游标无效")
		}
		args["cursor"] = *page.NextCursor
	}
	if err := cat.loadModels(ctx, c); err != nil {
		return cat, err
	}
	if projectID == "" {
		return cat, nil
	}
	if root == "" {
		return cat, errors.New("找不到所选 T3 项目")
	}
	if err := cat.loadThreads(ctx, c, projectID); err != nil {
		return cat, err
	}
	// T3 的工作树工具必须指定会话。空项目仍可用根工作副本或新建工作树。
	if len(cat.Threads) > 0 {
		if err := cat.loadTrees(ctx, c, root); err != nil {
			return cat, err
		}
	}
	return cat, nil
}

// loadModels 读取 T3 公布的可选模型，保留同名模型所属实例。
func (cat *Catalog) loadModels(ctx context.Context, c *mcpClient) error {
	var data struct {
		Providers []struct {
			ProviderInstanceID string
			Models             []struct{ ID, Label string }
		}
	}
	if err := c.tool(ctx, "orchestrator_capabilities", map[string]any{}, &data); err != nil {
		return err
	}
	for _, p := range data.Providers {
		for _, m := range p.Models {
			label := m.Label
			if label == "" {
				label = m.ID
			}
			cat.Models = append(cat.Models, CatalogItem{ID: m.ID, Name: label, Provider: p.ProviderInstanceID})
		}
	}
	return nil
}

// loadThreads 仅允许选择目标项目内的顶级可写会话。
func (cat *Catalog) loadThreads(ctx context.Context, c *mcpClient, projectID string) error {
	for cursor := 0; ; {
		var page struct {
			Threads    []threadInfo
			NextCursor *int
		}
		if err := c.tool(ctx, "t3_thread_list", map[string]any{"projectId": projectID, "limit": 100, "cursor": cursor, "includeSubagents": false}, &page); err != nil {
			return err
		}
		for _, t := range page.Threads {
			if t.ProjectID != projectID || t.ThreadID == "" || t.Archived || t.ReadOnly || t.ParentThreadID != "" {
				continue
			}
			cat.Threads = append(cat.Threads, CatalogItem{ID: t.ThreadID, Name: t.Title, Model: t.Model, Provider: t.ProviderInstanceID, RuntimeMode: t.RuntimeMode, Workspace: t.WorktreePath})
		}
		if page.NextCursor == nil {
			return nil
		}
		if *page.NextCursor <= cursor {
			return errors.New("T3 会话分页游标无效")
		}
		cursor = *page.NextCursor
	}
}

// loadTrees 去掉根工作副本和未检出的分支，使用完整路径作为绑定标识。
func (cat *Catalog) loadTrees(ctx context.Context, c *mcpClient, root string) error {
	for cursor := 0; ; {
		var page struct {
			Refs       []struct{ Name, WorktreePath string }
			NextCursor *int
		}
		if err := c.tool(ctx, "t3_worktree_list", map[string]any{"threadId": cat.Threads[0].ID, "limit": 100, "cursor": cursor}, &page); err != nil {
			return err
		}
		for _, ref := range page.Refs {
			if ref.WorktreePath != "" && !sameCheckout(ref.WorktreePath, root) {
				cat.Worktrees = append(cat.Worktrees, CatalogItem{ID: ref.WorktreePath, Name: ref.Name})
			}
		}
		if page.NextCursor == nil {
			return nil
		}
		if *page.NextCursor <= cursor {
			return errors.New("T3 工作树分页游标无效")
		}
		cursor = *page.NextCursor
	}
}

// sameCheckout 比较本机目录身份，兼容 macOS 将 /tmp 解析到 /private/tmp 的差异。
func sameCheckout(left, right string) bool {
	if left == right {
		return true
	}
	a, err := os.Stat(left)
	if err != nil {
		return false
	}
	b, err := os.Stat(right)
	return err == nil && os.SameFile(a, b)
}
