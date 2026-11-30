// Package local holds local configuration and atomic, private state files.
package local

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tidwall/jsonc"
)

type Command struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type Agent struct {
	Type string `json:"type"`
	Command
	Native  []string `json:"native,omitempty"`
	Desktop []string `json:"desktop,omitempty"`
}
type Config struct {
	Agents map[string]Agent `json:"agent_servers"`
}

func Home() (string, error) {
	if dir := os.Getenv("HARNESS_HOME"); dir != "" {
		return filepath.Abs(dir)
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "harness-cli"), nil
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".local", "share", "harness-cli"), nil
}

func ConfigAt(path string) (Config, error) {
	explicit := path != ""
	if !explicit {
		path = os.Getenv("HARNESS_CONFIG")
		explicit = path != ""
	}
	if !explicit {
		dir := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(dir) {
			home, err := os.UserHomeDir()
			if err != nil {
				return Config{}, err
			}
			dir = filepath.Join(home, ".config")
		}
		path = filepath.Join(dir, "harness-cli", "config.json")
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err = json.Unmarshal(jsonc.ToJSON(b), &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

var registryID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$")

func ValidID(s string) bool { return registryID.MatchString(s) }
func (c Config) ResolveID(name string) string {
	if _, exists := c.Agents[name]; exists {
		return name
	}
	switch name {
	case "antigravity":
		return "antigravity-acp"
	case "codex":
		return "codex-acp"
	case "claude", "claude-code":
		return "claude-acp"
	case "pi":
		return "pi-acp"
	case "copilot":
		return "github-copilot-cli"
	case "pool":
		return "poolside"
	default:
		return name
	}
}

func ExpandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		if h, e := os.UserHomeDir(); e == nil {
			return filepath.Join(h, path[2:])
		}
	}
	return path
}
func Directory(path string) (string, error) {
	if path == "" {
		path = "."
	}
	dir, err := filepath.Abs(ExpandHome(path))
	if err != nil {
		return "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, nil
}
func MergeEnv(base, override map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}
func Environment(extra map[string]string) []string {
	env := os.Environ()
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

func Write(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// Executable resolves an explicitly supplied PATH in the same environment
// the agent receives. os/exec otherwise searches the parent's PATH first.
func (c Command) Executable(cwd string) (string, error) {
	name := ExpandHome(c.Command)
	if filepath.IsAbs(name) {
		return name, nil
	}
	if filepath.Base(name) != name {
		return filepath.Join(cwd, name), nil
	}
	path, ok := c.Env["PATH"]
	if !ok {
		return exec.LookPath(name)
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if exe, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return exe, nil
		}
	}
	return "", fmt.Errorf("%s is absent from the configured PATH: %w", name, exec.ErrNotFound)
}
