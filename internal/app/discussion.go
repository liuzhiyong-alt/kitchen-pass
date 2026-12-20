package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// discussionScope 仅由受信入站身份和本机配置生成，不从模型文本解析接收人。
type discussionScope struct {
	App, Chat, Root, Thread, Peer, Name string
	Binding                             [32]byte
}

// Discussion 临时授权保存在本机内存。重启、撤销、结论或次数用完后恢复逐条确认。
type Discussion struct {
	ID        string `json:"id"`
	Peer      string `json:"peer"`
	Title     string `json:"title"`
	Remaining int    `json:"remaining"`
	Until     int64  `json:"until_ms"`
	scope     discussionScope
	active    bool
}

// discussionTarget 只允许已存草稿主动向本轮发送者追问。反馈和结论由对端只收录，不触发下一轮。
func discussionTarget(cfg config.Config, r bridge.Reply) (discussionScope, bool) {
	text := strings.TrimSpace(r.Content)
	ask := strings.HasPrefix(text, "【追问】")
	if !ask && !strings.HasPrefix(text, "【反馈】") && !strings.HasPrefix(text, "【结论】") {
		return discussionScope{}, false
	}
	if r.Guard || r.DraftID == 0 || len(r.MentionUserIDs) > 0 || !validOpenID(r.PeerBot) || r.PeerBot == cfg.Feishu.BotOpenID || len([]rune(text)) > 1200 {
		return discussionScope{}, false
	}
	name := ""
	for _, member := range cfg.Feishu.Colleagues {
		if member.BotOpenID != r.PeerBot {
			continue
		}
		if name != "" || member.BotName == "" {
			return discussionScope{}, false
		}
		name = member.BotName
	}
	if name == "" {
		return discussionScope{}, false
	}
	raw, _ := json.Marshal([]any{cfg.Processing, cfg.Feishu, cfg.Runner, cfg.Guard})
	return discussionScope{r.AppID, r.ChatID, r.RootMessageID, r.ThreadID, r.PeerBot, name, sha256.Sum256(raw)}, ask
}

// DecideDiscussion 仅在原生对话框明确授权后消费待审批请求。授权次数包含首次，沿用已有轮次上限。
func (a *Approvals) DecideDiscussion(id string) error {
	a.mu.Lock()
	p, ok := a.pending[id]
	if !ok || !time.Now().Before(p.deadline) || p.DiscussionPeer == "" || p.limit < 2 || p.scope.Peer == "" {
		a.mu.Unlock()
		return errors.New("该请求不支持连续讨论或已过期")
	}
	if a.discussions == nil {
		a.discussions = make(map[string]Discussion)
	}
	a.discussions[p.scope.Thread] = Discussion{id, p.DiscussionPeer, p.Title, p.limit, time.Now().Add(30 * time.Minute).UnixMilli(), p.scope, false}
	delete(a.pending, id)
	p.decision <- true
	a.mu.Unlock()
	a.changed()
	return nil
}

// discussionID 只为同一应用、配置、话题和对端的下一条回复提供授权编号。
func (a *Approvals) discussionID(s discussionScope, initial string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.discussions[s.Thread]
	if !ok || (!d.active && initial != d.ID) || d.scope != s || d.Until <= time.Now().UnixMilli() || d.Remaining < 1 {
		return ""
	}
	return d.ID
}

// consumeDiscussion 在即将发送时复查撤销和时限，发送结果不明时也不返还次数。
func (a *Approvals) consumeDiscussion(p sendPlan) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.discussions[p.scope.Thread]
	if !ok || d.ID != p.grant || d.scope != p.scope || d.Until <= time.Now().UnixMilli() || d.Remaining <= 0 {
		return false
	}
	d.active = true
	d.Remaining--
	if !p.ask || d.Remaining == 0 {
		delete(a.discussions, d.scope.Thread)
	} else {
		a.discussions[d.scope.Thread] = d
	}
	return true
}

// Discussions 向总览返回仍有效的本机授权。
func (a *Approvals) Discussions() []Discussion {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Discussion{}
	for key, d := range a.discussions {
		if d.Until <= time.Now().UnixMilli() {
			delete(a.discussions, key)
			continue
		}
		out = append(out, d)
	}
	return out
}

// StopDiscussion 撤销单个授权。空编号仅用于本机配置变化时收回全部授权。
func (a *Approvals) StopDiscussion(id string) {
	a.mu.Lock()
	for key, d := range a.discussions {
		if id == "" || d.ID == id {
			delete(a.discussions, key)
		}
	}
	a.mu.Unlock()
	a.changed()
}

// DiscussionNotice 在原生确认中说明对端、时限、次数和撤销办法。
func (p Approval) DiscussionNotice() string {
	return fmt.Sprintf("同意这次发送，并在本话题与 %s 自动讨论 30 分钟，含本次最多 %d 次。追问会提及对方，本机发出反馈或结论后停止。可在总览随时停止。\n%s", p.DiscussionPeer, p.limit, p.Target)
}

// StopTopic 话题被暂停或结束时同步撤销，之后恢复话题也需要重新授权。
func (a *Approvals) StopTopic(id string) {
	a.mu.Lock()
	_, ok := a.discussions[id]
	delete(a.discussions, id)
	a.mu.Unlock()
	if ok {
		a.changed()
	}
}

// startTrusted 首次讨论复用已在本机确认的信任，同一话题只允许一个自动回复对象。
func (a *Approvals) startTrusted(p sendPlan) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !p.trusted || !p.first || p.limit <= 0 || p.scope.Peer == "" || a.draining {
		return false
	}
	if a.discussions == nil {
		a.discussions = make(map[string]Discussion)
	}
	if _, exists := a.discussions[p.scope.Thread]; exists {
		return false
	}
	a.discussions[p.scope.Thread] = Discussion{ID: p.approvalID, Peer: p.scope.Name, Title: p.title, Remaining: p.limit, Until: time.Now().Add(30 * time.Minute).UnixMilli(), scope: p.scope}
	return true
}

// StopPeer 仅在原对端反馈已入库后结束本次讨论，其他机器人不能撤销该授权。
func (a *Approvals) StopPeer(thread, peer string) {
	a.mu.Lock()
	d, ok := a.discussions[thread]
	if ok && d.scope.Peer == peer {
		delete(a.discussions, thread)
	}
	a.mu.Unlock()
	if ok {
		a.changed()
	}
}

// StopTrusted 撤销该群与对端的连续授权，其他协作不受影响。
func (a *Approvals) StopTrusted(t config.Trust) {
	a.mu.Lock()
	for thread, d := range a.discussions {
		if d.scope.App == t.App && d.scope.Chat == t.Chat && d.scope.Peer == t.Peer {
			delete(a.discussions, thread)
		}
	}
	a.mu.Unlock()
	a.changed()
}
