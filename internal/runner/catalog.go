package runner

import (
	"context"
	"errors"
	"os"
	"time"
)

// Catalog 只提供配置所需的本机元数据，不传递会话正文和模型密钥。
type Catalog struct {
	ModelWarning string        `json:"model_warning,omitempty"`
	Projects     []CatalogItem `json:"projects"`
	Threads      []CatalogItem `json:"threads"`
	Models       []CatalogItem `json:"models"`
	Worktrees    []CatalogItem `json:"worktrees"`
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

// Catalog 为原有调用者保留完整目录，模型暂不可用时返回可操作的目标及提示。
func (r *T3CodeRunner) Catalog(ctx context.Context, projectID string) (Catalog, error) {
	cat, err := r.CatalogTargets(ctx, projectID)
	if err != nil {
		return cat, err
	}
	models, err := r.CatalogModels(ctx)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return cat, ctx.Err()
		}
		cat.ModelWarning = "模型列表暂时不可用，请稍后刷新"
	} else {
		cat.Models = models.Models
	}
	return cat, nil
}

// CatalogTargets 读取项目及所选项目的会话和工作树，不依赖模型服务。
func (r *T3CodeRunner) CatalogTargets(ctx context.Context, projectID string) (Catalog, error) {
	return r.readCatalog(ctx, 6*time.Second, "项目和会话", func(ctx context.Context, cat *Catalog, c *mcpClient) error {
		return cat.loadTargets(ctx, c, projectID)
	})
}

// CatalogModels 为模型发现单独设置时限，避免阻塞使用项目默认模型的操作。
func (r *T3CodeRunner) CatalogModels(ctx context.Context) (Catalog, error) {
	return r.readCatalog(ctx, 2*time.Second, "模型列表", func(ctx context.Context, cat *Catalog, c *mcpClient) error {
		return cat.loadModels(ctx, c)
	})
}

// readCatalog 只重试一次短暂连接故障。每次重建连接及分页结果，避免重复候选。
func (r *T3CodeRunner) readCatalog(ctx context.Context, limit time.Duration, label string, load func(context.Context, *Catalog, *mcpClient) error) (Catalog, error) {
	for attempt := 0; ; attempt++ {
		cat := Catalog{Projects: []CatalogItem{}, Threads: []CatalogItem{}, Models: []CatalogItem{}, Worktrees: []CatalogItem{}}
		child, cancel := context.WithTimeout(ctx, limit)
		c, err := r.connect(child)
		if err == nil {
			err = load(child, &cat, c)
			c.close()
		}
		cancel()
		if err == nil {
			return cat, nil
		}
		if ctx.Err() != nil {
			return Catalog{}, ctx.Err()
		}
		if !errors.Is(err, ErrUnavailable) && !errors.Is(err, context.DeadlineExceeded) {
			if errors.Is(err, ErrReadOnlyUnavailable) || errors.Is(err, errProjectMissing) {
				return Catalog{}, err
			}
			return Catalog{}, errors.New("无法读取 T3 " + label + "，请检查连接和访问权限后刷新")
		}
		if attempt > 0 {
			return Catalog{}, errors.New("T3 " + label + "暂时没有响应，请稍后刷新")
		}
	}
}

var errProjectMissing = errors.New("找不到所选 T3 项目，请刷新后重新选择")

// loadTargets 完整读取项目分页，确认项目有效后才查询其下的会话。
func (cat *Catalog) loadTargets(ctx context.Context, c *mcpClient, projectID string) error {
	var root string
	args := map[string]any{"limit": 100}
	for {
		var page struct {
			Projects   []projectInfo
			NextCursor *int
		}
		if err := c.tool(ctx, "t3_project_list", args, &page); err != nil {
			return err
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
			return errors.New("T3 项目分页游标无效")
		}
		args["cursor"] = *page.NextCursor
	}
	if projectID == "" {
		return nil
	}
	if root == "" {
		return errProjectMissing
	}
	if err := cat.loadThreads(ctx, c, projectID); err != nil {
		return err
	}
	// T3 的工作树工具必须指定会话。空项目仍可用根工作副本或新建工作树。
	if len(cat.Threads) > 0 {
		if err := cat.loadTrees(ctx, c, root); err != nil {
			return err
		}
	}
	return nil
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
