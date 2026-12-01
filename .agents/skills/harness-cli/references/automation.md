# 脚本中的会话与中断

为每次 `run` 或 `resume` 保存独立的 stdout 事件流，诊断留在 stderr。需要在任务结束前中断时，记录刚启动的 `harness` 进程 PID。会话 ID 可以跨进程复用，PID 的有效期只到该进程退出。

## 运行一轮并保留事件

下面是 POSIX shell 脚本，需要 `harness` 和 `jq`。可以将它保存为 `turn.sh`，用 `sh turn.sh pi "$PWD" '找出测试入口'` 新建会话。第四个参数可传入原 ID，在同一条会话中执行下一轮。子进程在非交互环境运行，命令会把本轮 PID 和临时事件文件路径打印到 stderr。

```sh
#!/bin/sh
set -eu
if [ "$#" -lt 3 ] || [ "$#" -gt 4 ]; then
  echo 'usage: sh turn.sh AGENT PROJECT PROMPT [SESSION_ID]' >&2
  exit 2
fi
agent=$1
project=$2
prompt=$3
if [ "$#" -eq 4 ]; then
  set -- resume "$agent" "${4:?SESSION_ID 不能为空}"
else
  set -- run "$agent"
fi

events=$(mktemp)
harness "$@" --cwd "$project" --json --timeout 10m -- "$prompt" </dev/null >"$events" &
pid=$!
printf 'harness_pid=%s events=%s\n' "$pid" "$events" >&2

rc=0
wait "$pid" || rc=$?
[ "$rc" -eq 0 ] || exit "$rc"
jq -ne 'any(inputs; .type == "done" and .stopReason == "end_turn")' "$events" >/dev/null
jq -er 'select(.type == "session") | .sessionId' "$events"
```

脚本成功时在 stdout 输出完整会话 ID。事件文件保留到调用方用完后自行清理，也可在子进程运行期间跟踪。对可能很长的事件流，逐行消费可使内存占用与单个事件大小相关。

- **看进度**　把 `events` 设为上面打印的文件路径，在另一终端执行 `tail -n +1 -f "$events" | jq --unbuffered -c 'select(.type == "session" or .type == "done")'`。在这个终端按 `Ctrl+C` 结束查看。工具细节位于 `update` 的 `params.update`，v2 还会发出整条消息的修订。
- **精确中断**　把 `pid` 设为打印的 `harness_pid`，在进程仍运行时执行 `kill -INT "$pid"`。脚本中的 `wait` 收到退出码 `130`。`--timeout` 到期时为 `124`。进程可以在建会话之前就退出，此时可能尚未产生 ID。
- **中断后续聊**　从该次事件文件取回已收到的 `sessionId`，看 `history` 后再 `resume`。即使进程退出前没有输出 `done`，先前保存的 ID 也能用来查找原会话。实际可恢复内容以 agent 已持久化的历史为准。

在另一终端中，将 `agent` 和 `events` 设为本轮使用的 agent 名称和事件文件路径。下面的例子先回放再续聊。若适配器仅支持续聊，可直接按原 ID 调用 `resume`。

```sh
sid=$(jq -r 'select(.type == "session") | .sessionId' "$events")
if [ -n "$sid" ]; then
  harness history "$agent" "$sid" &&
    harness resume "$agent" "$sid" --json -- "从上次完成的地方继续。"
fi
```

## 如何解释结果

| 输出 | 含义 |
| --- | --- |
| `session` | `agent`、`sessionId`、`cwd` 标识会话，`configOptions` 描述当前可设置的选项 |
| `update` | `phase` 为 `prompt` 或 `history`。`params.update.sessionUpdate` 给出更新种类。回放属于 `history`，不发送新提示 |
| `done` | 对应一个提示的终止原因。对上面的单轮脚本同时检查进程状态和 `end_turn`。运行 `history` 时只需判断回放命令是否成功 |
| 非零退出 | 保存已有 ID，检查 stderr，以及适配器登录状态和项目目录。`1` 通常是配置、认证、协议或 agent 错误。若请求有副作用，按原 ID 查看已执行的部分后再重试 |

`sessions --json` 返回数组，可用 `jq -r '.[] | [.agent, .sessionId, .cwd, (.title // "")] | @tsv'` 生成候选列表。`locate --json` 返回单个对象，`native` 和 `desktop` 是 argv 数组，`desktopUrl` 是客户端已知的深链。实际启动时用 `harness open` 或 `open --app` 保留参数和原工作目录。
