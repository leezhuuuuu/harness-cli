package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/leezhuuuuu/harness-cli/internal/acp"
	"github.com/leezhuuuuu/harness-cli/internal/local"
	"github.com/leezhuuuuu/harness-cli/internal/native"
	"github.com/leezhuuuuu/harness-cli/internal/session"
	"golang.org/x/term"
)

func (a app) online(ctx context.Context) error {
	id := a.o.sid
	switch a.cmd {
	case "resume", "history":
		id = a.o.pos[1]
	}
	path := a.o.cwd
	if id != "" && path == "" {
		if r, found, err := a.store.Get(a.id, id); err != nil {
			return err
		} else if found {
			path = r.Cwd
		}
	}
	cwd, err := local.Directory(path)
	if err != nil {
		return err
	}
	var prompt string
	if a.cmd == "run" || a.cmd == "resume" {
		offset := 1
		if a.cmd == "resume" {
			offset = 2
		}
		prompt, err = promptText(ctx, a.o.pos[offset:])
		if err != nil {
			return err
		}
	}
	spec, err := a.mgr.Resolve(ctx, a.id, a.cfg.Agents[a.id])
	if err != nil {
		return err
	}
	ev := &events{out: os.Stdout, log: os.Stderr, json: a.o.json, policy: a.o.permission}
	client, err := acp.Dial(ctx, spec, cwd, os.Stderr, ev, a.o.protocol)
	if err != nil {
		return err
	}
	defer client.Close()
	switch a.cmd {
	case "doctor":
		info := client.Init.Info
		if client.Init.Protocol == 2 {
			info = client.Init.V2Info
		}
		return output(acp.Object{"agent": a.id, "command": spec.Command, "protocol": client.Init.Protocol, "info": info, "list": client.Init.CanList(), "load": client.Init.CanLoad(), "resume": client.Init.CanResume(), "authMethods": client.Init.Auth})
	case "auth":
		return a.auth(ctx, client, spec, cwd)
	case "sessions":
		filter := ""
		if a.o.cwd != "" {
			filter = cwd
		}
		if !client.Init.CanList() && a.id == "gemini" {
			client.Close()
			rows, err := native.GeminiList(ctx, spec, cwd, os.Stderr)
			if err != nil {
				return err
			}
			if err = a.store.Put(rows); err != nil {
				return err
			}
			a.o.cwd = cwd
			return a.sessions()
		}
		_, err := client.Sync(ctx, a.id, filter, a.store.Put)
		if err != nil {
			return authHint(err, a.id)
		}
		return a.sessions()
	}
	var mcp []json.RawMessage
	if a.o.mcp != "" {
		b, err := os.ReadFile(a.o.mcp)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(b, &mcp); err != nil {
			return fmt.Errorf("read MCP server array: %w", err)
		}
	}
	if a.cmd == "history" {
		ev.begin(id, "history", client.Init.Protocol)
	}
	setup, err := client.Session(ctx, cwd, id, a.cmd == "history", mcp)
	if err != nil {
		return authHint(err, a.id)
	}
	title := ev.end()
	row := session.Record{Agent: a.id, ID: setup.ID, Cwd: cwd, Title: title}
	if id == "" {
		row.Updated = now()
	}
	if err = a.store.Put([]session.Record{row}); err != nil {
		return fmt.Errorf("session %s exists but indexing failed: %w", row.ID, err)
	}
	if a.o.json {
		ev.emit(acp.Object{"type": "session", "agent": a.id, "sessionId": row.ID, "cwd": cwd, "protocol": client.Init.Protocol, "configOptions": setup.Options})
	} else {
		fmt.Fprintf(os.Stderr, "Session %s  %s\n", readable(a.id), readable(row.ID))
	}
	if a.cmd == "history" {
		if !a.o.json && client.Init.Protocol == 1 {
			fmt.Fprintln(os.Stdout)
		}
		return nil
	}
	if err = configure(ctx, client, setup, a.o.set); err != nil {
		return err
	}
	turn := func(prompt string) error {
		idle := ev.begin(row.ID, "prompt", client.Init.Protocol)
		reason, promptErr := client.Prompt(ctx, row.ID, prompt, idle)
		row.Title = ev.end()
		row.Updated = now()
		saveErr := a.store.Put([]session.Record{row})
		if promptErr != nil {
			return errors.Join(authHint(promptErr, a.id), saveErr)
		}
		if a.o.json {
			ev.emit(acp.Object{"type": "done", "sessionId": row.ID, "stopReason": reason})
		} else if client.Init.Protocol == 1 {
			fmt.Fprintln(os.Stdout)
		}
		if reason != "" && reason != "end_turn" {
			return errors.Join(fmt.Errorf("agent stopped: %s", reason), saveErr)
		}
		return saveErr
	}
	if a.cmd != "chat" {
		return turn(prompt)
	}
	r := bufio.NewReader(os.Stdin)
	for {
		if term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprint(os.Stderr, "> ")
		}
		line, err := readLine(ctx, r)
		if err != nil {
			return err
		}
		if line == nil || strings.TrimSpace(*line) == "/exit" {
			return nil
		}
		if strings.TrimSpace(*line) != "" {
			if err = turn(*line); err != nil {
				return err
			}
		}
	}
}
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func authHint(err error, agent string) error {
	var e *acp.RPCError
	if errors.As(err, &e) && e.Code == -32000 {
		return fmt.Errorf("%w; run 'harness auth %s' for available sign-in methods", err, agent)
	}
	return err
}
func readLine(ctx context.Context, r *bufio.Reader) (*string, error) {
	type result struct {
		line string
		err  error
	}
	c := make(chan result, 1)
	go func() { l, e := r.ReadString('\n'); c <- result{strings.TrimRight(l, "\r\n"), e} }()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case x := <-c:
		if x.err == io.EOF {
			if x.line == "" {
				return nil, nil
			}
			return &x.line, nil
		}
		return &x.line, x.err
	}
}
func promptText(ctx context.Context, pos []string) (string, error) {
	if len(pos) > 0 {
		s := strings.Join(pos, " ")
		if strings.TrimSpace(s) != "" {
			return s, nil
		}
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return "", fmt.Errorf("provide a prompt, pipe text on stdin, or use 'harness chat'")
	}
	type result struct {
		b   []byte
		err error
	}
	ch := make(chan result, 1)
	go func() { b, e := io.ReadAll(io.LimitReader(os.Stdin, (8<<20)+1)); ch <- result{b, e} }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case x := <-ch:
		if x.err != nil {
			return "", x.err
		}
		if len(x.b) > 8<<20 {
			return "", fmt.Errorf("stdin prompt exceeds 8 MiB")
		}
		s := string(x.b)
		if strings.TrimSpace(s) == "" {
			return "", fmt.Errorf("prompt is empty")
		}
		return s, nil
	}
}
func configure(ctx context.Context, c *acp.Client, s acp.Setup, settings []assignment) error {
	for _, setting := range settings {
		var typ string
		for _, raw := range s.Options {
			var d struct{ ID, ConfigID, Type string }
			if json.Unmarshal(raw, &d) == nil && (d.ID == setting.key || d.ConfigID == setting.key) {
				typ = d.Type
				break
			}
		}
		p := acp.Object{"sessionId": s.ID, "configId": setting.key, "value": setting.value}
		method := "session/set_config_option"
		switch {
		case typ == "boolean":
			b, e := strconv.ParseBool(setting.value)
			if e != nil {
				return e
			}
			p["value"] = b
			p["type"] = "boolean"
		case typ != "":
			if c.Init.Protocol == 2 {
				p["type"] = "id"
			}
		case c.Init.Protocol == 1 && setting.key == "mode" && len(s.Modes) > 0:
			method = "session/set_mode"
			p = acp.Object{"sessionId": s.ID, "modeId": setting.value}
		case c.Init.Protocol == 1 && setting.key == "model" && len(s.Models) > 0:
			method = "session/set_model"
			p = acp.Object{"sessionId": s.ID, "modelId": setting.value}
		default:
			return fmt.Errorf("option %q was not advertised by this agent (see session configOptions with --json)", setting.key)
		}
		var response struct {
			Options []json.RawMessage `json:"configOptions"`
		}
		if err := c.Call(ctx, method, p, &response); err != nil {
			return err
		}
		if response.Options != nil {
			s.Options = response.Options
		}
	}
	return nil
}
func (a app) auth(ctx context.Context, c *acp.Client, spec local.Command, cwd string) error {
	if len(a.o.pos) == 1 {
		return output(c.Init.Auth)
	}
	want := a.o.pos[1]
	for _, raw := range c.Init.Auth {
		var m struct {
			ID, MethodID, Type string
			Args               []string
			Env                json.RawMessage
			Meta               map[string]json.RawMessage `json:"_meta"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		if m.ID != want && m.MethodID != want {
			continue
		}
		if m.Type == "terminal" {
			env := map[string]string{}
			if len(m.Env) > 0 {
				var pairs []struct{ Name, Value string }
				if err := json.Unmarshal(m.Env, &pairs); err == nil {
					for _, p := range pairs {
						env[p.Name] = p.Value
					}
				} else if err = json.Unmarshal(m.Env, &env); err != nil {
					return err
				}
			}
			spec.Args = append(append([]string{}, spec.Args...), m.Args...)
			spec.Env = local.MergeEnv(spec.Env, env)
			c.Close()
			return launch(ctx, spec, cwd)
		}
		if terminal := m.Meta["terminal-auth"]; len(terminal) > 0 {
			var t local.Command
			if err := json.Unmarshal(terminal, &t); err != nil {
				return err
			}
			if t.Command != "" {
				t.Env = local.MergeEnv(spec.Env, t.Env)
				c.Close()
				return launch(ctx, t, cwd)
			}
		}
		method := "authenticate"
		if c.Init.Protocol == 2 {
			if m.Type != "agent" {
				return fmt.Errorf("use the agent's native sign-in for auth method type %q", m.Type)
			}
			method = "auth/login"
		}
		return c.Call(ctx, method, acp.Object{"methodId": want}, nil)
	}
	return fmt.Errorf("unknown auth method %q; run 'harness auth %s'", want, a.id)
}
