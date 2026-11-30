package catalog

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxDownload = int64(2 << 30)
const maxExpanded = int64(6 << 30)

func installBinary(ctx context.Context, stage string, t Binary) (string, error) {
	rel, err := member(filepath.ToSlash(t.Cmd))
	if err != nil {
		return "", err
	}
	body, err := get(ctx, t.Archive)
	if err != nil {
		return "", err
	}
	defer body.Close()
	tmp, err := os.CreateTemp(filepath.Dir(stage), ".download-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(body, maxDownload+1))
	if err != nil {
		return "", err
	}
	if n > maxDownload {
		return "", fmt.Errorf("archive exceeds download limit")
	}
	if t.SHA256 != "" && !strings.EqualFold(t.SHA256, hex.EncodeToString(digest.Sum(nil))) {
		return "", fmt.Errorf("SHA-256 mismatch for %s", t.Cmd)
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err = unpack(root, tmp, n, rel); err != nil {
		return "", fmt.Errorf("extract %s: %w", t.Cmd, err)
	}
	st, err := root.Stat(rel)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("expected executable file at %s", t.Cmd)
	}
	return rel, root.Chmod(rel, st.Mode().Perm()|0700)
}

func member(name string) (string, error) {
	if strings.ContainsAny(name, "\\\x00") || !filepath.IsLocal(filepath.FromSlash(name)) || strings.Contains(strings.SplitN(name, "/", 2)[0], ":") {
		return "", fmt.Errorf("invalid archive path %q", name)
	}
	return filepath.Clean(filepath.FromSlash(name)), nil
}

type extractor struct {
	root  *os.Root
	left  int64
	count int
}

func (x *extractor) file(name string, mode os.FileMode, r io.Reader) error {
	if err := x.root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	f, err := x.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|mode.Perm()&0111)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, x.left+1))
	closeErr := f.Close()
	x.left -= n
	if x.left < 0 {
		return fmt.Errorf("expanded archive exceeds limit")
	}
	if err != nil {
		return err
	}
	return closeErr
}
func (x *extractor) link(name, target string, hard bool) error {
	joined := target
	if !hard {
		joined = filepath.ToSlash(filepath.Join(filepath.Dir(name), target))
	}
	if filepath.IsAbs(target) || strings.ContainsAny(target, "\\\x00") {
		return fmt.Errorf("invalid link %q", target)
	}
	if _, err := member(joined); err != nil {
		return err
	}
	if err := x.root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	if hard {
		return x.root.Link(filepath.FromSlash(target), name)
	}
	return x.root.Symlink(filepath.FromSlash(target), name)
}
func (x *extractor) entry(name string) (string, error) {
	x.count++
	if x.count > 200000 {
		return "", fmt.Errorf("too many archive members")
	}
	return member(name)
}
func unpack(root *os.Root, f *os.File, size int64, cmd string) error {
	x := extractor{root: root, left: maxExpanded}
	br := bufio.NewReader(f)
	magic, _ := br.Peek(4)
	switch {
	case len(magic) >= 4 && string(magic[:2]) == "PK":
		z, err := zip.NewReader(f, size)
		if err != nil {
			return err
		}
		for _, entry := range z.File {
			name, err := x.entry(entry.Name)
			if err != nil {
				return err
			}
			if entry.FileInfo().IsDir() {
				if err = root.MkdirAll(name, 0700); err != nil {
					return err
				}
				continue
			}
			r, err := entry.Open()
			if err != nil {
				return err
			}
			if entry.Mode()&os.ModeSymlink != 0 {
				var target []byte
				target, err = io.ReadAll(io.LimitReader(r, 4097))
				if err == nil && len(target) > 4096 {
					err = fmt.Errorf("symlink target too long")
				}
				if err == nil {
					err = x.link(name, string(target), false)
				}
			} else if entry.Mode().IsRegular() {
				err = x.file(name, entry.Mode(), r)
			} else {
				err = fmt.Errorf("unsupported zip member %q", name)
			}
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	case len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		r, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		defer r.Close()
		return x.tar(r)
	case len(magic) >= 3 && string(magic[:3]) == "BZh":
		return x.tar(bzip2.NewReader(br))
	default:
		return x.file(cmd, 0700, br)
	}
}
func (x *extractor) tar(r io.Reader) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := x.entry(h.Name)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = x.root.MkdirAll(name, 0700)
		case tar.TypeReg, tar.TypeRegA:
			err = x.file(name, h.FileInfo().Mode(), tr)
		case tar.TypeSymlink, tar.TypeLink:
			err = x.link(name, h.Linkname, h.Typeflag == tar.TypeLink)
		case tar.TypeXGlobalHeader:
			continue
		default:
			return fmt.Errorf("unsupported tar member %q", name)
		}
		if err != nil {
			return err
		}
	}
}
