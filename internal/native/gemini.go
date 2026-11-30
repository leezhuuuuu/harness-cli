package native

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/leezhuuuuu/harness-cli/internal/local"
	"github.com/leezhuuuuu/harness-cli/internal/session"
)

// Gemini's native CLI lists the current project's sessions even in releases
// that advertise ACP loadSession without sessionCapabilities.list.
func GeminiList(ctx context.Context, spec local.Command, cwd string, log io.Writer) ([]session.Record, error) {
	// Preserve a wrapper's launcher arguments (e.g. node /path/to/gemini.js).
	args := append([]string{}, spec.Args...)
	found := false
	for i, a := range args {
		if a == "--acp" || a == "--experimental-acp" {
			args[i] = "--list-sessions"
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("Gemini's native fallback requires --acp in its launch arguments")
	}
	path, err := spec.Executable(cwd)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = cwd
	cmd.Env = local.Environment(spec.Env)
	cmd.Stderr = log
	r, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	rows, err := parseGeminiList(r, cwd)
	// Drain stdout even when parsing ends early, so the child can exit.
	if err != nil {
		_, _ = io.Copy(io.Discard, r)
	}
	exit := cmd.Wait()
	if exit != nil {
		return nil, fmt.Errorf("Gemini --list-sessions: %w", exit)
	}
	if err != nil {
		return nil, err
	}
	return rows, nil
}

var geminiHeader = regexp.MustCompile(`^Available sessions for this project \(([0-9]+)\):$`)
var geminiRow = regexp.MustCompile(`^\s*[0-9]+\.\s+(.*?)\s+\([^)]*\)\s+\[([a-fA-F0-9-]{36})\]\s*$`)

func parseGeminiList(r io.Reader, cwd string) ([]session.Record, error) {
	rows := []session.Record{}
	expected := -1
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), 1<<20)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "No previous sessions found for this project." {
			expected = 0
			continue
		}
		if match := geminiHeader.FindStringSubmatch(line); match != nil {
			var err error
			expected, err = strconv.Atoi(match[1])
			if err != nil {
				return nil, err
			}
			continue
		}
		if match := geminiRow.FindStringSubmatch(line); match != nil && uuid.MatchString(match[2]) {
			rows = append(rows, session.Record{Agent: "gemini", ID: match[2], Cwd: cwd, Title: match[1]})
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(rows) != expected {
		return nil, fmt.Errorf("unrecognized or incomplete Gemini --list-sessions output (read %d rows, expected %d)", len(rows), expected)
	}
	return rows, nil
}
