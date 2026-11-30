package catalog

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func zipData(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, "executable")
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func TestBinaryInstallRollbackAndCache(t *testing.T) {
	payload := zipData(t, "bin/agent")
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = w.Write(payload) }))
	defer srv.Close()
	prev := client
	client = srv.Client()
	defer func() { client = prev }()
	sum := sha256.Sum256(payload)
	target := Binary{Archive: srv.URL, Cmd: "./bin/agent", SHA256: hex.EncodeToString(sum[:])}
	m := Manager{Home: t.TempDir()}
	e := Entry{ID: "example", Version: "1"}
	e.Distribution.Binary = map[string]Binary{Platform(): target}
	i, err := m.installEntry(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(i.Launch.Command); string(data) != "executable" {
		t.Fatal("missing executable")
	}
	if _, err = m.installEntry(context.Background(), e); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	target.SHA256 = strings.Repeat("a", 64)
	e.Distribution.Binary[Platform()] = target
	e.Version = "2"
	if _, err = m.installEntry(context.Background(), e); err == nil {
		t.Fatal("bad digest accepted")
	}
	current, err := m.Installed("example")
	if err != nil || current.Version != "1" {
		t.Fatal(current, err)
	}
}
func TestRejectArchiveEscapes(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../outside"})
	_ = tw.Close()
	_ = gz.Close()
	for _, payload := range [][]byte{zipData(t, "../outside"), zipData(t, "/absolute"), buf.Bytes()} {
		dir := t.TempDir()
		path := filepath.Join(dir, "download")
		if err := os.WriteFile(path, payload, 0600); err != nil {
			t.Fatal(err)
		}
		f, _ := os.Open(path)
		root, _ := os.OpenRoot(dir)
		if err := unpack(root, f, int64(len(payload)), "agent"); err == nil {
			t.Fatal("archive escape accepted")
		}
		f.Close()
		root.Close()
	}
}
func TestDistributionSelection(t *testing.T) {
	e := Entry{}
	e.Distribution.Npx = &Package{Package: "example@1"}
	e.Distribution.Binary = map[string]Binary{"linux-x86_64": {Cmd: "./example"}}
	if e.Kind("linux-x86_64") != "binary" || e.Kind("linux-x86_64-musl") != "npx" {
		t.Fatal(e)
	}
	for _, s := range []string{"some-tool==1.2.3", "some-tool@1.2.3"} {
		name, p, err := pythonSpec(s)
		if name != "some-tool" || p != "some-tool==1.2.3" || err != nil {
			t.Fatal(name, p, err)
		}
	}
}
