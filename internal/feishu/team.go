package feishu

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// BotInfo 是当前应用机器人的公开身份。
type BotInfo struct {
	OpenID string `json:"open_id"`
	Name   string `json:"app_name"`
}

// Group 是机器人已加入的群，Mode 区分普通群和话题群。
type Group struct {
	ChatID string `json:"chat_id"`
	Name   string `json:"name"`
	Mode   string `json:"chat_mode"`
}

// Member 是群中的人或机器人，Type 为 user/app，ID 为 open_id。
type Member struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// TestResult 返回已实际验证的机器人信息及群列表，不推断尚未调用的权限。
type TestResult struct {
	Bot    BotInfo
	Groups []Group
}

// Test 验证应用凭证、机器人信息及拉群权限，不发消息。
func (c *Client) Test(ctx context.Context) (TestResult, error) {
	var result TestResult
	var response struct {
		Bot BotInfo `json:"bot"`
	}
	if err := c.call(ctx, "bot info", http.MethodGet, "/open-apis/bot/v3/info", nil, nil, &response); err != nil {
		return result, err
	}
	if response.Bot.OpenID == "" {
		return result, errors.New("feishu: missing bot open ID")
	}
	result.Bot = response.Bot
	groups, err := c.ListGroups(ctx)
	result.Groups = groups
	return result, err
}

// ListGroups 分页返回机器人已加入的群，不返回单聊。
func (c *Client) ListGroups(ctx context.Context) ([]Group, error) {
	groups, err := collectPages(ctx, url.Values{"page_size": {"100"}}, 0, func(ctx context.Context, q url.Values) (page[Group], error) {
		var r struct {
			Data page[Group] `json:"data"`
		}
		err := c.call(ctx, "list groups", http.MethodGet, "/open-apis/im/v1/chats", q, nil, &r)
		return r.Data, err
	})
	if err != nil {
		return nil, err
	}
	result := make([]Group, 0, len(groups))
	for _, g := range groups {
		if g.Mode != "p2p" {
			result = append(result, g)
		}
	}
	return result, nil
}

// ListMembers 拉取群内用户和机器人，任一权限不足时返回错误而非伪造完整通讯录。
func (c *Client) ListMembers(ctx context.Context, chatID string) ([]Member, error) {
	if !validID(chatID) {
		return nil, errors.New("feishu: invalid chat ID")
	}
	users, err := collectPages(ctx, url.Values{"page_size": {"100"}, "member_id_type": {"open_id"}}, 0, func(ctx context.Context, q url.Values) (page[Member], error) {
		var r struct {
			Data page[struct {
				ID   string `json:"member_id"`
				Name string `json:"name"`
			}] `json:"data"`
		}
		err := c.call(ctx, "list members", http.MethodGet, "/open-apis/im/v1/chats/"+chatID+"/members", q, nil, &r)
		p := page[Member]{HasMore: r.Data.HasMore, PageToken: r.Data.PageToken}
		for _, u := range r.Data.Items {
			p.Items = append(p.Items, Member{ID: u.ID, Name: u.Name, Type: "user"})
		}
		return p, err
	})
	if err != nil {
		return nil, err
	}
	bots, err := collectPages(ctx, url.Values{"page_size": {"100"}}, 0, func(ctx context.Context, q url.Values) (page[Member], error) {
		type bot struct {
			ID   string `json:"open_id"`
			Name string `json:"bot_name"`
		}
		var r struct {
			Data struct {
				page[bot]
				Bots []bot `json:"bots"`
			} `json:"data"`
		}
		err := c.call(ctx, "list chat bots", http.MethodGet, "/open-apis/bot/v4/chats/"+chatID+"/bots", q, nil, &r)
		p := page[Member]{HasMore: r.Data.HasMore, PageToken: r.Data.PageToken}
		for _, b := range append(r.Data.Items, r.Data.Bots...) {
			p.Items = append(p.Items, Member{ID: b.ID, Name: b.Name, Type: "app"})
		}
		return p, err
	})
	if err != nil {
		return nil, err
	}
	return append(users, bots...), nil
}
