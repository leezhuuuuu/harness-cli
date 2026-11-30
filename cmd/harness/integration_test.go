package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leezhuuuuu/harness-cli/internal/acp"
)

// Re-exec the test binary as a CLI or a stdio agent. These tests exercise real
// pipe framing, child exit, CLI parsing and persistence across invocations.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--record-handoff" && os.Getenv("HARNESS_TEST_ROLE") == "agent" {
		cwd, _ := os.Getwd()
		_ = json.NewEncoder(os.Stdout).Encode(append([]string{cwd}, os.Args[2:]...))
		return
	}
	switch os.Getenv("HARNESS_TEST_ROLE") {
	case "cli":
		main()
		return
	case "agent":
		fixture()
		return
	}
	os.Exit(m.Run())
}
func fixture() {
	s := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	if os.Getenv("FIXTURE_GEMINI") == "1" && len(os.Args) > 1 && os.Args[1] == "--list-sessions" {
		fmt.Println("Available sessions for this project (1):\n  1. Native Gemini title (1 hour ago) [264c49b3-1040-47ac-993d-6757fa6d3bd9]")
		return
	}
	cwd, _ := os.Getwd()
	sid := "shared/id"
	version := 1
	next := func() acp.Object {
		if !s.Scan() {
			return nil
		}
		var r acp.Object
		if json.Unmarshal(s.Bytes(), &r) != nil {
			os.Exit(3)
		}
		return r
	}
	notify := func(update acp.Object) {
		_ = enc.Encode(acp.Object{"jsonrpc": "2.0", "method": "session/update", "params": acp.Object{"sessionId": sid, "update": update}})
	}
	for {
		r := next()
		if r == nil {
			return
		}
		p, _ := r["params"].(map[string]any)
		var result any = acp.Object{}
		reply := func() { _ = enc.Encode(acp.Object{"jsonrpc": "2.0", "id": r["id"], "result": result}) }
		switch r["method"] {
		case "initialize":
			version = int(p["protocolVersion"].(float64))
			if os.Getenv("FIXTURE_V2_ONLY") == "1" && version != 2 {
				_ = enc.Encode(acp.Object{"jsonrpc": "2.0", "id": r["id"], "error": acp.Object{"code": -32022, "message": "Unsupported protocol", "data": acp.Object{"supported": []int{2}, "requested": version}}})
				return
			}
			if os.Getenv("FIXTURE_BAD_FRAME") == "1" {
				fmt.Println("non-protocol line")
				return
			}
			caps := acp.Object{"loadSession": os.Getenv("FIXTURE_NO_LOAD") != "1"}
			if os.Getenv("FIXTURE_GEMINI") != "1" {
				caps["sessionCapabilities"] = acp.Object{"list": acp.Object{}}
			}
			if version == 1 {
				auth := p["clientCapabilities"].(map[string]any)["auth"].(map[string]any)
				if auth["terminal"] != true {
					os.Exit(4)
				}
				result = acp.Object{"protocolVersion": 1, "agentCapabilities": caps, "authMethods": []acp.Object{{"id": "test", "name": "Test login"}}}
			} else {
				result = acp.Object{"protocolVersion": 2, "info": acp.Object{"name": "fixture", "version": "1"}, "capabilities": acp.Object{"session": acp.Object{}}}
			}
		case "session/new":
			result = acp.Object{"sessionId": sid, "configOptions": []acp.Object{{"id": "model", "configId": "model", "type": "select"}}}
		case "session/load", "session/resume":
			sid = p["sessionId"].(string)
			if r["method"] == "session/load" || p["replayFrom"] != nil {
				notify(acp.Object{"sessionUpdate": "agent_message_chunk", "content": acp.Object{"type": "text", "text": "historical reply"}, "messageId": "old"})
			}
			if version == 2 {
				notify(acp.Object{"sessionUpdate": "state_update", "state": "idle"})
			}
		case "session/list":
			if p["cursor"] == nil {
				result = acp.Object{"nextCursor": "next", "sessions": []acp.Object{{"sessionId": "foreign", "cwd": cwd, "title": "native title"}, {"sessionId": "missing-cwd"}}}
			} else {
				page := acp.Object{"sessions": []acp.Object{{"sessionId": sid, "cwd": cwd}, {"sessionId": "foreign", "cwd": cwd, "title": "native title"}}}
				if os.Getenv("FIXTURE_LOOP") == "1" {
					page["nextCursor"] = "next"
				}
				result = page
			}
		case "session/prompt":
			prompt := p["prompt"].([]any)[0].(map[string]any)["text"].(string)
			if prompt == "stall" {
				cancel := next()
				if cancel != nil && cancel["method"] == "session/cancel" {
					_ = os.WriteFile(os.Getenv("FIXTURE_CANCEL"), []byte("ok"), 0600)
				}
				return
			}
			if version == 2 {
				result = acp.Object{"messageId": "user"}
				reply()
				notify(acp.Object{"sessionUpdate": "state_update", "state": "running"})
			}
			_ = enc.Encode(acp.Object{"jsonrpc": "2.0", "id": "permission", "method": "session/request_permission", "params": acp.Object{"sessionId": sid, "toolCall": acp.Object{"title": "fixture tool"}, "options": []acp.Object{{"optionId": "permit", "kind": "allow_once"}, {"optionId": "refuse", "kind": "reject_once"}}}})
			decision := next()
			if decision == nil {
				return
			}
			outcome := decision["result"].(map[string]any)["outcome"].(map[string]any)
			notify(acp.Object{"sessionUpdate": "agent_message_chunk", "messageId": "answer", "content": acp.Object{"type": "text", "text": fmt.Sprintf("%s %s", prompt, outcome["optionId"])}})
			if version == 2 {
				notify(acp.Object{"sessionUpdate": "agent_message", "messageId": "answer", "content": []acp.Object{{"type": "text", "text": "corrected " + prompt}}})
				notify(acp.Object{"sessionUpdate": "state_update", "state": "idle", "stopReason": "end_turn"})
				continue
			}
			result = acp.Object{"stopReason": "end_turn"}
		case "session/set_config_option", "authenticate":
		default:
			os.Exit(5)
		}
		reply()
	}
}

