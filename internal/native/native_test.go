package native

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leezhuuuuu/harness-cli/internal/local"
	"github.com/leezhuuuuu/harness-cli/internal/session"
)

func TestNativeRoutes(t *testing.T) {
	dir := t.TempDir()
	id := "264c49b3-1040-47ac-993d-6757fa6d3bd9"
	for _, agent := range []string{"codex-acp", "claude-acp", "opencode", "gemini", "github-copilot-cli", "poolside", "antigravity-acp"} {
		p, err := Describe(session.Record{Agent: agent, ID: id, Cwd: dir}, local.Agent{})
		if err != nil || !strings.Contains(strings.Join(p.Native, " "), id) {
			t.Fatal(agent, p, err)
		}
		if agent == "codex-acp" && p.URL != "codex://threads/"+id {
			t.Fatal(p)
		}
	}
	r := session.Record{Agent: "custom", ID: "opaque id; $literal", Cwd: dir}
	p, err := Describe(r, local.Agent{Native: []string{"native", "--id", "{sessionId}", "{cwd}"}})
	if err != nil || len(p.Native) != 4 || p.Native[2] != r.ID || p.Native[3] != dir {
		t.Fatal(p, err)
	}
	if _, err = Describe(session.Record{ID: "--other-option"}, local.Agent{}); err == nil {
		t.Fatal("unsafe native argument accepted")
	}
}
func TestGeminiFormatChangesAreVisible(t *testing.T) {
	if rows, err := parseGeminiList(strings.NewReader("No previous sessions found for this project."), t.TempDir()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := parseGeminiList(strings.NewReader("Available sessions for this project (2):\nnew format"), t.TempDir()); err == nil {
		t.Fatal("partial native list accepted")
	}
}

func TestCursorOnlyOpensIDsPresentInTheNativeStore(t *testing.T) {
	dir := t.TempDir()
	workspace := t.TempDir()
	r := session.Record{Agent: "cursor", ID: "264c49b3-1040-47ac-993d-6757fa6d3bd9", Cwd: workspace}
	cfg := local.Agent{Command: local.Command{Env: map[string]string{"CURSOR_CONFIG_DIR": dir}}}
	makeStore := func(parts ...string) string {
		path := filepath.Join(parts...)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	acpFile := makeStore(dir, "acp-sessions", r.ID, "store.db")
	p, err := Describe(r, cfg)
	if err != nil || len(p.Native) != 0 || p.StoreFile != acpFile {
		t.Fatal(p, err)
	}
	nativeFile := makeStore(dir, "chats", fmt.Sprintf("%x", md5.Sum([]byte(workspace))), r.ID, "store.db")
	p, err = Describe(r, cfg)
	if err != nil || len(p.Native) != 3 || p.Native[2] != r.ID || p.StoreFile != nativeFile {
		t.Fatal(p, err)
	}
}
