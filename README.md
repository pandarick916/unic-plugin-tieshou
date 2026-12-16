# 贴手 Tieshou — UniClipboard 的 AI 粘贴动作

复制任何文字，点一下，结果直接回到剪贴板，再按 `Ctrl+V`。

五个动作：**翻译 / 总结 / 润色 / 写回复 / 提取要点**。不聊天、不写 prompt、不切换 App。

> 状态：G0 技术验证完成，尚未发布给普通用户。
> 真实模型质量评测、公网网关、安装包与付费测试仍是下一步。

## 工作方式

1. 用户在 UniClipboard 里复制文字（剪贴板历史照常工作）。
2. 强信号时，桌面 Cue 浮出 ≤3 个动作；所有动作也一直在 Quick Panel 和历史右键动作里。
3. 用户点击动作 → 插件把这一条文字 HTTPS 发给配置的 AI 网关 → 结果作为 `origin=action` 的新历史条目返回。
4. 在 Quick Panel / 历史动作里，宿主按 `PostActions: ["copy","notify"]` 自动复制结果；Cue 路径会复制需要宿主补丁（见下）。

Cue 信号（不会对每次复制都弹）：

| 动作 | Cue 条件（字节） |
|---|---|
| 翻译 | ≥4 个英文单词，20–8000 字节，本地复制 |
| 总结 | 600–12000 字节，本地复制 |
| 写回复 | 问号/“请问/麻烦/please/could you…”等，12–1200 字节，本地复制 |
| 润色、提取要点 | 不弹 Cue，留在 Quick Panel 与右键动作 |

## 安装（开发版）

需要 UniClipboard（G0 验证宿主 commit `6616484ce408c454a205f5a3006b3a0b12945742`）和 Go 1.27+：

```powershell
$env:UNIC_HOME='C:\u\unic-profile'
unic init --fresh
unic plugin install https://github.com/pandarick916/unic-plugin-tieshou --ref main --build --enable
```

Cue 的本地复制触发需要配置：

```toml
[desktop.cue]
allow_local_copy = true

[plugins.instances."tieshou.assistant"]
enabled = true
cue_allow_local_copy = true
```

插件设置：

| 设置 | 默认 | 说明 |
|---|---|---|
| `gateway_url` | `http://127.0.0.1:8787` | 正式使用前改成公网 HTTPS 网关地址 |
| `license` | 空 | 购买后填入激活码；一个码可绑定配置的设备数 |

## 隐私

- 只有用户点击动作时，当前这一条正文才发给网关；不读历史、不在后台发送。
- 网关不保存正文；插件本地先拦截明显密钥（`sk-`、`ghp_`、私钥块、JWT、引号内 password 等）。
- 插件私有目录只存一个匿名设备 token（`tieshou-state.json`）。
- 插件日志/错误不包含剪贴板正文。

## 当前必要宿主补丁

官方宿主在本次验证的 commit 上，**Cue 触发路径不执行 `PostActions: copy`**：结果进了历史，但剪贴板仍是原文。Quick Panel / 历史动作路径则正常。
为此需要宿主补丁 `../patches/0001-cue-apply-post-action.patch`（补丁尚未提交上游）。没有该补丁时，Cue 仍会显示、点击后会生成历史结果，但需要用户去历史里找结果。

成功/失败提示也需要宿主把插件的 `Host.Notify` 接到桌面通知。官方当前 commit 尚未接；带 `patches/0002-plugin-notify.patch` 的宿主构建已经接通（服务发事件、桌面通知服务展示）。插件侧同时修正了 `Host.Notify` 的调用上下文（commit `28d369c`），否则 SDK 会丢弃通知。

## 开发

```sh
go generate ./...     # 改了 config.go 后，更新 settings.schema.json，并把打印出的 sha 写回 spec.toml
go test ./...         # 单元 + 真实子进程 RPC（内部 mock 网关）
go build ./cmd/unic-plugin-tieshou
```

测试覆盖：设置 schema 漂移、manifest/spec 一致性、Init 严格校验、密钥拦截、Cue 信号、真实子进程 Action、本地网关客户端（bootstrap/401 重试/额度/状态持久化）。

## 已知缺口

- 真实 LLM 还没接（当前 Cue/动作联调用的是本地 mock provider）。
- 成功/失败通知只有在带宿主通知补丁的构建里才会显示；官方当前 commit 尚未接 `PluginNotify`。插件已修复 `Host.Notify` 的上下文传递，并在 E2E 测试中验证失败提示能到达宿主。
- 尚未发布预编译 6 平台产物与插件市场条目；目前需 `--build`。
- Cue 中多动作时的布局/截图需在真实用户环境再看一次。
- 公网网关、服务器、域名等待部署资源。
- 许可证待确认：本仓库沿用官方 Go 模板的 MIT LICENSE；但插件编译时引入的 UniClipboard SDK 源码属于 AGPL-3.0 宿主仓库。正式分发/收费前需要一次针对插件与 SDK 边界的法务确认。
