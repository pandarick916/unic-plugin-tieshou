package tieshou

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/pandarick916/unic-plugin-tieshou/internal/gateway"
	"github.com/pandarick916/unic-plugin-tieshou/internal/logic"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/settings"
)

// ID and Version MUST match spec.toml exactly.
const (
	ID      = "tieshou.assistant"
	Version = "0.1.0"

	actionTimeoutMS = 90000
)

//go:embed settings.schema.json
var schemaJSON []byte

// Plugin adapts the UniClipboard action SDK to the Tieshou AI service.
type Plugin struct {
	host   plugin.Host
	config Config
	client *gateway.Client
}

func New() *Plugin {
	return &Plugin{}
}

// Spec declares static plugin metadata. Every field here must stay in sync
// with spec.toml or the host will reject the startup handshake.
func (*Plugin) Spec() plugin.Spec {
	digest := sha256.Sum256(schemaJSON)
	return plugin.Spec{
		ID:             ID,
		Version:        Version,
		APIVersion:     1,
		Capabilities:   []string{plugin.CapAction},
		SettingsSHA256: hex.EncodeToString(digest[:]),
		Actions:        actionSpecs(),
	}
}

func actionSpecs() []plugin.ActionSpec {
	return []plugin.ActionSpec{
		{
			ID:          "translate",
			Title:       "翻译",
			Icon:        "globe",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementQuickPanel, plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify},
			TimeoutMS:   actionTimeoutMS,
			Cue: &plugin.ActionCueSpec{
				Origins:  []string{"local_system"},
				Priority: 20,
				Match: &plugin.ActionCueMatch{
					Regex:    `(?i)[a-z]{2,}(?:[^a-z0-9]+[a-z]{2,}){3,}`,
					MinBytes: 20,
					MaxBytes: 8000,
				},
			},
		},
		{
			ID:          "summarize",
			Title:       "总结",
			Icon:        "text",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementQuickPanel, plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify},
			TimeoutMS:   actionTimeoutMS,
			Cue: &plugin.ActionCueSpec{
				Origins:  []string{"local_system"},
				Priority: 30,
				Match: &plugin.ActionCueMatch{
					MinBytes: 600,
					MaxBytes: 12000,
				},
			},
		},
		{
			ID:          "polish",
			Title:       "润色",
			Icon:        "edit",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementQuickPanel, plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify},
			TimeoutMS:   actionTimeoutMS,
		},
		{
			ID:          "reply",
			Title:       "写回复",
			Icon:        "send",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementQuickPanel, plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementCue},
			PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify},
			TimeoutMS:   actionTimeoutMS,
			Cue: &plugin.ActionCueSpec{
				Origins:  []string{"local_system"},
				Priority: 40,
				Match: &plugin.ActionCueMatch{
					Regex:    `(?i)(?:\?|？|请问|麻烦|能不能|可以帮|please|could you|can you|would you)`,
					MinBytes: 12,
					MaxBytes: 1200,
				},
			},
		},
		{
			ID:          "extract",
			Title:       "提取要点",
			Icon:        "tag",
			Accepts:     []string{"text"},
			Placements:  []string{plugin.ActionPlacementQuickPanel, plugin.ActionPlacementHistoryItemMenu},
			PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify},
			TimeoutMS:   actionTimeoutMS,
		},
	}
}

func isKnownAction(id string) bool {
	for _, spec := range actionSpecs() {
		if spec.ID == id {
			return true
		}
	}
	return false
}

// Init validates config strictly and constructs the HTTP client. Init never
// performs network I/O; the first action does that.
func (p *Plugin) Init(_ context.Context, host plugin.Host, cfg plugin.Config) error {
	doc, err := settings.Parse(schemaJSON)
	if err != nil {
		return plugin.ErrInvalidConfig
	}
	raw := []byte("{}")
	if cfg != nil {
		raw, err = json.Marshal(cfg)
		if err != nil {
			return plugin.ErrInvalidConfig
		}
	}
	normalized, err := doc.Normalize(raw)
	if err != nil {
		return plugin.ErrInvalidConfig
	}
	var next Config
	if err := json.Unmarshal(normalized, &next); err != nil {
		return plugin.ErrInvalidConfig
	}
	next.GatewayURL = strings.TrimSpace(next.GatewayURL)
	next.License = strings.TrimSpace(next.License)
	client, err := gateway.New(next.GatewayURL, next.License, "")
	if err != nil {
		return plugin.ErrInvalidConfig
	}
	p.host = host
	p.config = next
	p.client = client
	return nil
}

func (*Plugin) Start(context.Context) error { return nil }

func (p *Plugin) Close(context.Context) error {
	p.host = nil
	p.client = nil
	p.config = Config{}
	return nil
}

// Run executes a user-triggered action and commits one new text history item.
// The source text is only sent to the gateway when the user explicitly runs
// the action.
func (p *Plugin) Run(ctx context.Context, c plugin.ActionContext) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.client == nil {
		return plugin.ErrInvalidArgument
	}
	item := c.Item()
	action := c.Action()
	if item.Type != "text" || strings.TrimSpace(item.Text) == "" {
		return plugin.ErrInvalidArgument
	}
	if !isKnownAction(action) {
		return plugin.ErrInvalidArgument
	}
	if logic.LooksLikeSecret(item.Text) {
		p.notify(ctx, "检测到疑似密钥或密码，已停止发送。")
		return plugin.ErrInvalidArgument
	}
	text, err := p.client.Run(ctx, action, item.Text)
	if err != nil {
		p.notify(ctx, errorMessage(err))
		return err
	}
	return c.SetText(text)
}

// notify must use the callback context: the SDK forwards notifications only
// while the current callback is active, using a value carried by ctx.
func (p *Plugin) notify(ctx context.Context, message string) {
	if p.host == nil || message == "" {
		return
	}
	p.host.Notify(ctx, message)
}

func errorMessage(err error) string {
	switch gateway.KindOf(err) {
	case gateway.KindQuotaExhausted:
		return "本月免费额度已用完，可在设置里填入激活码。"
	case gateway.KindRateLimited:
		return "操作太快了，请稍后再试。"
	case gateway.KindTextTooLong:
		return "内容太长，请分段后再试。"
	case gateway.KindUnauthorized:
		return "AI 服务鉴权失败，请重试。"
	default:
		return "AI 服务暂时不可用，请稍后再试。"
	}
}