type rig struct{ dir, bin, config string }

func newRig(t *testing.T) rig {
	t.Helper()
	dir := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "zed.jsonc")
	entry := acp.Object{"type": "custom", "command": bin, "env": acp.Object{"HARNESS_TEST_ROLE": "agent"}}
	gem := acp.Object{"type": "custom", "command": bin, "args": []string{"--acp"}, "env": acp.Object{"HARNESS_TEST_ROLE": "agent", "FIXTURE_GEMINI": "1"}}
	b, _ := json.Marshal(acp.Object{"agent_servers": acp.Object{"sample": entry, "second": entry, "gemini": gem}})
	if err = os.WriteFile(cfg, append([]byte("// Zed settings\n"), b...), 0600); err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return rig{dir, bin, cfg}
}
func (r rig) run(t *testing.T, input string, extra []string, args ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.bin, args...)
	cmd.Dir = r.dir
	cmd.Stdin = strings.NewReader(input)
	var out, log bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &log
	cmd.Env = append(os.Environ(), "HARNESS_TEST_ROLE=cli", "HARNESS_CONFIG="+r.config, "HARNESS_HOME="+filepath.Join(r.dir, "data"))
	cmd.Env = append(cmd.Env, extra...)
	err := cmd.Run()
	return out.String(), log.String(), err
}
func (r rig) ok(t *testing.T, input string, args ...string) string {
	t.Helper()
	out, log, err := r.run(t, input, nil, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s\n%s", args, err, log, out)
	}
	return out
}
func TestNativeAndACPHistory(t *testing.T) {
	r := newRig(t)
	got := r.ok(t, "", "run", "sample", "--json", "--set", "model=test", "hello")
	for _, want := range []string{`"type":"session"`, `"sessionId":"shared/id"`, "hello refuse", `"stopReason":"end_turn"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s: %s", want, got)
		}
	}
	if out := r.ok(t, "", "sessions", "sample", "--sync", "--json"); strings.Count(out, `"sessionId"`) != 2 || strings.Contains(out, "missing-cwd") {
		t.Fatal(out)
	}
	if out := r.ok(t, "", "locate", "sample", "foreign", "--json"); !strings.Contains(out, "native title") {
		t.Fatal(out)
	}
	if out := r.ok(t, "again", "resume", "sample", "foreign", "--permission", "allow-once"); strings.TrimSpace(out) != "again permit" {
		t.Fatal(out)
	}
	if out := r.ok(t, "", "history", "sample", "foreign"); !strings.Contains(out, "assistant> historical reply") {
		t.Fatal(out)
	}
	r.ok(t, "", "run", "second", "different agent")
	if out := r.ok(t, "", "sessions", "--json"); strings.Count(out, `"sessionId":"shared/id"`) != 2 {
		t.Fatal(out)
	}
	if out := r.ok(t, "one\ntwo\n/exit\n", "chat", "sample"); out != "one refuse\ntwo refuse\n" {
		t.Fatal(out)
	}
	r.ok(t, "", "auth", "sample", "test")
}
func TestV2CompletionAndReplay(t *testing.T) {
	r := newRig(t)
	if out := r.ok(t, "", "run", "sample", "--protocol", "2", "hello"); out != "corrected hello\n" {
		t.Fatal(out)
	}
	if out := r.ok(t, "", "history", "sample", "shared/id", "--protocol", "2"); out != "assistant> historical reply\n" {
		t.Fatal(out)
	}
	got := r.ok(t, "", "resume", "sample", "shared/id", "--protocol", "2", "--json", "again")
	if !strings.Contains(got, `"type":"done"`) {
		t.Fatal(got)
	}
}
func TestCancellationAndProtocolFailures(t *testing.T) {
	r := newRig(t)
	marker := filepath.Join(r.dir, "cancelled")
	_, log, err := r.run(t, "", []string{"FIXTURE_CANCEL=" + marker}, "run", "sample", "--timeout", "2s", "stall")
	if err == nil || !strings.Contains(log, "deadline exceeded") {
		t.Fatal(err, log)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("session/cancel not delivered", err)
	}
	_, log, err = r.run(t, "", []string{"FIXTURE_LOOP=1"}, "sessions", "sample", "--sync")
	if err == nil || !strings.Contains(log, "repeated") {
		t.Fatal(err, log)
	}
	_, log, err = r.run(t, "", []string{"FIXTURE_BAD_FRAME=1"}, "doctor", "sample")
	if err == nil || !strings.Contains(log, "invalid JSON-RPC") {
		t.Fatal(err, log)
	}
}
func TestGeminiNativeListFallback(t *testing.T) {
	r := newRig(t)
	out := r.ok(t, "", "sessions", "gemini", "--sync", "--json")
	if !strings.Contains(out, "Native Gemini title") {
		t.Fatal(out)
	}
	got := r.ok(t, "", "locate", "gemini", "264c49b3-1040-47ac-993d-6757fa6d3bd9", "--json")
	if !strings.Contains(got, `"native":["gemini","--resume"`) {
		t.Fatal(got)
	}
}

func TestOpenUsesIndexedDirectoryAndLiteralArguments(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, "project with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := acp.Object{"agent_servers": acp.Object{"sample": acp.Object{
		"type": "custom", "command": r.bin, "env": acp.Object{"HARNESS_TEST_ROLE": "agent"},
		"native": []string{r.bin, "--record-handoff", "{sessionId}", "{cwd}"},
	}}}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(r.config, data, 0600); err != nil {
		t.Fatal(err)
	}
	id := "opaque ; literal"
	r.ok(t, "", "resume", "sample", id, "--cwd", dir, "hello")
	out := r.ok(t, "", "open", "sample", id)
	var argv []string
	if err := json.Unmarshal([]byte(out), &argv); err != nil || len(argv) != 3 || argv[0] != dir || argv[1] != id || argv[2] != dir {
		t.Fatal(out, err)
	}
}

func TestNegotiationAndUnsupportedResume(t *testing.T) {
	r := newRig(t)
	out, log, err := r.run(t, "", []string{"FIXTURE_V2_ONLY=1"}, "doctor", "sample")
	if err != nil || !strings.Contains(out, `"protocol":2`) {
		t.Fatal(out, log, err)
	}
	out, log, err = r.run(t, "", []string{"FIXTURE_NO_LOAD=1"}, "resume", "sample", "unknown", "--json", "test")
	if err == nil || out != "" || !strings.Contains(log, "does not advertise") {
		t.Fatal(out, log, err)
	}
	if list := r.ok(t, "", "sessions", "--json"); strings.TrimSpace(list) != "[]" {
		t.Fatal("an unsupported resume created a new session", list)
	}
}
