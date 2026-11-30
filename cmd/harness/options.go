package main

import (
	"fmt"
	"strings"
	"time"
)

const usage = `harness — run coding agents through the Agent Client Protocol

Usage
  harness agents [--refresh] [--json]
  harness install AGENT [--refresh]
  harness doctor AGENT
  harness auth AGENT [METHOD]
  harness run AGENT [options] PROMPT
  harness chat AGENT [--session ID] [options]
  harness sessions [AGENT] [--sync] [--cwd DIR]
  harness resume AGENT ID [options] PROMPT
  harness history AGENT ID [--cwd DIR]
  harness locate AGENT ID
  harness open AGENT ID [--app]

Use --json for machine-readable results (JSON Lines for run, chat, resume
and history). run and resume also accept a prompt from piped stdin. In chat,
enter one prompt per line and /exit to finish. Use -- before a literal option.

Options
  --config FILE       Read agent_servers from JSON or Zed JSONC settings
  --cwd DIR           Set the workspace (resume defaults to the saved cwd)
  --protocol 1|2      Pin the ACP version (default: stable v1, negotiate v2 if required)
  --timeout DURATION  Limit the operation, including startup; e.g. 2m
  --permission MODE   ask (TTY) / deny / allow-once; default: ask or deny off-TTY
  --set KEY=VALUE     Set an advertised ACP config option; repeatable
  --mcp FILE          Read an ACP mcpServers array from FILE
  --session ID        Continue an existing session in chat
  --sync              Import the selected agent's paginated history
  --refresh           Refresh the official registry before discovery or install
  --app               Open the matching desktop session
  --version           Print the CLI version`

type assignment struct{ key, value string }
type options struct {
	pos                               []string
	config, cwd, permission, mcp, sid string
	timeout                           time.Duration
	protocol                          int
	set                               []assignment
	json, sync, refresh, app          bool
	seen                              map[string]bool
}

func parse(args []string) (options, error) {
	o := options{permission: "ask", seen: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.pos = append(o.pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "--") {
			o.pos = append(o.pos, a)
			continue
		}
		k, val, has := strings.Cut(a, "=")
		o.seen[k] = true
		switch k {
		case "--json", "--sync", "--refresh", "--app":
			if has {
				return o, fmt.Errorf("%s does not take a value", k)
			}
			switch k {
			case "--json":
				o.json = true
			case "--sync":
				o.sync = true
			case "--refresh":
				o.refresh = true
			case "--app":
				o.app = true
			}
		case "--config", "--cwd", "--permission", "--mcp", "--session", "--timeout", "--protocol", "--set":
			if !has {
				i++
				if i >= len(args) {
					return o, fmt.Errorf("%s requires a value", k)
				}
				val = args[i]
			}
			if val == "" {
				return o, fmt.Errorf("%s requires a nonempty value", k)
			}
			switch k {
			case "--config":
				o.config = val
			case "--cwd":
				o.cwd = val
			case "--mcp":
				o.mcp = val
			case "--session":
				o.sid = val
			case "--permission":
				if val != "ask" && val != "deny" && val != "allow-once" {
					return o, fmt.Errorf("invalid permission mode %q", val)
				}
				o.permission = val
			case "--timeout":
				d, err := time.ParseDuration(val)
				if err != nil || d <= 0 {
					return o, fmt.Errorf("invalid timeout %q", val)
				}
				o.timeout = d
			case "--protocol":
				switch val {
				case "1":
					o.protocol = 1
				case "2":
					o.protocol = 2
				default:
					return o, fmt.Errorf("protocol must be 1 or 2")
				}
			case "--set":
				id, v, ok := strings.Cut(val, "=")
				if !ok || id == "" {
					return o, fmt.Errorf("expected --set KEY=VALUE")
				}
				o.set = append(o.set, assignment{id, v})
			}
		default:
			return o, fmt.Errorf("unknown option %s", k)
		}
	}
	return o, nil
}
func (o options) validate(command string) error {
	allowed := map[string]string{
		"agents": "--refresh", "install": "--refresh", "doctor": "--cwd --protocol", "auth": "--cwd --protocol",
		"sessions": "--cwd --protocol --sync", "run": "--cwd --protocol --permission --mcp --set",
		"resume": "--cwd --protocol --permission --mcp --set", "chat": "--cwd --protocol --permission --mcp --set --session",
		"history": "--cwd --protocol --mcp", "locate": "--cwd", "open": "--cwd --app",
	}
	flags, ok := allowed[command]
	if !ok {
		return fmt.Errorf("unknown command %q; run 'harness --help'", command)
	}
	for flag := range o.seen {
		if !strings.Contains(" --config --json --timeout "+flags+" ", " "+flag+" ") {
			return fmt.Errorf("%s is not valid for %s", flag, command)
		}
	}
	min, max := 1, 1
	switch command {
	case "agents":
		min, max = 0, 0
	case "sessions":
		min, max = 0, 1
	case "auth":
		max = 2
	case "run":
		max = -1
	case "resume":
		min, max = 2, -1
	case "history", "locate", "open":
		min, max = 2, 2
	}
	if len(o.pos) < min || max >= 0 && len(o.pos) > max {
		return fmt.Errorf("wrong number of arguments for %s; see 'harness --help'", command)
	}
	if o.sync && len(o.pos) == 0 {
		return fmt.Errorf("--sync requires an agent ID")
	}
	return nil
}
