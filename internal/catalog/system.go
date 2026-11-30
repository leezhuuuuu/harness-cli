package catalog

import (
	"os/exec"
	"strings"

	"github.com/leezhuuuuu/harness-cli/internal/local"
)

// Only match known ACP entry points. A native CLI (e.g. bare "claude") can
// speak an entirely different protocol even if the brand name matches.
var systemAgents = map[string][]string{
	"codex-acp": {"codex-acp"}, "claude-acp": {"claude-agent-acp"},
	"gemini": {"gemini", "--acp"}, "opencode": {"opencode", "acp"},
	"opencode-v2": {"opencode", "acp"}, "github-copilot-cli": {"copilot", "--acp"},
	"cursor": {"cursor-agent", "acp"}, "pi-acp": {"pi-acp"}, "poolside": {"pool", "acp"},
	"antigravity-acp": {"agy", "acp"},
}

func System(id string) (local.Command, bool) {
	argv := systemAgents[id]
	if len(argv) == 0 {
		return local.Command{}, false
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return local.Command{}, false
	}
	// Shell-based Windows launchers are not argv-preserving. The managed
	// installation uses the npm package's actual entry point instead.
	if strings.HasSuffix(strings.ToLower(path), ".cmd") || strings.HasSuffix(strings.ToLower(path), ".bat") {
		return local.Command{}, false
	}
	return local.Command{Command: path, Args: argv[1:]}, true
}
