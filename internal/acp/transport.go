// Package acp implements the bidirectional, newline-delimited JSON-RPC transport
// and session lifecycle for local ACP subprocesses.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/leezhuuuuu/harness-cli/internal/local"
)

type Object = map[string]any
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("ACP %d: %s", e.Code, e.Message) }

type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}
type Handler interface {
	Notify(method string, params json.RawMessage)
	Request(method string, params json.RawMessage) (any, *RPCError)
}

type frame struct {
	data    []byte
	written chan error
}

type Peer struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *os.File
	handler Handler
	writes  chan frame
	done    chan struct{}
	exited  chan struct{}
	mu      sync.Mutex
	err     error
	next    uint64
	pending map[string]chan envelope
	once    sync.Once
}

func Start(spec local.Command, cwd string, log io.Writer, h Handler) (*Peer, error) {
	path, err := spec.Executable(cwd)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, spec.Args...)
	cmd.Dir = cwd
	cmd.Env = local.Environment(spec.Env)
	cmd.Stderr = log
	cmd.WaitDelay = 2 * time.Second
	configureProcess(cmd)
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = writer
	in, err := cmd.StdinPipe()
	if err != nil {
		reader.Close()
		writer.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		reader.Close()
		writer.Close()
		in.Close()
		return nil, fmt.Errorf("start %s: %w", spec.Command, err)
	}
	writer.Close()
	p := &Peer{cmd: cmd, in: in, out: reader, handler: h, writes: make(chan frame), done: make(chan struct{}), exited: make(chan struct{}), pending: map[string]chan envelope{}}
	go p.read()
	go p.write()
	go func() {
		err := cmd.Wait()
		close(p.exited)
		// Drain the last response before reporting exit. Grandchildren sometimes
		// inherit stdout, so do not wait for their file descriptors indefinitely.
		select {
		case <-p.done:
			return
		case <-time.After(350 * time.Millisecond):
		}
		if err == nil {
			err = io.EOF
		}
		killProcess(cmd) // The leader exited but a descendant still owns its pipe.
		p.fail(err)
		reader.Close()
	}()
	return p, nil
}
func (p *Peer) fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
		close(p.done)
	}
}
func (p *Peer) Err() error            { p.mu.Lock(); defer p.mu.Unlock(); return p.err }
func (p *Peer) Done() <-chan struct{} { return p.done }
func (p *Peer) read() {
	defer p.out.Close()
	s := bufio.NewScanner(p.out)
	s.Buffer(make([]byte, 64<<10), 32<<20)
	for s.Scan() {
		if len(s.Bytes()) == 0 {
			continue
		}
		var msg envelope
		if err := json.Unmarshal(s.Bytes(), &msg); err != nil || msg.JSONRPC != "2.0" {
			p.fail(errors.New("invalid JSON-RPC frame on agent stdout"))
			return
		}
		switch {
		case msg.Method != "" && len(msg.ID) > 0:
			go p.reply(msg)
		case msg.Method != "":
			p.handler.Notify(msg.Method, msg.Params)
		case len(msg.ID) > 0:
			p.mu.Lock()
			ch := p.pending[string(msg.ID)]
			if ch != nil {
				ch <- msg
				delete(p.pending, string(msg.ID))
			}
			p.mu.Unlock()
		}
	}
	if err := s.Err(); err != nil {
		p.fail(fmt.Errorf("read agent output: %w", err))
	} else {
		p.fail(errors.New("agent closed its ACP connection"))
	}
}
func (p *Peer) write() {
	for {
		select {
		case <-p.done:
			return
		case data := <-p.writes:
			_, err := p.in.Write(data.data)
			data.written <- err
			if err != nil {
				p.fail(err)
				return
			}
		}
	}
}
func (p *Peer) send(ctx context.Context, msg Object) error {
	msg["jsonrpc"] = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	job := frame{b, make(chan error, 1)}
	select {
	case p.writes <- job:
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return p.Err()
	}
	select {
	case err := <-job.written:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return p.Err()
	}
}
func (p *Peer) reply(msg envelope) {
	v, e := p.handler.Request(msg.Method, msg.Params)
	out := Object{"id": msg.ID}
	if e != nil {
		out["error"] = e
	} else {
		out["result"] = v
	}
	_ = p.send(context.Background(), out)
}
func (p *Peer) Call(ctx context.Context, method string, params any, out any) error {
	p.mu.Lock()
	p.next++
	id := p.next
	k := strconv.FormatUint(id, 10)
	ch := make(chan envelope, 1)
	p.pending[k] = ch
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, k); p.mu.Unlock() }()
	if err := p.send(ctx, Object{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	var r envelope
	select {
	case r = <-ch:
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		select {
		case r = <-ch:
		default:
			return fmt.Errorf("%s: %w", method, p.Err())
		}
	}
	if r.Error != nil {
		return fmt.Errorf("%s: %w", method, r.Error)
	}
	if len(r.Result) == 0 {
		return fmt.Errorf("%s: missing result in ACP response", method)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(r.Result, out); err != nil {
		return fmt.Errorf("%s: invalid result: %w", method, err)
	}
	return nil
}
func (p *Peer) Cancel(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_ = p.send(ctx, Object{"method": "session/cancel", "params": Object{"sessionId": id}})
}
func (p *Peer) Close() {
	p.once.Do(func() {
		p.in.Close()
		select {
		case <-p.exited:
			select {
			case <-p.done:
			case <-time.After(150 * time.Millisecond):
				killProcess(p.cmd)
			}
		case <-time.After(800 * time.Millisecond):
			killProcess(p.cmd)
			<-p.exited
		}
		p.out.Close()
		p.fail(io.EOF)
	})
}
