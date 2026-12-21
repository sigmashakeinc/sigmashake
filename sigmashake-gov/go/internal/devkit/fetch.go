package devkit

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrHashMismatch = errors.New("devkit: sha256 mismatch")
	ErrTooLarge     = errors.New("devkit: size cap exceeded")
	ErrUnsafePath   = errors.New("devkit: archive entry escapes the target directory")
)

type httpStatusError struct {
	code int
	url  string
}

func (e *httpStatusError) Error() string { return fmt.Sprintf("HTTP %d from %s", e.code, e.url) }

func isNotFound(err error) bool {
	var h *httpStatusError
	return errors.As(err, &h) && h.code == http.StatusNotFound
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme == "https" {
		return nil
	}
	h := u.Hostname()
	if ip := net.ParseIP(h); u.Scheme == "http" && (h == "localhost" || (ip != nil && ip.IsLoopback())) {
		return nil
	}
	return fmt.Errorf("devkit: refusing non-HTTPS URL %s", raw)
}

func (k *kit) client() *http.Client {
	c := *k.o.HTTP
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := checkURL(req.URL.String()); err != nil {
			return err
		}
		if len(via) > 8 {
			return errors.New("too many redirects")
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
	return &c
}

func (k *kit) tmpDir() (string, error) {
	d := filepath.Join(k.o.Root, "tmp")
	return d, os.MkdirAll(d, 0o700)
}

func (k *kit) open(ctx context.Context, raw string) (*http.Response, error) {
	if err := checkURL(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := k.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &httpStatusError{code: resp.StatusCode, url: raw}
	}
	return resp, nil
}

func (k *kit) download(ctx context.Context, raw, wantSHA string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, k.o.Timeout)
	defer cancel()
	k.say("download %s", raw)
	resp, err := k.open(ctx, raw)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	dir, err := k.tmpDir()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "dl-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, k.o.MaxBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
	case n > k.o.MaxBytes:
		err = ErrTooLarge
	case !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), wantSHA):
		err = fmt.Errorf("%w for %s", ErrHashMismatch, filepath.Base(raw))
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (k *kit) fetchText(ctx context.Context, raw string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, k.o.Timeout)
	defer cancel()
	resp, err := k.open(ctx, raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	const limit = 1 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && len(b) > limit {
		err = ErrTooLarge
	}
	return b, err
}

type extractor struct {
	dest    string
	max     int64
	written int64
	links   []string
}

func newExtractor(dest string, max int64) (*extractor, error) {
	real, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return nil, err
	}
	return &extractor{dest: real, max: max}, nil
}

func extractArchive(src, file, dest string, max int64) error {
	x, err := newExtractor(dest, max)
	if err != nil {
		return err
	}
	if strings.HasSuffix(file, ".zip") {
		return x.zip(src)
	}
	return x.tarGz(src)
}

func (x *extractor) within(p string) bool {
	return p == x.dest || strings.HasPrefix(p, x.dest+string(filepath.Separator))
}

func (x *extractor) path(name string) (string, error) {
	loc := filepath.FromSlash(strings.ReplaceAll(name, "\\", "/"))
	if !filepath.IsLocal(loc) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	return filepath.Join(x.dest, loc), nil
}

func (x *extractor) dir(p string) (string, error) {
	anc := p
	for {
		if _, err := os.Stat(anc); err == nil {
			break
		}
		up := filepath.Dir(anc)
		if up == anc {
			break
		}
		anc = up
	}
	if real, err := filepath.EvalSymlinks(anc); err != nil || !x.within(real) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, p)
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if !x.within(real) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, p)
	}
	return real, nil
}

func (x *extractor) file(p string, mode fs.FileMode, size int64, r io.Reader) error {
	if size > x.max-x.written {
		return ErrTooLarge
	}
	parent, err := x.dir(filepath.Dir(p))
	if err != nil {
		return err
	}
	p = filepath.Join(parent, filepath.Base(p))
	_ = os.Remove(p)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()|0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, x.max-x.written+1))
	x.written += n
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && x.written > x.max {
		err = ErrTooLarge
	}
	return err
}

func (x *extractor) symlink(p, target string) error {
	parent, err := x.dir(filepath.Dir(p))
	if err != nil {
		return err
	}
	t := filepath.FromSlash(target)
	if filepath.IsAbs(t) || strings.HasPrefix(target, "/") || strings.HasPrefix(target, `\`) || !x.within(filepath.Join(parent, t)) {
		return fmt.Errorf("%w: link %q", ErrUnsafePath, target)
	}
	p = filepath.Join(parent, filepath.Base(p))
	_ = os.Remove(p)
	if err := os.Symlink(target, p); err != nil {
		return err
	}
	x.links = append(x.links, p)
	return nil
}

func (x *extractor) checkLinks() error {
	for _, p := range x.links {
		real, err := filepath.EvalSymlinks(p)
		if err != nil || !x.within(real) {
			_ = os.Remove(p)
			return fmt.Errorf("%w: link %q", ErrUnsafePath, filepath.Base(p))
		}
	}
	return nil
}

func (x *extractor) tarGz(src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return x.checkLinks()
		}
		if err != nil {
			return err
		}
		if err := x.tarEntry(h, tr); err != nil {
			return err
		}
	}
}

func (x *extractor) tarEntry(h *tar.Header, r io.Reader) error {
	if h.Typeflag == tar.TypeXGlobalHeader {
		return nil
	}
	p, err := x.path(h.Name)
	if err != nil {
		return err
	}
	switch h.Typeflag {
	case tar.TypeDir:
		_, err = x.dir(p)
	case tar.TypeReg:
		err = x.file(p, fs.FileMode(h.Mode), h.Size, r)
	case tar.TypeSymlink:
		err = x.symlink(p, h.Linkname)
	default:
		err = fmt.Errorf("devkit: unsupported tar entry type %q for %q", h.Typeflag, h.Name)
	}
	return err
}

func (x *extractor) zip(src string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, e := range zr.File {
		p, err := x.path(e.Name)
		if err != nil {
			return err
		}
		mode := e.Mode()
		switch {
		case mode&fs.ModeSymlink != 0:
			return fmt.Errorf("devkit: unsupported zip symlink %q", e.Name)
		case e.FileInfo().IsDir():
			_, err = x.dir(p)
		case e.UncompressedSize64 > uint64(x.max-x.written):
			return ErrTooLarge
		default:
			var rc io.ReadCloser
			if rc, err = e.Open(); err == nil {
				err = x.file(p, mode, int64(e.UncompressedSize64), rc)
				_ = rc.Close()
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func stripTop(dir string) string {
	es, err := os.ReadDir(dir)
	if err == nil && len(es) == 1 && es[0].IsDir() {
		return filepath.Join(dir, es[0].Name())
	}
	return dir
}

func findFile(root, name string) string {
	best, bestDepth := "", 1<<30
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != name {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if depth := strings.Count(rel, string(filepath.Separator)); depth < bestDepth {
			best, bestDepth = p, depth
		}
		return nil
	})
	return best
}
