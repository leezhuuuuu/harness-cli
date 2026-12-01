---
name: harness-cli
description: 通过 harness-cli 调用用户选定的外部 coding agent（如 Codex、Claude Code、Gemini 或 Pi），在项目中建立、查找、续接或中断 ACP 会话，以及在对应的原生 CLI 或桌面应用中打开同一条历史。
---

# Harness CLI

用终端程序 `harness` 操作外部 agent。根据请求确定 agent、目标项目和是否要接续已有会话。指定 `--cwd` 时使用用户要处理的项目目录。可用 `harness --version` 确认 CLI 已就绪。[安装说明](https://github.com/leezhuuuuu/harness-cli#安装)

## 选择会话

- **新任务**　用 `harness run "$agent" --cwd "$project" --json -- "$prompt"`。持续读取 stdout，收到 `session` 事件就保存 `agent`、`sessionId` 和 `cwd`。需要由用户直接进行多轮交流时，启动 `harness chat "$agent" --cwd "$project"`。
- **已有 ID**　确认 `sid` 是完整的非空 ID 后，用 `harness resume "$agent" "$sid" --json -- "$prompt"` 追加一轮。已入索引的 ID 默认使用原工作目录。从其他客户端拿到的 ID 可显式传 `--cwd "$project"`。用户要交互续聊时用 `harness chat "$agent" --session "$sid"`。
- **只有项目、标题或上一轮内容**　先用 `harness sessions "$agent" --cwd "$project" --json` 查本机索引。如果要找的是原生应用或 Zed 创建的会话、索引中缺失，再加 `--sync`。按返回的完整 ID 和项目匹配，必要时用 `harness history "$agent" "$sid"` 核对内容。若仍有多个相符项，展示候选 ID 和标题供选择。
- **仅查看或交接**　`history` 读取正文，无需发提示。`harness locate "$agent" "$sid" --json` 返回可用入口。请求打开原生终端时用 `open`，请求打开桌面时，在 `desktopUrl` 或 `desktop` 有值的情况下用 `open --app`。Pi 的 `native` 可能含映射后的文件路径，Cursor 可能只返回 ACP 存储信息，按 `note` 和实际字段处理。

同一个 ID 可出现在多个 agent 下，续聊要沿用原 agent 和数据环境。若恢复失败，核对完整 ID、原目录、账号与能力后向用户说明原因。另建会话会产生新的历史，需要用户有新建的意图。

## 执行一轮并判断结果

用 `--json` 时逐行解析完整事件，stderr 单独处理。`update` 是过程通知。对 `run` 和 `resume`，检查 `done` 事件的 `stopReason` 是否为 `end_turn`，并读取进程退出码确认整条命令成功。`chat` 的每一轮各有 `done`，直到退出交互才结束进程。回放历史可以先收到 `update`，再收到 `session`。

在终端按 `Ctrl+C`，或在脚本中向本次启动的 **harness 子进程 PID** 发 `SIGINT`，会取消正在进行的一轮并退出。`130` 表示中断，`124` 表示超时。给下一次调用保留原会话 ID。若上一轮可能写过文件，先看历史和项目实际状态，再决定从哪一步继续。用户明确要求停止时，只报告停止结果和可用于恢复的 ID。

非交互执行时默认拒绝 ACP 工具授权请求。需要人工逐项决定时，在真实终端使用 `--permission ask`。按用户授予的范围选择权限，`allow-once` 会对本次命令中的每个适用请求选择单次允许。

要在脚本中持续读事件、保存进程 PID 或处理中断后的状态，使用[自动化参考](references/automation.md)。

## 适配器能力与登录

`harness agents --json` 列出注册表中的 Registry ID 和配置文件中的自定义 agent。需要最新清单时加 `--refresh`。`harness doctor "$agent"` 实际启动适配器，返回协议版本、`list`、`load`、`resume` 和 `authMethods`。

- `list` 决定能否通过 ACP 导入列表。Gemini 还可在原项目用 `sessions gemini --sync --cwd "$project"` 调用其原生列表。
- ACP v1 用 `load` 回放历史，续聊可使用 `resume` 或 `load`。若两者都缺失，给出该适配器的实际限制。
- 遇到认证错误，用 `harness auth "$agent"` 列出方法，按返回的 `id` 或 `methodId` 选择登录方式。终端或浏览器交互由账号使用者完成。模型与模式选项按适配器公布的值传给 `--set`。
