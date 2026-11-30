package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/leezhuuuuu/harness-cli/internal/acp"
	"github.com/leezhuuuuu/harness-cli/internal/catalog"
	"github.com/leezhuuuuu/harness-cli/internal/local"
	"github.com/leezhuuuuu/harness-cli/internal/native"
	"github.com/leezhuuuuu/harness-cli/internal/session"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := execute(ctx, os.Args[1:])
	stop()
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "harness:", err)
	if errors.Is(err, context.Canceled) {
		os.Exit(130)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		os.Exit(124)
	}
	os.Exit(1)
}

type app struct {
	o       options
	cfg     local.Config
	mgr     catalog.Manager
	store   session.Store
	id, cmd string
}

func execute(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Println(acp.Version)
		return nil
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		fmt.Println(usage)
		return nil
	}
	o, err := parse(args[1:])
	if err != nil {
		return err
	}
	if err = o.validate(args[0]); err != nil {
		return err
	}
	if o.timeout != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	h, err := local.Home()
	if err != nil {
		return err
	}
	cfg, err := local.ConfigAt(o.config)
	if err != nil {
		return err
	}
	a := app{cmd: args[0], o: o, cfg: cfg, mgr: catalog.Manager{Home: h, Log: os.Stderr}, store: session.Store{Path: filepath.Join(h, "sessions.db")}}
	if len(o.pos) > 0 {
		a.id = cfg.ResolveID(o.pos[0])
		if strings.ContainsRune(a.id, 0) || a.id == "" {
			return fmt.Errorf("invalid agent ID")
		}
	}
	switch a.cmd {
	case "agents":
		return a.agents(ctx)
	case "install":
		if cfg.Agents[a.id].Command.Command != "" {
			return fmt.Errorf("%s uses a custom command; run 'harness doctor %s' to check it", a.id, a.id)
		}
		i, err := a.mgr.Install(ctx, a.id, o.refresh)
		if err != nil {
			return err
		}
		if o.json {
			return output(i)
		}
		fmt.Printf("%s %s (%s)\n", i.ID, i.Version, i.Kind)
		return nil
	case "locate", "open":
		return a.handoff(ctx)
	case "sessions":
		if !o.sync {
			return a.sessions()
		}
	}
	return a.online(ctx)
}

func output(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }
func (a app) agents(ctx context.Context) error {
	idx, err := a.mgr.Index(ctx, a.o.refresh)
	if err != nil {
		return err
	}
	type row struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Version   string `json:"version,omitempty"`
		Kind      string `json:"distribution"`
		Installed string `json:"installed,omitempty"`
	}
	byID := map[string]row{}
	for _, e := range idx.Agents {
		r := row{ID: e.ID, Name: e.Name, Version: e.Version, Kind: e.Kind(catalog.Platform())}
		if ins, err := a.mgr.Installed(e.ID); err == nil {
			r.Installed = ins.Version
		} else if _, ok := catalog.System(e.ID); ok {
			r.Installed = "PATH"
		}
		byID[e.ID] = r
	}
	for id, c := range a.cfg.Agents {
		if c.Command.Command != "" {
			byID[id] = row{ID: id, Name: id, Kind: "custom"}
		}
	}
	rows := make([]row, 0, len(byID))
	for _, r := range byID {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	if a.o.json {
		return output(rows)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\tNAME\tVERSION\tSOURCE\tINSTALLED")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.ID, r.Name, r.Version, r.Kind, r.Installed)
	}
	return w.Flush()
}
func (a app) sessions() error {
	cwd := a.o.cwd
	var err error
	if cwd != "" {
		cwd, err = local.Directory(cwd)
		if err != nil {
			return err
		}
	}
	rows, err := a.store.List(a.id, cwd)
	if err != nil {
		return err
	}
	if a.o.json {
		return output(rows)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\tSESSION ID\tUPDATED\tPROJECT\tTITLE")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", readable(r.Agent), readable(r.ID), r.Updated, readable(r.Cwd), readable(r.Title))
	}
	return w.Flush()
}
func (a app) handoff(ctx context.Context) error {
	id := a.o.pos[1]
	row, found, err := a.store.Get(a.id, id)
	if err != nil {
		return err
	}
	if !found && a.o.cwd == "" {
		return fmt.Errorf("session not indexed; sync %s or supply its original --cwd", a.id)
	}
	if !found {
		row = session.Record{Agent: a.id, ID: id}
	}
	if a.o.cwd != "" {
		row.Cwd, err = local.Directory(a.o.cwd)
		if err != nil {
			return err
		}
	}
	settings := a.cfg.Agents[a.id]
	plan, err := native.Describe(row, settings)
	if err != nil {
		return err
	}
	if a.cmd == "locate" {
		if a.o.json {
			return output(plan)
		}
		fmt.Printf("Agent: %s\nSession: %s\nProject: %s\n", readable(a.id), readable(id), readable(row.Cwd))
		if row.Title != "" {
			fmt.Println("Title:", readable(row.Title))
		}
		if len(plan.Native) > 0 {
			b, _ := json.Marshal(plan.Native)
			fmt.Printf("Native argv: %s\n", b)
		}
		if plan.URL != "" {
			fmt.Println("Desktop:", plan.URL)
		}
		if len(plan.Desktop) > 0 {
			b, _ := json.Marshal(plan.Desktop)
			fmt.Printf("Desktop argv: %s\n", b)
		}
		if plan.StoreFile != "" {
			fmt.Println("Store:", readable(plan.StoreFile))
		}
		if plan.Note != "" {
			fmt.Println(plan.Note)
		}
		return nil
	}
	argv := plan.Native
	if a.o.app {
		argv = plan.Desktop
		if plan.URL != "" {
			switch runtime.GOOS {
			case "darwin":
				argv = []string{"open", plan.URL}
			case "windows":
				argv = []string{"rundll32", "url.dll,FileProtocolHandler", plan.URL}
			default:
				argv = []string{"xdg-open", plan.URL}
			}
		}
	}
	if len(argv) == 0 {
		return fmt.Errorf("no configured handoff for this target. %s Use 'harness history' or 'harness resume' with the session ID", plan.Note)
	}
	if plan.Note != "" {
		fmt.Fprintln(os.Stderr, plan.Note)
	}
	cmd := local.Command{Command: argv[0], Args: argv[1:], Env: settings.Env}
	// Registry binaries and npm packages can also supply the native program.
	// Prefer the user's native executable when it is already installed.
	if _, err := cmd.Executable(row.Cwd); err != nil && !a.o.app && len(settings.Native) == 0 {
		if i, e := a.mgr.Installed(a.id); e == nil {
			if i.BinDir != "" {
				if file, e := exec.LookPath(filepath.Join(i.BinDir, cmd.Command)); e == nil {
					cmd.Command = file
				}
			}
			if i.Kind == "binary" && (a.id == "opencode" || a.id == "opencode-v2" || a.id == "poolside" || a.id == "cursor") {
				cmd.Command = i.Launch.Command
			}
		}
	}
	return launch(ctx, cmd, row.Cwd)
}
func launch(ctx context.Context, spec local.Command, cwd string) error {
	path, err := spec.Executable(cwd)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, path, spec.Args...)
	cmd.Dir = cwd
	cmd.Env = local.Environment(spec.Env)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run %s: %w", spec.Command, err)
	}
	return nil
}
