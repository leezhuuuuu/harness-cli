# Zed 如何调用外部 harness，以及会话为什么能找回来

## 从启动到恢复

调查基于 Zed 提交 `cbe7f44373367c98f35bb944001f85cc074eb208`。Zed 读取 ACP Registry，按操作系统、CPU 和 libc 选择二进制分发；没有匹配的目标时可以使用 npm 分发。自定义 agent 则提供命令、参数和环境变量。Zed 启动子进程，用 stdin/stdout 交换逐行 JSON-RPC 消息，单独处理 stderr。核对的 Zed 主线以功能开关启用 v2 协商，常规路径使用 ACP v1。[注册表选择逻辑](https://github.com/zed-industries/zed/blob/cbe7f44373367c98f35bb944001f85cc074eb208/crates/project/src/agent_registry_store.rs#L395) · [启动子进程](https://github.com/zed-industries/zed/blob/cbe7f44373367c98f35bb944001f85cc074eb208/crates/agent_servers/src/acp/transport.rs#L101) · [协议选择](https://github.com/zed-industries/zed/blob/cbe7f44373367c98f35bb944001f85cc074eb208/crates/agent_servers/src/acp.rs#L137)

发起新会话时，客户端先 `initialize`，再把项目绝对路径和 MCP 配置交给 `session/new`。agent 返回它认可的 `sessionId`。后续提示、工具权限请求、输出通知和取消操作都引用这个 ID。v1 的 `session/load` 会回放历史，支持 `session/resume` 的 agent 也可以不回放就继续；v2 使用 `session/resume` 的 `replayFrom` 区分两种行为。[Zed v1 客户端](https://github.com/zed-industries/zed/blob/cbe7f44373367c98f35bb944001f85cc074eb208/crates/agent_servers/src/acp/v1.rs#L1397) · [ACP v1 会话协议](https://agentclientprotocol.com/protocol/v1/session-setup) · [ACP v2 会话协议](https://agentclientprotocol.com/protocol/v2/session-setup)

Zed 的 Import Threads 打开所选 agent，查询其会话列表，沿着 `nextCursor` 取后续页，跳过没有工作目录的条目，去重后将元数据加入侧栏历史。打开导入项时再通过 agent 恢复。反过来，要从原生应用找到这条会话，还需要适配器使用原生数据存储，或者有明确的 ID 映射。ACP 规定了客户端与 agent 共享的 ID，桌面深链和跨产品账号同步由各家产品决定。[分页与去重源码](https://github.com/zed-industries/zed/blob/cbe7f44373367c98f35bb944001f85cc074eb208/crates/agent_ui/src/thread_import.rs#L794) · [Zed 导入操作](https://zed.dev/docs/ai/external-agents#importing-threads)

## 各适配器保存了什么

| Harness | 会话如何对应 | 依据 |
| --- | --- | --- |
| Codex | ACP adapter 调用 Codex app-server 的 `thread/start`，把 `response.thread.id` 作为 ACP ID。读取和恢复时把同一值交回 `threadId`。CLI 和桌面深链都接受这个 ID | [adapter 建立映射](https://github.com/agentclientprotocol/codex-acp/blob/v2.12.1/src/CodexAcpClient.ts#L985) · [Codex 桌面命令](https://developers.openai.com/codex/app/commands) |
| Claude Code | adapter 通过 Claude Agent SDK 的 session API 获取原生列表及 ID，恢复时传入 SDK 的 `resume` 参数。桌面交接依赖 Claude Code 版本、操作系统和登录方式 | [adapter](https://github.com/agentclientprotocol/claude-agent-acp/blob/1762ccff2e61197e6b0e642637488552e87c1dc1/src/v1/acp-agent.ts#L2362) · [Desktop 交接条件](https://code.claude.com/docs/en/desktop#coming-from-the-cli) |
| Gemini CLI | ACP 新会话的 UUID 被传入原生 CLI 配置，恢复时加载项目的历史。0.71.1 的 v1 握手声明 load，未声明 list。原生命令 `--list-sessions` 输出项目内的完整 UUID | [会话管理器](https://github.com/google-gemini/gemini-cli/blob/v0.71.1/packages/cli/src/acp/acpSessionManager.ts) · [原生列表实现](https://github.com/google-gemini/gemini-cli/blob/v0.71.1/packages/cli/src/utils/sessions.ts) |
| OpenCode | ACP 将服务中 session 对象的 ID 作为客户端 ID。使用同一数据源的原生客户端可以导出或继续它。桌面端支持选择同一项目与服务 | [ACP 会话实现](https://github.com/anomalyco/opencode/blob/v2.4.3/packages/cli/src/acp/sessions.ts) · [原生服务说明](https://opencode.ai/docs/cli/) |
| Pi | `pi-acp` 自己分配的 ID 可以和 Pi 文件头里的 ID 不同。adapter 的 `~/.pi/pi-acp/session-map.json` 保存 `sessionId → sessionFile`。`locate` 先查此映射 | [映射结构](https://github.com/svkozak/pi-acp/blob/41fb17a54f4599a0ca4723887cce0f40aaea325a/src/acp/session-store.ts) · [原生会话查找](https://github.com/svkozak/pi-acp/blob/41fb17a54f4599a0ca4723887cce0f40aaea325a/src/acp/pi-sessions.ts) |
| GitHub Copilot CLI | 官方 CLI 自身提供 `--acp`，原生 `--resume=ID` 重开持久化会话。这里使用 Registry 中的 `github-copilot-cli` | [ACP server](https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server) · [原生恢复](https://docs.github.com/en/copilot/how-tos/copilot-cli/use-copilot-cli/work-with-multiple-sessions) |
| Cursor | 发行包的 `src/acp/acp-storage.ts` 把 ACP 会话放在 `acp-sessions/<id>/store.db`，原生 CLI 另有 `chats/<工作目录的 MD5>/<id>/store.db`。本 CLI 按原始 ID 检查两处；ACP 独有的记录可通过 `history`、`resume` 打开。Cursor IDE 侧栏的显示没有保证 | [官方 ACP 文档](https://cursor.com/docs/cli/acp) · [核对的官方分发清单](https://github.com/agentclientprotocol/registry/blob/76bbd0b15d94485c6b9a68229eae0eeb6bba1851/cursor/agent.json) |
| Poolside | `pool acp` 提供会话列表和回放。同版本的 `pool --help` 明确给出 `--resume ID`，不指定 ID 时打开选择器 | [官方 CLI 与会话功能](https://github.com/poolsideai/pool) |
| Google Antigravity | `agy acp` 支持 list/load/resume，原生 `agy --conversation ID` 接受会话 ID | [ACP 文档](https://antigravity.google/docs/ide/extensions/acp) · [原生恢复参数](https://antigravity.google/docs/cli/commands/resume) |

## 验证记录

2026-12-01 在 Apple Silicon macOS 上检查官方公共 Registry，当时有 46 个条目，当前平台可解析为 24 个二进制、20 个 npm 和 2 个 uvx 分发。Zed 此提交读取 binary 和 npx，本实现还处理 Registry 定义的 uvx。注册表会更新；`harness agents --refresh` 给出当前结果。[Registry 格式](https://github.com/agentclientprotocol/registry/blob/76bbd0b15d94485c6b9a68229eae0eeb6bba1851/FORMAT.md) · [Zed 分发类型](https://github.com/zed-industries/zed/blob/cbe7f44373367c98f35bb944001f85cc074eb208/crates/project/src/agent_registry_store.rs#L651)

| 实际运行的 agent | 核对的结果 |
| --- | --- |
| Codex ACP 2.12.1，Codex CLI 0.172.0 | 使用真实服务创建会话。Codex 桌面端按 ID 读出首轮，原生 `codex exec resume` 读取前一轮并追加回复。CLI 分页导入找到了该 ID，回放读到原生追加内容。v2 在同一会话完成另一轮 |
| Antigravity CLI 1.5.18（全局安装复查时为 1.5.20） | 使用真实服务完成 ACP 首轮，独立的原生 `agy --conversation` 读回上一轮的标记 |
| Claude ACP 0.113.0、Gemini CLI 0.71.1、Copilot CLI 1.0.117、OpenCode 2.4.3、Pi ACP 0.0.35 | 使用真实适配器和原生存储，模型端连接本机测试 HTTP 服务。Claude、Gemini、Copilot 和 Pi 的原生程序按 ID 或映射文件继续同一会话。OpenCode 原生 `session export` 返回同一 ID 及首轮正文；Gemini 的原生列表导入也通过 |
| Cursor 2026.11.22、Poolside 1.0.16 | 真实握手返回 list、load 能力。当前机器未登录这两家，`session/new` 返回认证要求。尚未验证这两个产品的带账号对话 |
| fast-agent-acp 0.10.66 | 实际使用 uvx 分发启动并完成 ACP v1 握手。binary、npm 两条托管安装路径分别用 Poolside 和 Codex 完成安装后握手 |
| 其他 Registry 条目 | 使用各条目声明的分发与启动参数。逐个供应商的登录及模型回复不在本次实测范围内 |

项目内的回归测试启动独立 ACP 子进程，覆盖新建、跨进程续聊、历史回放、同 ID 跨 agent 隔离、分页循环、权限往返、管道输入、超时取消和错误帧。安装测试覆盖校验失败回滚和压缩包路径越界。索引基准在 Apple M4 上针对一万条记录执行实际打开数据库、按键查询和关闭的完整过程，三次结果为 **52–62 µs/次**。在另一组完整命令测试中，预热文件缓存后，对一万条记录中的同一 ID 启动 60 个独立的 `harness locate --json` 进程，端到端中位数为 **4.57 ms**，P95 为 **5.10 ms**。两组测量均不含模型调用。

在 macOS arm64 上执行了 `go vet ./...` 和 `go test -race ./...`。同一源码构建的五组测试在 Linux amd64 上以普通用户身份全部通过。Windows amd64 完成交叉编译，尚未做原生运行验证。发布后还从 GitHub 重新执行了 `go install github.com/leezhuuuuu/harness-cli/cmd/harness@latest`，安装产物返回版本 `0.1.0`。
