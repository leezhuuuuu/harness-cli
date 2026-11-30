// Package catalog resolves the ACP Registry used by Zed and installs versioned
// adapters. A small manifest switches versions only after installation succeeds.
package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/leezhuuuuu/harness-cli/internal/local"
)

const RegistryURL = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

type Binary struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	SHA256  string            `json:"sha256"`
}
type Package struct {
	Package string            `json:"package"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}
type Entry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	Description  string `json:"description"`
	Distribution struct {
		Binary map[string]Binary `json:"binary"`
		Npx    *Package          `json:"npx"`
		Uvx    *Package          `json:"uvx"`
	} `json:"distribution"`
}
type Registry struct {
	Version string  `json:"version"`
	Agents  []Entry `json:"agents"`
}
type Installation struct {
	ID      string        `json:"id"`
	Version string        `json:"version"`
	Kind    string        `json:"distribution"`
	Launch  local.Command `json:"launch"`
	BinDir  string        `json:"binDir,omitempty"`
}
type Manager struct {
	Home string
	Log  io.Writer
}

var client = &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) > 10 {
		return fmt.Errorf("invalid download redirect")
	}
	return nil
}}

func get(ctx context.Context, address string) (io.ReadCloser, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("expected an HTTPS download URL")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "harness-cli")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("download %s: %s", u.Host, res.Status)
	}
	return res.Body, nil
}
func (m Manager) Index(ctx context.Context, refresh bool) (Registry, error) {
	var index Registry
	path := filepath.Join(m.Home, "registry.json")
	data, err := os.ReadFile(path)
	fetch := refresh || errors.Is(err, os.ErrNotExist)
	if fetch {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		body, e := get(ctx, RegistryURL)
		if e != nil {
			return index, e
		}
		defer body.Close()
		data, err = io.ReadAll(io.LimitReader(body, (8<<20)+1))
		if len(data) > 8<<20 {
			return index, fmt.Errorf("registry exceeds 8 MiB")
		}
	}
	if err != nil {
		return index, err
	}
	if err = json.Unmarshal(data, &index); err != nil {
		return index, fmt.Errorf("decode registry (refresh with 'agents --refresh'): %w", err)
	}
	if !strings.HasPrefix(index.Version, "1.") || len(index.Agents) == 0 {
		return index, fmt.Errorf("unsupported or empty registry %q", index.Version)
	}
	seen := map[string]bool{}
	for _, e := range index.Agents {
		if !local.ValidID(e.ID) || seen[e.ID] {
			return index, fmt.Errorf("invalid or repeated registry ID %q", e.ID)
		}
		seen[e.ID] = true
	}
	if fetch {
		err = local.Write(path, data)
	}
	sort.Slice(index.Agents, func(i, j int) bool { return index.Agents[i].ID < index.Agents[j].ID })
	return index, err
}
func Platform() string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	if arch == "" {
		arch = runtime.GOARCH
	}
	key := runtime.GOOS + "-" + arch
	if runtime.GOOS == "linux" {
		if matches, _ := filepath.Glob("/lib/ld-musl-*.so.1"); len(matches) > 0 {
			key += "-musl"
		}
	}
	return key
}
func (e Entry) Kind(target string) string {
	switch {
	case e.Distribution.Binary[target].Cmd != "":
		return "binary"
	case e.Distribution.Npx != nil:
		return "npx"
	case e.Distribution.Uvx != nil:
		return "uvx"
	default:
		return "unavailable"
	}
}

func (m Manager) Installed(id string) (Installation, error) {
	var i Installation
	if !local.ValidID(id) {
		return i, fmt.Errorf("invalid registry agent %q", id)
	}
	b, err := os.ReadFile(filepath.Join(m.Home, "installed", id+".json"))
	if err != nil {
		return i, err
	}
	err = json.Unmarshal(b, &i)
	if err == nil && (i.ID != id || i.Launch.Command == "") {
		err = fmt.Errorf("invalid installation manifest for %s", id)
	}
	return i, err
}
func (m Manager) Resolve(ctx context.Context, id string, c local.Agent) (local.Command, error) {
	if c.Command.Command != "" {
		cmd := c.Command
		cmd.Command = local.ExpandHome(cmd.Command)
		for i, arg := range cmd.Args {
			cmd.Args[i] = local.ExpandHome(arg)
		}
		return cmd, nil
	}
	i, err := m.Installed(id)
	if errors.Is(err, os.ErrNotExist) && c.Type != "registry" {
		if cmd, ok := System(id); ok {
			cmd.Env = c.Env
			return cmd, nil
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		i, err = m.Install(ctx, id, false)
	}
	if err != nil {
		return local.Command{}, err
	}
	cmd := i.Launch
	cmd.Env = local.MergeEnv(cmd.Env, c.Env)
	if i.BinDir != "" {
		path, ok := cmd.Env["PATH"]
		if !ok {
			path = os.Getenv("PATH")
		}
		cmd.Env["PATH"] = i.BinDir + string(os.PathListSeparator) + path
	}
	return cmd, nil
}
func (m Manager) Install(ctx context.Context, id string, refresh bool) (Installation, error) {
	var result Installation
	idx, err := m.Index(ctx, refresh)
	if err != nil {
		return result, err
	}
	for _, e := range idx.Agents {
		if e.ID == id {
			return m.installEntry(ctx, e)
		}
	}
	return result, fmt.Errorf("unknown agent %q; see 'harness agents' or configure agent_servers", id)
}
func (m Manager) installEntry(ctx context.Context, e Entry) (Installation, error) {
	kind := e.Kind(Platform())
	i := Installation{ID: e.ID, Version: e.Version, Kind: kind}
	if kind == "unavailable" {
		return i, fmt.Errorf("%s has no distribution for %s", e.ID, Platform())
	}
	recipe, _ := json.Marshal([]any{e.Distribution, e.Version, Platform(), kind})
	hash := sha256.Sum256(recipe)
	parent := filepath.Join(m.Home, "adapters", e.ID)
	dest := filepath.Join(parent, hex.EncodeToString(hash[:12]))
	if err := os.MkdirAll(parent, 0700); err != nil {
		return i, err
	}
	ready := filepath.Join(dest, ".harness-install.json")
	b, err := os.ReadFile(ready)
	if errors.Is(err, os.ErrNotExist) {
		stage, err := os.MkdirTemp(parent, ".install-")
		if err != nil {
			return i, err
		}
		defer os.RemoveAll(stage)
		if m.Log != nil {
			fmt.Fprintf(m.Log, "Installing %s %s (%s)\n", e.ID, e.Version, kind)
		}
		switch kind {
		case "binary":
			target := e.Distribution.Binary[Platform()]
			cmd, err := installBinary(ctx, stage, target)
			if err != nil {
				return i, err
			}
			i.Launch = local.Command{Command: filepath.Join(dest, cmd), Args: target.Args, Env: target.Env}
		case "npx":
			p := e.Distribution.Npx
			path, err := installNpm(ctx, stage, *p, m.Log)
			if err != nil {
				return i, err
			}
			i.Launch = local.Command{Command: filepath.Join(dest, path), Args: p.Args, Env: p.Env}
			i.BinDir = filepath.Join(dest, "node_modules", ".bin")
			if runtime.GOOS == "windows" && (strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".cjs") || strings.HasSuffix(path, ".mjs")) {
				i.Launch.Args = append([]string{i.Launch.Command}, p.Args...)
				i.Launch.Command = "node"
			}
		case "uvx":
			p := e.Distribution.Uvx
			if _, err := exec.LookPath("uvx"); err != nil {
				return i, fmt.Errorf("%s needs uvx on PATH: %w", e.ID, err)
			}
			name, spec, err := pythonSpec(p.Package)
			if err != nil {
				return i, err
			}
			i.Launch = local.Command{Command: "uvx", Args: append([]string{"--from", spec, name}, p.Args...), Env: p.Env}
		}
		b, err = json.MarshalIndent(i, "", "  ")
		if err != nil {
			return i, err
		}
		if err = local.Write(filepath.Join(stage, ".harness-install.json"), b); err != nil {
			return i, err
		}
		if err = os.Rename(stage, dest); err != nil {
			// Another process may have finished the same immutable recipe.
			if b, err = os.ReadFile(ready); err != nil {
				return i, err
			}
		}
	} else if err != nil {
		return i, err
	}
	if err = json.Unmarshal(b, &i); err != nil {
		return i, err
	}
	return i, local.Write(filepath.Join(m.Home, "installed", e.ID+".json"), b)
}

var npmSpec = regexp.MustCompile(`^((?:@[a-zA-Z0-9_.-]+/)?[a-zA-Z0-9][a-zA-Z0-9_.-]*)(?:@[a-zA-Z0-9][a-zA-Z0-9_.+-]*)?$`)
var pySpec = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._-]*)(?:(?:==|@)([a-zA-Z0-9][a-zA-Z0-9._+-]*))?$`)

