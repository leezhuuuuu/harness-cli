# harness-cli

用 `harness` 在终端调用 Zed 支持的外部 coding agent。你可以在脚本里让 Codex 开始一项任务，在终端续聊，再到 Codex 桌面应用打开同一条对话。CLI 通过 Agent Client Protocol（ACP）启动适配器，拿到 agent 返回的会话 ID。会话正文由原 agent 保存，`harness` 在本机索引 ID、项目目录、标题和更新时间。

[会话示例](#创建并接续第一条会话) · [各 agent 的入口](#各-agent-的入口) · [脚本用法](#脚本与-json-输出) · [使用 Skill](#在-codex-中使用-skill)

## 安装

macOS 或 Linux 上，使用 Go 1.25 或更高版本安装到用户自己的 bin 目录。

```sh
mkdir -p "$HOME/.local/bin"
GOBIN="$HOME/.local/bin" go install github.com/leezhuuuuu/harness-cli/cmd/harness@latest
export PATH="$HOME/.local/bin:$PATH"
harness --version
```

要在新终端里使用，可将 `export PATH` 那一行加入 shell 启动文件。也可以从源码构建，再把生成的 `bin` 目录加入当前终端的 `PATH`。

```sh
git clone https://github.com/leezhuuuuu/harness-cli.git
cd harness-cli
make build
export PATH="$(pwd -P)/bin:$PATH"
harness --help
```

## 创建并接续第一条会话

在要处理的项目目录里执行以下命令。示例使用 Codex，创建和恢复会话时也可以把 `codex` 换成 `claude`、`gemini` 或 `pi`。

```sh
harness doctor codex
harness run codex --cwd "$PWD" "找出项目的启动入口，给出文件路径。"
```

`doctor` 会启动适配器并返回协议和历史能力。首次调用可能需要下载适配器。若 agent 提示需要登录，执行 `harness auth codex` 查看它提供的方式，再用 `harness auth codex METHOD` 选择返回的 ID，或按该 agent 的原生登录流程操作。

`run` 在终端打印 `Session codex-acp  …`，随后输出回答。复制完整 ID，即可在另一个终端继续。忘记 ID 时，回到项目目录运行 `harness sessions codex --cwd "$PWD"`。

```sh
sid='替换为刚才的完整会话ID'
harness history codex "$sid"
harness resume codex "$sid" "沿着刚才的入口，指出它调用的第一个模块。"
harness locate codex "$sid"
harness open codex "$sid" --app
```

`history` 回放对话，`resume` 在同一条历史上追加一轮。`locate` 显示原生启动参数或桌面链接，方便核对。`open --app` 打开对应的桌面会话，`open` 打开原生终端程序。两种入口的可用性见下方适配表。

### 交互、中断与恢复

- **连续对话**　运行 `harness chat codex --cwd "$PWD"`。每行发送一轮，整个交互复用同一进程。输入 `/exit` 或在空提示符按 `Ctrl+D` 正常结束。
- **中断当前一轮**　在运行 `harness` 的终端按 `Ctrl+C`。CLI 向 agent 发送 `session/cancel` 并退出，退出码为 `130`。在 `chat` 中，这也会结束当前前台命令。
- **回到原对话**　运行 `harness chat codex --session "$sid"` 继续多轮交互，或用 `resume` 只追加一轮。新会话在发出首条提示前就会写入索引。若中断的是写文件任务，可先看 `history` 和工作目录，确认该从哪一步继续。
- **设定时限**　例如 `harness run codex --timeout 2m "找出测试入口"`。时限包含启动和等待回复的时间。在 `chat` 中覆盖整个命令。操作因超时取消时退出码为 `124`。

## 找回原生应用或 Zed 中的会话

在创建会话时使用的账号、数据环境和项目目录中操作。`sessions` 默认只查本机索引，速度快，可离线使用。`--sync` 会连接指定 agent，分页导入它能列出的会话元数据。正文在查看 `history` 时由 agent 回放。

```sh
harness sessions claude --sync --cwd "$PWD"
sid='替换为列表中的完整会话ID'
harness history claude "$sid"
harness chat claude --session "$sid"
```

已从原生应用拿到 ID 时，也可直接执行 `harness resume claude "$sid" --cwd "$PWD" "继续上一轮"`。已索引的 ID 默认使用记录中的项目目录。查找时要保留 **agent 和完整 ID**，因为不同 agent 可以返回相同的 ID。Zed 支持历史导入的版本可通过 **Import Threads** 选择同一 agent，查看它提供的会话列表。[Zed 源码、会话映射与实测范围](docs/zed-acp.md)

### 各 agent 的入口

| 命令中使用的名称 | Registry ID | `open` 与原生应用 |
| --- | --- | --- |
| `codex` | `codex-acp` | `codex resume ID`。有效 UUID 支持 `open --app`，通过 `codex://threads/ID` 打开桌面线程 |
| `claude`、`claude-code` | `claude-acp` | `claude --resume ID`。`open --app` 调用 `claude --desktop --resume ID`，需要支持该命令的客户端和桌面登录方式 |
| `gemini` | `gemini` | `gemini --resume ID`。ACP 未提供列表时，`--sync` 调用 Gemini 的 `--list-sessions`，范围为当前项目 |
| `opencode`、`opencode-v2` | `opencode`、`opencode-v2` | `opencode --session ID`。桌面端在同一 OpenCode 服务和项目中查找 |
| `copilot` | `github-copilot-cli` | `copilot --resume=ID` |
| `cursor` | `cursor` | `locate` 检查 ACP 和原生 CLI 的存储。原生存储有同一 ID 时可用 `open`，只有 ACP 记录时用 `history` 或 `resume` |
| `pi` | `pi-acp` | `pi --session FILE`。优先使用适配器维护的会话文件映射，导入的原生会话也可按 Pi ID 打开。原生交接需要 `pi` |
| `pool`、`poolside` | `poolside` | `pool --resume ID` |
| `antigravity` | `antigravity-acp` | `agy --conversation ID` |

`harness agents --refresh` 可查看当前平台在官方 ACP Registry 中的所有条目，也会列出配置的自定义命令。其他条目可使用完整 Registry ID。新建、列举、恢复和桌面交接的支持程度随适配器而异。`doctor` 给出本机版本的 ACP 能力，`locate` 给出具体会话的原生入口。

## 脚本与 JSON 输出

`run` 和 `resume` 接受命令行参数，也能从标准输入读取多行提示（上限 8 MiB）。文本模式将回复写到 stdout，会话 ID 和诊断写到 stderr。加 `--json` 后，`run`、`resume`、`chat`、`history` 输出 JSON Lines，每行一个事件。`sessions --json` 返回一个 JSON 数组。

下面的 POSIX shell 脚本需要 `jq`，第一个参数可指定 agent，默认使用 Codex。它在第一轮成功后才发送第二条提示。如果第一轮失败，仍会打印已经分配的会话 ID，并保留 `harness` 的退出码。

```sh
set -eu
agent=${1:-codex}
events=$(mktemp)
trap 'rm -f "$events"' 0
rc=0
printf '%s\n' '列出项目的测试入口。' |
  harness run "$agent" --cwd "$PWD" --json --timeout 2m >"$events" || rc=$?

if sid=$(jq -ner 'first(inputs | select(.type == "session") | .sessionId)' "$events"); then
  printf 'session=%s\n' "$sid" >&2
else
  [ "$rc" -ne 0 ] || rc=1
fi
[ "$rc" -eq 0 ] || exit "$rc"
harness resume "$agent" "$sid" --timeout 2m "解释刚才列出的第一个入口。"
```

| 事件 | 使用方式 |
| --- | --- |
| `session` | 从 `agent`、`sessionId`、`cwd` 取会话身份。`configOptions` 包含适配器公布的会话选项 |
| `update` | `phase` 区分 `prompt` 和 `history`。原始 ACP 更新位于 `params.update`，可能包含文本、工具调用、消息修订或状态变化 |
| `done` | 一轮提示结束，读取 `stopReason`。正常完成为 `end_turn`。`history` 只请求回放，回放事件可早于 `session` |

脚本还可以保留自己启动的 `harness` 进程 PID，以便在另一处仅中断该任务。完整的流式读取、退出状态和恢复示例见 [Skill 的自动化参考](.agents/skills/harness-cli/references/automation.md)。

## 命令速查

| 命令 | 何时使用 |
| --- | --- |
| `agents [--refresh]` | 查 agent 名称、当前平台分发类型及安装状态 |
| `install AGENT [--refresh]` | 显式安装并固定 Registry 提供的版本。要升级到最新清单中的版本，加 `--refresh` |
| `doctor AGENT` | 实际握手，查看 `protocol`、`list`、`load`、`resume` 和 `authMethods` |
| `auth AGENT [METHOD]` | 列出登录方式，或执行所选的登录流程 |
| `run AGENT [PROMPT]` | 新建会话并执行一轮，省略提示时读取标准输入 |
| `chat AGENT [--session ID]` | 交互式多轮对话，可新建或恢复 |
| `sessions [AGENT] [--cwd DIR]` | 查本机索引。加 `--sync` 时必须指定 agent |
| `history AGENT ID` | 从 agent 回放历史，无需发送提示 |
| `resume AGENT ID [PROMPT]` | 在指定会话追加一轮，省略提示时读取标准输入 |
| `locate AGENT ID` | 查看原始 ID、项目、原生启动命令，以及可用的桌面链接或存储路径 |
| `open AGENT ID [--app]` | 从会话项目目录启动原生 CLI 或支持的桌面应用 |

## 适配器、权限与配置

CLI 优先使用配置中显式指定的 `command`，其次使用 `harness install` 固定的版本，再查找 `PATH` 里已知的 ACP 入口。以上均未找到时，CLI 按需安装 Registry 分发。配置 `"type": "registry"` 可跳过 `PATH` 查找。

二进制包依平台选择，上游提供 SHA-256 时会校验。解包成功后才切换到新安装。`npx` 分发需要 Node.js 和 npm，包会装入独立目录。`uvx` 分发需要 `uvx`，首次启动时解析清单中的包规格。`harness agents --refresh` 更新清单缓存。要预装或更新指定适配器，可执行 `harness install opencode --refresh`。

| 运行选项 | 行为 |
| --- | --- |
| `--permission ask`、`deny`、`allow-once` | 默认 `ask`。标准输入和 stderr 都是终端时询问，否则拒绝。`allow-once` 对该命令内每个适用的 ACP 请求选择单次授权。agent 自身的工具和沙箱遵循原生配置 |
| `--set KEY=VALUE` | 选择适配器公布的模型、模式等选项，可重复传入 |
| `--mcp FILE` | 传入包含 ACP `mcpServers` 数组的 JSON 文件，供 `run`、`chat`、`resume` 或 `history` 使用 |
| `--protocol 1` 或 `--protocol 2` | 固定协议版本。默认先用 v1，适配器明确表示版本不匹配时再协商 v2。v2 以空闲状态通知判断回合完成 |
| `--` | 其后的内容按位置参数处理。提示以 `--` 开头时可用 `harness run codex -- '--help 这个参数做什么？'` |

默认配置在 `~/.config/harness-cli/config.json`，遵循 `XDG_CONFIG_HOME`。`--config FILE` 优先于 `HARNESS_CONFIG`，两者都能指向 Zed 的 JSONC 设置文件，读取其中的 `agent_servers`。将下例保存为 `config.json`，即可把 `PATH` 中的 Gemini 注册为 `team-gemini`。

```json
{
  "agent_servers": {
    "team-gemini": {
      "type": "custom",
      "command": "gemini",
      "args": ["--acp"],
      "native": ["gemini", "--resume", "{sessionId}"]
    }
  }
}
```

用 `harness doctor team-gemini --config ./config.json` 验证。可用 `env` 指定子进程环境，`native` 和 `desktop` 都接受 argv 数组。`{sessionId}` 和 `{cwd}` 逐个参数替换，可保留路径中的空格。

`HARNESS_HOME` 控制本地索引 `sessions.db`、注册表缓存和托管安装的位置，默认是 `$XDG_DATA_HOME/harness-cli` 或 `~/.local/share/harness-cli`。切换账号或 agent 自己的数据目录时，可配套使用独立的 `HARNESS_HOME`，以便区分各环境的会话索引。

## 常见问题

| 遇到的情况 | 如何处理 |
| --- | --- |
| `doctor` 成功，`run` 仍提示认证 | `doctor` 检查握手。用 `auth AGENT` 查看登录方式，核对原生 agent 正在使用的账号 |
| 原生应用里有对话，`sessions` 查不到 | 在原项目运行 `sessions AGENT --sync --cwd "$PWD"`。若该 agent 缺少列举能力，可用已知原生 ID 和原工作目录直接尝试 `history` 或 `resume` |
| `doctor` 显示 `resume: false` | 对 ACP v1，`history` 回放需要 `load`，续聊可以使用 `resume` 或 `load`。因此 `load: true` 也能按原 ID 续聊 |
| `open --app` 提示缺少入口 | 查看 `locate AGENT ID --json` 的 `desktopUrl`、`desktop`、`native` 和 `note`。有 `native` 时可用 `open`，支持 ACP 恢复时可继续用 `resume` |
| 输出了一部分就超时或中断 | 根据退出码区分超时（`124`）和信号中断（`130`）。从 `session` 事件或 `sessions` 取回 ID，用 `history` 确认已完成的部分，再决定后续提示 |

## 在 Codex 中使用 Skill

仓库内置 Skill，指导编码助手选择适配器、保存会话 ID、判断一轮是否完成，并在原生应用中找回会话。在本仓库中打开 Codex，即可输入下面的请求。[harness-cli Skill](.agents/skills/harness-cli/SKILL.md)

> 用 $harness-cli 查找 Claude 在当前项目的会话，列出 ID 和标题。

要在其他项目中使用同一份 Skill，可在本仓库根目录执行一次以下命令（macOS/Linux）。软链接会随这份仓库的更新生效。使用 Skill 的环境需能在 `PATH` 中找到 `harness`。[Codex 本地 Skill 目录](https://learn.chatgpt.com/docs/build-skills#where-codex-loads-local-skills)

```sh
mkdir -p "$HOME/.agents/skills"
ln -s "$(pwd -P)/.agents/skills/harness-cli" "$HOME/.agents/skills/"
```

## 开发与验证

```sh
make build   # 生成 bin/harness
make test    # 运行单元与集成测试
make check   # go vet 与竞态测试
make bench   # 一万条会话索引中的按 ID 查找基准
```

集成测试会启动独立的 ACP 子进程，可在没有模型账号的环境运行。真实适配器验证、原生会话对应关系、平台覆盖和性能测量见 [验证记录](docs/zed-acp.md#验证记录)。
