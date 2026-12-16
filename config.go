package tieshou

//go:generate go run ./cmd/schema settings.schema.json

// Config is the plugin's user-facing configuration. The gateway URL is an
// advanced setting; the license field is optional until the user buys Pro.
type Config struct {
	GatewayURL string `json:"gateway_url" title:"AI 服务地址" description:"一般无需修改。" required:"true" default:"\"http://127.0.0.1:8787\"" order:"1" group:"高级"`
	License    string `json:"license" title:"激活码" description:"购买后把激活码粘贴到这里，重启服务生效。" default:"\"\"" order:"2" group:"账户"`
}
