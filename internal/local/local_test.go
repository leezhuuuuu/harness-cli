package local

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConfiguredPathIsUsedForProgramLookup(t *testing.T) {
	dir := t.TempDir()
	name := "only-in-agent-path"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(name); err == nil {
		t.Skip("name already present")
	}
	cmd := Command{Command: name, Env: map[string]string{"PATH": dir}}
	path, err := cmd.Executable(t.TempDir())
	if err != nil || path != file {
		t.Fatal(path, err)
	}
}
