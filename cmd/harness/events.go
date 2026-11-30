package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"github.com/leezhuuuuu/harness-cli/internal/acp"
	"golang.org/x/term"
)

type events struct {
	mu               sync.Mutex
	questions        sync.Mutex
	out, log         io.Writer
	json             bool
	policy           string
	id, phase, title string
	protocol         int
	idle             chan string
	messages         map[string]*strings.Builder
	order            []string
	role             string
}

func (e *events) emit(v any) { e.mu.Lock(); defer e.mu.Unlock(); _ = json.NewEncoder(e.out).Encode(v) }
func (e *events) begin(id, phase string, protocol int) chan string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.id, e.phase, e.protocol = id, phase, protocol
	e.idle = make(chan string, 1)
	e.messages = map[string]*strings.Builder{}
	e.order = nil
	e.role = ""
	return e.idle
}
func (e *events) end() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.json && e.protocol == 2 {
		for _, k := range e.order {
			fmt.Fprintln(e.out, e.messages[k])
		}
	}
	e.phase = ""
	return e.title
}
func readable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
func (e *events) Notify(method string, raw json.RawMessage) {
	if method != "session/update" {
		return
	}
	var p struct {
		ID string `json:"sessionId"`
		U  struct {
			Kind    string          `json:"sessionUpdate"`
			Content json.RawMessage `json:"content"`
			Message string          `json:"messageId"`
			State   string          `json:"state"`
			Stop    string          `json:"stopReason"`
			Title   string          `json:"title"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.id != "" && e.id != p.ID {
		return
	}
	u := p.U
	if u.Kind == "session_info_update" && u.Title != "" && p.ID == e.id {
		e.title = u.Title
	}
	if e.phase == "" {
		return
	}
	if e.json {
		_ = json.NewEncoder(e.out).Encode(acp.Object{"type": "update", "phase": e.phase, "params": raw})
	}
	if e.phase == "prompt" && u.Kind == "state_update" && u.State == "idle" {
		select {
		case e.idle <- u.Stop:
		default:
		}
	}
	if e.json {
		return
	}
	switch u.Kind {
	case "tool_call", "tool_call_update":
		if u.Title != "" {
			fmt.Fprintf(e.log, "[tool] %s\n", readable(u.Title))
		}
		return
	case "agent_message_chunk", "agent_message", "user_message_chunk", "user_message":
	default:
		return
	}
	role := "assistant"
	if strings.HasPrefix(u.Kind, "user_") {
		if e.phase != "history" {
			return
		}
		role = "user"
	}
	if len(u.Content) == 0 {
		return
	}
	var block struct {
		Text string `json:"text"`
	}
	var text string
	if u.Content[0] == '[' {
		var blocks []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(u.Content, &blocks) != nil {
			return
		}
		var b strings.Builder
		for _, v := range blocks {
			b.WriteString(v.Text)
		}
		text = b.String()
	} else {
		if json.Unmarshal(u.Content, &block) != nil {
			return
		}
		text = block.Text
	}
	if e.protocol == 2 && u.Message != "" {
		k := u.Message
		msg := e.messages[k]
		if msg == nil {
			msg = new(strings.Builder)
			e.order = append(e.order, k)
			e.messages[k] = msg
		}
		chunk := strings.HasSuffix(u.Kind, "_chunk")
		if !chunk {
			msg.Reset()
		}
		if e.phase == "history" && msg.Len() == 0 {
			msg.WriteString(role + "> ")
		}
		msg.WriteString(text)
		return
	}
	if e.phase == "history" && e.role != role {
		if e.role != "" {
			fmt.Fprintln(e.out)
		}
		fmt.Fprintf(e.out, "%s> ", role)
		e.role = role
	}
	fmt.Fprint(e.out, text)
}
func (e *events) Request(method string, p json.RawMessage) (any, *acp.RPCError) {
	if method != "session/request_permission" {
		return nil, &acp.RPCError{Code: -32601, Message: "unsupported client method " + method}
	}
	var req struct {
		ID    string `json:"sessionId"`
		Title string `json:"title"`
		Tool  struct {
			Input json.RawMessage `json:"rawInput"`
			Title string          `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(p, &req) != nil {
		return nil, &acp.RPCError{Code: -32602, Message: "invalid permission request"}
	}
	outcome := acp.Object{"outcome": "cancelled"}
	e.mu.Lock()
	active := e.phase == "prompt" && req.ID == e.id
	e.mu.Unlock()
	kind := "reject_once"
	if active {
		switch e.policy {
		case "allow-once":
			kind = "allow_once"
		case "ask":
			if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd())) {
				e.questions.Lock()
				defer e.questions.Unlock()
				title := req.Title
				if title == "" {
					title = req.Tool.Title
				}
				if len(req.Tool.Input) > 0 && string(req.Tool.Input) != "null" {
					details := []rune(readable(string(req.Tool.Input)))
					if len(details) > 800 {
						details = append(details[:800], '…')
					}
					title += " " + string(details)
				}
				if ask(e.log, title) {
					kind = "allow_once"
				}
			}
		}
	}
	for _, opt := range req.Options {
		if opt.Kind == kind && opt.ID != "" {
			outcome = acp.Object{"outcome": "selected", "optionId": opt.ID}
			break
		}
	}
	return acp.Object{"outcome": outcome}, nil
}
func ask(log io.Writer, title string) bool {
	name := "/dev/tty"
	if runtime.GOOS == "windows" {
		name = "CONIN$"
	}
	f, err := os.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	fmt.Fprintf(log, "\nAllow once: %s? [y/N] ", readable(title))
	s, _ := bufio.NewReader(f).ReadString('\n')
	s = strings.TrimSpace(strings.ToLower(s))
	return s == "y" || s == "yes"
}
