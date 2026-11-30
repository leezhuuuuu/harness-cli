# harness-cli

用一个终端命令调用 Zed 支持的外部 coding agent，并在原生工具里继续同一条会话。`harness` 通过 ACP 连接实际的 agent 进程，沿用它自己的登录、项目目录和历史存储。本地索引保留 agent 名称、原始会话 ID、目录、标题和更新时间。

## 安装

需要 Go 1.25 或更高版本。从仓库根目录构建，或通过 Go 安装到自己的 bin 目录。

```sh
make build
./bin/harness --help

go install github.com/leezhuuuuu/harness-cli/cmd/harness@latest
```

## 从 CLI 切回原生应用

```sh
harness run codex --cwd "$PWD" "解释这个项目的入口"
harness sessions codex
# 把第一行命令输出到 stderr 的会话 ID 赋给 sid
sid='替换为实际会话ID'
harness locate codex "$sid"
harness open codex "$sid" --app
```

`run` 把回复写到 stdout，把完整会话 ID 写到 stderr。`open --app` 使用 Codex 桌面深链打开指定线程。`open` 默认启动对应的原生终端程序，并切换到会话原来的目录。Claude Code 的 `--app` 使用官方 Desktop 接续命令。

从原生工具切回 CLI 时，可以导入历史，也可以直接提供原生 ID 和原工作目录。

```sh
harness sessions claude --sync --cwd "$PWD"
sid='替换为上面列表中的会话ID'
harness history claude "$sid"
harness resume claude "$sid" "继续上一轮"
harness chat claude --session "$sid"
```

## 命令

| 命令 | 用途 |
| --- | --- |
| `agents [--refresh]` | 浏览官方 Registry 和自定义 agent，查看当前平台的分发方式及安装状态 |
| `install AGENT [--refresh]` | 安装并固定注册表版本。带 `--refresh` 时先获取最新清单 |
| `doctor AGENT` | 实际启动适配器，显示协议版本、身份、历史能力和登录方式 |
| `auth AGENT [METHOD]` | 列出登录方式，或运行选定的登录流程 |
| `run AGENT PROMPT` | 创建会话并执行一轮，也接受管道输入 |
| `chat AGENT [--session ID]` | 复用一个进程进行多轮对话，输入 `/exit` 结束 |
| `sessions [AGENT] [--cwd DIR]` | 查本地索引。`--sync` 按所选 agent 分页导入，可重复执行 |
| `history AGENT ID` | 从 agent 回放指定会话 |
| `resume AGENT ID PROMPT` | 在指定会话追加一轮，默认使用索引中的工作目录 |
| `locate AGENT ID` | 显示项目、原始 ID、原生启动参数，以及已知的桌面链接或存储文件 |
| `open AGENT ID [--app]` | 从原工作目录启动原生 CLI 或支持的桌面应用 |

```sh
harness agents --refresh
harness doctor pi
harness auth cursor
harness install opencode --refresh
harness chat opencode --set model=provider/model
printf '%s\n' '总结当前改动' | harness run gemini --json --timeout 2m
```

## Harness 和会话对应关系

| 名称 | Registry ID | 原生入口或发现方式 |
| --- | --- | --- |
| Codex | `codex-acp` | `codex resume ID`，桌面端 `codex://threads/ID` |
| Claude Code | `claude-acp` | `claude --resume ID`，桌面端 `claude --desktop --resume ID`，需要相应客户端版本和订阅登录 |
| Gemini CLI | `gemini` | `gemini --resume ID`。若 ACP 未提供列表，`sessions gemini --sync` 调用同一项目的 `--list-sessions` |
| OpenCode | `opencode`、`opencode-v2` | `opencode --session ID`；桌面端在同一服务、项目下查找 |
| GitHub Copilot CLI | `github-copilot-cli` | `copilot --resume=ID`，别名 `copilot` |
| Cursor | `cursor` | ACP 历史可由 `history`、`resume` 访问。`locate` 检查 ACP 和原生 CLI 存储，只有原生存储含同一 ID 时才启用 `cursor-agent --resume ID` |
| Pi Coding Agent | `pi-acp` | 根据适配器映射运行 `pi --session FILE`；导入的原生会话也可按 Pi ID 恢复。需要同时安装 `pi` |
| Poolside | `poolside` | `pool --resume ID` |
| Google Antigravity | `antigravity-acp` | `agy --conversation ID` |

目录来自动态 Registry。其他条目按正式 ID 运行，例如 `harness doctor goose`。每个 agent 的 `doctor` 都以当前版本的真实握手为准。原生界面能否找到同一 ID 取决于该产品使用的账户、数据目录及服务器。仅提供 ACP 接口的条目仍可通过协议发现和恢复会话；可在配置里登记已确认的原生启动命令。[Zed 源码调查与验证记录](docs/zed-acp.md)

## 配置与运行行为

启动时按顺序使用显式自定义命令、由 `install` 固定的版本、PATH 中已知的 ACP 入口，最后按需安装官方 Registry 的发行包。将 agent 显式设为 `"type": "registry"` 会使用托管版本。平台二进制按清单校验 SHA-256（上游提供时），在暂存目录解包后原子切换。npm 包安装到独立目录并直接运行入口文件，uvx 分发在首次运行时解析固定版本。`agents --refresh` 更新注册表缓存。

配置默认位于 `~/.config/harness-cli/config.json`，遵循 `XDG_CONFIG_HOME`。也可用 `HARNESS_CONFIG` 或 `--config FILE` 读取 Zed 的 JSONC `agent_servers`。无须修改 Zed 的设置。

```json
{
  "agent_servers": {
    "my-agent": {
      "type": "custom",
      "command": "/opt/tools/my-agent",
      "args": ["acp"],
      "env": {},
      "native": ["/opt/tools/my-agent", "--resume", "{sessionId}"]
    }
  }
}
```

`native` 和 `desktop` 都是 argv 数组；`{sessionId}` 和 `{cwd}` 在单个参数内替换。`HARNESS_HOME` 可覆盖状态目录，默认使用 `$XDG_DATA_HOME/harness-cli` 或 `~/.local/share/harness-cli`。会话正文由 agent 保管。使用不同的账户或数据目录时，应给对应配置分配独立的 `HARNESS_HOME`。

- `--json` 使 `run`、`resume`、`chat`、`history` 输出 JSON Lines。`session` 含 ID 和配置选项，`update` 保留原始 ACP 通知，`done` 含停止原因。其他查询输出 JSON。
- 默认使用稳定的 ACP v1。若代理明确报告版本不匹配，可协商 v2；也可以用 `--protocol 2` 强制选择预览协议。v2 以 `state_update: idle` 作为本轮完成条件，文本模式在完成时合并修订后的消息。
- `--set KEY=VALUE` 选择适配器声明的模型或模式等选项。`--mcp FILE` 传入适配器支持的 ACP `mcpServers` 数组。
- 默认在交互终端询问单次工具授权，在管道里拒绝。`--permission deny` 和 `--permission allow-once` 可显式选择。此设置处理 agent 发给客户端的权限请求，agent 自身的沙箱和原生许可仍由它管理。命令行客户端使用 agent 自带的文件和终端工具。
- Ctrl-C 与 `--timeout` 会取消在途提示并清理子进程。发生中断时退出码为 130，超时为 124。新建会话在发送首轮提示前即写入索引，失败后仍可按 ID 查询。
- `make check` 运行静态检查和竞态测试。`make bench` 测量一万条索引中按原始 ID 定位会话的耗时。
