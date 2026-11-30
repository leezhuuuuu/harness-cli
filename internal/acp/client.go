package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/leezhuuuuu/harness-cli/internal/local"
	"github.com/leezhuuuuu/harness-cli/internal/session"
)

const Version = "0.1.0"

type Init struct {
	Protocol          int             `json:"protocolVersion"`
	Info              json.RawMessage `json:"agentInfo,omitempty"`
	V2Info            json.RawMessage `json:"info,omitempty"`
	AgentCapabilities struct {
		Load    bool `json:"loadSession"`
		Session struct {
			List   map[string]any `json:"list"`
			Resume map[string]any `json:"resume"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
	Capabilities struct {
		Session map[string]any `json:"session"`
	} `json:"capabilities"`
	Auth []json.RawMessage `json:"authMethods"`
}

func (i Init) CanList() bool {
	return i.Protocol == 2 && i.Capabilities.Session != nil || i.AgentCapabilities.Session.List != nil
}
func (i Init) CanResume() bool {
	return i.Protocol == 2 && i.Capabilities.Session != nil || i.AgentCapabilities.Session.Resume != nil
}
func (i Init) CanLoad() bool {
	return i.Protocol == 2 && i.Capabilities.Session != nil || i.AgentCapabilities.Load
}

type Client struct {
	*Peer
	Init Init
}

func Dial(ctx context.Context, spec local.Command, cwd string, log io.Writer, h Handler, version int) (*Client, error) {
	versions := []int{version}
	if version == 0 {
		versions = []int{1, 2}
	}
	for n, v := range versions {
		p, err := Start(spec, cwd, log, h)
		if err != nil {
			return nil, err
		}
		info := Object{"name": "harness-cli", "title": "Harness CLI", "version": Version}
		req := Object{"protocolVersion": v}
		if v == 1 {
			req["clientInfo"] = info
			req["clientCapabilities"] = Object{"fs": Object{"readTextFile": false, "writeTextFile": false}, "terminal": false, "auth": Object{"terminal": true}}
		} else {
			req["info"] = info
			req["capabilities"] = Object{"auth": Object{"terminal": Object{}}}
		}
		c := &Client{Peer: p}
		setup, cancel := context.WithTimeout(ctx, 45*time.Second)
		err = p.Call(setup, "initialize", req, &c.Init)
		cancel()
		if err == nil && c.Init.Protocol == v {
			return c, nil
		}
		p.Close()
		if err != nil {
			var rpc *RPCError
			if n+1 < len(versions) && errors.As(err, &rpc) && rpc.Code == -32022 {
				continue
			}
			return nil, err
		}
		if c.Init.Protocol == 2 && n+1 < len(versions) {
			continue
		}
		return nil, fmt.Errorf("requested ACP v%d, agent selected v%d", v, c.Init.Protocol)
	}
	return nil, errors.New("no compatible ACP version")
}

type Setup struct {
	ID      string            `json:"sessionId"`
	Options []json.RawMessage `json:"configOptions,omitempty"`
	Modes   json.RawMessage   `json:"modes,omitempty"`
	Models  json.RawMessage   `json:"models,omitempty"`
}

func (c *Client) Session(ctx context.Context, cwd, id string, replay bool, mcp []json.RawMessage) (Setup, error) {
	if mcp == nil {
		mcp = []json.RawMessage{}
	}
	req := Object{"cwd": cwd, "mcpServers": mcp}
	method := "session/new"
	if id != "" {
		req["sessionId"] = id
		switch {
		case c.Init.Protocol == 2:
			method = "session/resume"
			if replay {
				req["replayFrom"] = Object{"type": "start"}
			}
		case c.Init.CanResume() && !replay:
			method = "session/resume"
		case c.Init.CanLoad():
			method = "session/load"
		default:
			return Setup{}, fmt.Errorf("agent does not advertise the capability to %s this session", map[bool]string{true: "replay", false: "resume"}[replay])
		}
	}
	var s Setup
	err := c.Call(ctx, method, req, &s)
	if err != nil {
		return s, err
	}
	if id != "" {
		if s.ID != "" && s.ID != id {
			return s, fmt.Errorf("agent returned a different session ID")
		}
		s.ID = id
	}
	if s.ID == "" {
		return s, fmt.Errorf("%s returned an empty session ID", method)
	}
	return s, nil
}
func (c *Client) Sync(ctx context.Context, agent, cwd string, save func([]session.Record) error) (int, error) {
	if !c.Init.CanList() {
		return 0, fmt.Errorf("%s does not advertise session listing; its locally indexed sessions remain available", agent)
	}
	seen := map[string]bool{}
	req := Object{}
	if cwd != "" {
		req["cwd"] = cwd
	}
	count := 0
	for {
		var page struct {
			Sessions *[]session.Record `json:"sessions"`
			Next     string            `json:"nextCursor"`
		}
		if err := c.Call(ctx, "session/list", req, &page); err != nil {
			return count, err
		}
		if page.Sessions == nil {
			return count, fmt.Errorf("session/list returned no sessions array")
		}
		rows := make([]session.Record, 0, len(*page.Sessions))
		for _, r := range *page.Sessions {
			if r.ID == "" || !filepath.IsAbs(r.Cwd) {
				continue
			}
			r.Cwd = filepath.Clean(r.Cwd)
			if cwd != "" && r.Cwd != cwd {
				continue
			}
			r.Agent = agent
			rows = append(rows, r)
		}
		if err := save(rows); err != nil {
			return count, err
		}
		count += len(rows)
		if page.Next == "" {
			return count, nil
		}
		if seen[page.Next] {
			return count, fmt.Errorf("agent repeated a session/list cursor after %d rows", count)
		}
		seen[page.Next] = true
		req["cursor"] = page.Next
	}
}
func (c *Client) Prompt(ctx context.Context, id, text string, idle <-chan string) (string, error) {
	var result struct {
		Stop    string `json:"stopReason"`
		Message string `json:"messageId"`
	}
	err := c.Call(ctx, "session/prompt", Object{"sessionId": id, "prompt": []Object{{"type": "text", "text": text}}}, &result)
	if err == nil && c.Init.Protocol == 2 {
		if result.Message == "" {
			return "", errors.New("ACP v2 prompt response omitted messageId")
		}
		select {
		case result.Stop = <-idle:
		case <-ctx.Done():
			err = ctx.Err()
		case <-c.Done():
			select {
			case result.Stop = <-idle:
			default:
				err = c.Err()
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			c.Cancel(id)
		}
		return "", err
	}
	if result.Stop == "" && c.Init.Protocol == 1 {
		return "", errors.New("ACP v1 prompt response omitted stopReason")
	}
	return result.Stop, nil
}