func pythonSpec(spec string) (string, string, error) {
	parts := pySpec.FindStringSubmatch(spec)
	if parts == nil {
		return "", "", fmt.Errorf("invalid uvx package %q", spec)
	}
	if parts[2] != "" {
		return parts[1], parts[1] + "==" + parts[2], nil
	}
	return parts[1], parts[1], nil
}
func installNpm(ctx context.Context, stage string, p Package, log io.Writer) (string, error) {
	parts := npmSpec.FindStringSubmatch(p.Package)
	if parts == nil {
		return "", fmt.Errorf("invalid npm package %q", p.Package)
	}
	cmd := exec.CommandContext(ctx, "npm", "install", "--prefix", stage, "--no-save", "--package-lock=false", "--no-audit", "--no-fund", "--", p.Package)
	cmd.Dir = stage
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("install %s with npm: %w", p.Package, err)
	}
	pkg := filepath.Join("node_modules", filepath.FromSlash(parts[1]))
	b, err := os.ReadFile(filepath.Join(stage, pkg, "package.json"))
	if err != nil {
		return "", err
	}
	var meta struct {
		Bin json.RawMessage `json:"bin"`
	}
	if err = json.Unmarshal(b, &meta); err != nil {
		return "", err
	}
	var bin string
	if json.Unmarshal(meta.Bin, &bin) != nil {
		var bins map[string]string
		if err = json.Unmarshal(meta.Bin, &bins); err != nil {
			return "", fmt.Errorf("%s has no executable", parts[1])
		}
		bin = bins[filepath.Base(parts[1])]
		if bin == "" {
			for _, v := range bins {
				if bin != "" && bin != v {
					return "", fmt.Errorf("ambiguous npm executable for %s", parts[1])
				}
				bin = v
			}
		}
	}
	if !filepath.IsLocal(bin) {
		return "", fmt.Errorf("invalid npm executable path %q", bin)
	}
	rel := filepath.Join(pkg, bin)
	st, err := os.Stat(filepath.Join(stage, rel))
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("invalid executable %s", rel)
	}
	return rel, nil
}
