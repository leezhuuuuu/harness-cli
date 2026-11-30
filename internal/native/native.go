// Package native describes native handoffs using agent-owned IDs or the
// adapter's explicit mapping. It never writes a vendor transcript.
package native

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/leezhuuuuu/harness-cli/internal/local"
	"github.com/leezhuuuuu/harness-cli/internal/session"
)

type Plan struct {
	session.Record
	Native    []string `json:"native,omitempty"`
	Desktop   []string `json:"desktop,omitempty"`
	URL       string   `json:"desktopUrl,omitempty"`
	StoreFile string   `json:"storeFile,omitempty"`
	Note      string   `json:"note,omitempty"`
}

var uuid = regexp.MustCompile(`^[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

func Describe(r session.Record, c local.Agent) (Plan, error) {
	p := Plan{Record: r}
	if r.ID == "" || strings.HasPrefix(r.ID, "-") || strings.ContainsAny(r.ID, "\x00\r\n") {
		return p, fmt.Errorf("session ID cannot be used as a native argument")
	}
	switch r.Agent {
	case "codex-acp":
		p.Native = []string{"codex", "resume", r.ID}
		if uuid.MatchString(r.ID) {
			p.URL = "codex://threads/" + url.PathEscape(r.ID)
		}
	case "claude-acp":
		p.Native = []string{"claude", "--resume", r.ID}
		p.Desktop = []string{"claude", "--desktop", "--resume", r.ID}
		p.Note = "Desktop handoff needs Claude Code 2.1.285+ and a supported desktop sign-in."
	case "antigravity-acp":
		p.Native = []string{"agy", "--conversation", r.ID}
	case "gemini":
		p.Native = []string{"gemini", "--resume", r.ID}
	case "opencode", "opencode-v2":
		p.Native = []string{"opencode", "--session", r.ID}
		p.Note = "Open this project on the same OpenCode server in Desktop to find the session."
	case "github-copilot-cli":
		p.Native = []string{"copilot", "--resume=" + r.ID}
	case "pi-acp":
		file, err := piFile(r.ID)
		if err != nil {
			return p, err
		}
		if file == "" {
			file = r.ID
		}
		p.Native = []string{"pi", "--session", file}
	case "poolside":
		p.Native = []string{"pool", "--resume", r.ID}
	case "cursor":
		p.cursor(c.Env)
	default:
		p.Note = "Use ACP history/resume with this ID, or configure a verified native command for this adapter."
	}
	if len(c.Native) > 0 {
		p.Native = expand(c.Native, r)
		p.Note = ""
	}
	if len(c.Desktop) > 0 {
		p.Desktop = expand(c.Desktop, r)
		p.URL = ""
	}
	return p, nil
}
func expand(argv []string, r session.Record) []string {
	args := make([]string, len(argv))
	for i, a := range argv {
		args[i] = strings.NewReplacer("{sessionId}", r.ID, "{cwd}", r.Cwd).Replace(a)
	}
	return args
}
func piFile(id string) (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(h, ".pi", "pi-acp", "session-map.json"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var m struct {
		Sessions map[string]struct {
			File string `json:"sessionFile"`
		} `json:"sessions"`
	}
	if err = json.Unmarshal(b, &m); err != nil {
		return "", fmt.Errorf("read Pi ACP session map: %w", err)
	}
	file := m.Sessions[id].File
	if file != "" && !filepath.IsAbs(file) {
		return "", fmt.Errorf("invalid Pi session file path")
	}
	return file, nil
}

// Cursor's published CLI has separate roots for ACP and terminal chats.
// The md5 is the workspace directory key used by Cursor, not an integrity check.
func (p *Plan) cursor(env map[string]string) {
	p.Note = "Cursor keeps ACP and native CLI chats in separate stores. Use ACP history/resume for this ID."
	if !uuid.MatchString(p.ID) {
		return
	}
	setting := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
	dir := setting("CURSOR_CONFIG_DIR")
	if dir == "" {
		if x := setting("XDG_CONFIG_HOME"); x != "" {
			dir = filepath.Join(x, "cursor")
		} else {
			h, err := os.UserHomeDir()
			if err != nil {
				return
			}
			dir = filepath.Join(h, ".cursor")
		}
	}
	regular := func(f string) bool { st, err := os.Stat(f); return err == nil && st.Mode().IsRegular() }
	acpFile := filepath.Join(dir, "acp-sessions", p.ID, "store.db")
	if regular(acpFile) {
		p.StoreFile = acpFile
	}
	nativeFile := filepath.Join(dir, "chats", fmt.Sprintf("%x", md5.Sum([]byte(filepath.Clean(p.Cwd)))), p.ID, "store.db")
	if regular(nativeFile) {
		p.Native = []string{"cursor-agent", "--resume", p.ID}
		p.StoreFile = nativeFile
		p.Note = "Found the exact ID in Cursor's native CLI store."
	}
}
