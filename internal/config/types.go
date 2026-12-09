// Package config 保存本地配置与独立密钥，并提供脱敏团队配置交换。
package config

const (
	ModeFull            = "full"
	ModeMCPOnly         = "mcp-only"
	DefaultSystemPrompt = "你正在参与飞书团队协作，只允许只读查证。不得修改代码、文件、数据库或外部系统，不执行发布；需要变更或存在不确定性时，请说明证据并交由双方人类拍板。若本机缺少相关项目或数据，可通过 T3 Code 原生 Linked Environments 查证，仍须遵守只读约束。"
)

// Config 是 config.json 的持久化结构，不包含密钥。
type Config struct {
	Version   int          `json:"version"`
	Mode      string       `json:"mode"`
	Listening bool         `json:"listening"`
	MCP       MCPConfig    `json:"mcp"`
	Feishu    FeishuConfig `json:"feishu"`
	Runner    RunnerConfig `json:"runner"`
	Guard     GuardConfig  `json:"guard"`
	UI        UIConfig     `json:"ui"`
	Update    UpdateConfig `json:"update"`
}

// MCPConfig 是本地 MCP 服务的监听配置。
type MCPConfig struct {
	Bind string `json:"bind"`
	Port int    `json:"port"`
}

// FeishuConfig 保存本机机器人身份、协作群及团队通讯录。
type FeishuConfig struct {
	BotName       string       `json:"bot_name"`
	BotOpenID     string       `json:"bot_open_id"`
	AllowedGroups []GroupEntry `json:"allowed_groups"`
	Colleagues    []Colleague  `json:"colleagues"`
}

// GroupEntry 表示一个协作群的白名单开关。
type GroupEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// Colleague 关联团队成员的人类及机器人身份。
type Colleague struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Aliases    []string `json:"aliases"`
	BotOpenID  string   `json:"bot_open_id"`
	UserOpenID string   `json:"user_open_id"`
	BotName    string   `json:"bot_name"`
}

// RunnerConfig 保存执行后端类型；T3Port 为零且 T3Origin 为空时自动探测。
type RunnerConfig struct {
	Type     string `json:"type"`
	T3Port   int    `json:"t3_port"`
	T3Origin string `json:"t3_origin"`
}

// GuardConfig 定义话题轮次、执行超时及附加协作提示词。
type GuardConfig struct {
	MaxBotTurns    int    `json:"max_bot_turns"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	SystemPrompt   string `json:"system_prompt"`
}

// UIConfig 保存外观、导航及桌面行为偏好。
type UIConfig struct {
	Theme           string `json:"theme"`
	Navigation      string `json:"navigation"`
	AutoStart       bool   `json:"auto_start"`
	ReduceMotion    bool   `json:"reduce_motion"`
	CheckBeforeQuit bool   `json:"check_before_quit"`
}

// UpdateConfig 保存更新策略及可选下载地址。
type UpdateConfig struct {
	AutoCheck     bool   `json:"auto_check"`
	AutoDownload  bool   `json:"auto_download"`
	AutoRestart   bool   `json:"auto_restart"`
	MirrorPrefix  string `json:"mirror_prefix"`
	CustomFeedURL string `json:"custom_feed_url"`
}

// Secrets 仅写入 secrets.json，不能参与团队配置导出。
type Secrets struct {
	AppID           string `json:"app_id"`
	AppSecret       string `json:"app_secret"`
	UserAccessToken string `json:"user_access_token,omitempty"`
	RefreshToken    string `json:"refresh_token,omitempty"`
}

// TeamConfig 是可以在成员之间交换的白名单和通讯录。
type TeamConfig struct {
	AllowedGroups []GroupEntry `json:"allowed_groups"`
	Colleagues    []Colleague  `json:"colleagues"`
}

// Default 返回首次启动时的配置值。
func Default() Config {
	return Config{
		Version: 1, Mode: ModeFull, Listening: true,
		MCP:    MCPConfig{Bind: "127.0.0.1", Port: 18900},
		Feishu: FeishuConfig{AllowedGroups: []GroupEntry{}, Colleagues: []Colleague{}},
		Runner: RunnerConfig{Type: "t3-code"},
		Guard:  GuardConfig{MaxBotTurns: 4, TimeoutSeconds: 300, SystemPrompt: DefaultSystemPrompt},
		UI:     UIConfig{Theme: "light", Navigation: "side", AutoStart: true, CheckBeforeQuit: true},
		Update: UpdateConfig{AutoCheck: true, AutoDownload: true},
	}
}
