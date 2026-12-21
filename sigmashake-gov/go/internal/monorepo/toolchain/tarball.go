package toolchain

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxMetaBytes    = 16 << 20
	maxArchiveBytes = 1 << 30
	maxExtractBytes = 2 << 30
	nodeMajor       = "v24."
)

type release struct {
	Version string
	URL     string
	SHA256  string
}

func (e *Env) getBytes(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, e.NetTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMetaBytes))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	return data, nil
}

func goArch(arch string) (string, bool) {
	switch arch {
	case "amd64", "arm64", "386":
		return arch, true
	case "arm":
		return "armv6l", true
	}
	return "", false
}

func nodeArch(arch string) (string, bool) {
	switch arch {
	case "amd64":
		return "x64", true
	case "arm64":
		return "arm64", true
	case "arm":
		return "armv7l", true
	}
	return "", false
}

func (e *Env) latestGo(ctx context.Context) (release, error) {
	arch, ok := goArch(e.GOARCH)
	if !ok {
		return release{}, fmt.Errorf("no Go archive for architecture %s", e.GOARCH)
	}
	data, err := e.getBytes(ctx, e.GoDLURL)
	if err != nil {
		return release{}, err
	}
	var list []tarballGoVersion
	if err := json.Unmarshal(data, &list); err != nil {
		return release{}, fmt.Errorf("parse Go release list: %w", err)
	}
	best, ok := tarballPickGo(list, arch, e.GoFileBase)
	if !ok {
		return release{}, errors.New("no stable Go archive found for linux-" + arch)
	}
	return best, nil
}

type tarballGoFile struct {
	Filename string `json:"filename"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	SHA256   string `json:"sha256"`
	Kind     string `json:"kind"`
}

type tarballGoVersion struct {
	Version string          `json:"version"`
	Stable  bool            `json:"stable"`
	Files   []tarballGoFile `json:"files"`
}

func tarballLastGoFile(files []tarballGoFile, arch string) (tarballGoFile, bool) {
	var found tarballGoFile
	ok := false
	for _, f := range files {
		if f.OS == "linux" && f.Arch == arch && f.Kind == "archive" && f.SHA256 != "" {
			found, ok = f, true
		}
	}
	return found, ok
}

func tarballPickGo(list []tarballGoVersion, arch, fileBase string) (release, bool) {
	var best release
	var bestV version
	for _, r := range list {
		v, ok := parseVersion(r.Version)
		if !r.Stable || !ok || (best.URL != "" && !bestV.less(v)) {
			continue
		}
		if f, found := tarballLastGoFile(r.Files, arch); found {
			best = release{Version: r.Version, URL: fileBase + f.Filename, SHA256: f.SHA256}
			bestV = v
		}
	}
	return best, best.URL != ""
}

func (e *Env) latestNode(ctx context.Context) (release, error) {
	arch, ok := nodeArch(e.GOARCH)
	if !ok {
		return release{}, fmt.Errorf("no Node.js archive for architecture %s", e.GOARCH)
	}
	data, err := e.getBytes(ctx, e.NodeDistURL+"index.json")
	if err != nil {
		return release{}, err
	}
	var list []tarballNodeVersion
	if err := json.Unmarshal(data, &list); err != nil {
		return release{}, fmt.Errorf("parse Node.js index: %w", err)
	}
	bestVer := tarballPickNode(list)
	if bestVer == "" {
		return release{}, errors.New("no Node.js 24 LTS release found in the index")
	}
	file := "node-" + bestVer + "-linux-" + arch + ".tar.gz"
	sums, err := e.getBytes(ctx, e.NodeDistURL+bestVer+"/SHASUMS256.txt")
	if err != nil {
		return release{}, err
	}
	sum, ok := tarballNodeSum(string(sums), file)
	if !ok {
		return release{}, errors.New("no checksum for " + file + " in SHASUMS256.txt")
	}
	return release{Version: bestVer, URL: e.NodeDistURL + bestVer + "/" + file, SHA256: sum}, nil
}

type tarballNodeVersion struct {
	Version string          `json:"version"`
	LTS     json.RawMessage `json:"lts"`
}

func tarballIsLTS(raw json.RawMessage) bool {
	lts := strings.TrimSpace(string(raw))
	return lts != "false" && lts != "" && lts != "null"
}

func tarballPickNode(list []tarballNodeVersion) string {
	var bestVer string
	var bestV version
	for _, r := range list {
		v, ok := parseVersion(r.Version)
		if !ok || !strings.HasPrefix(r.Version, nodeMajor) || !tarballIsLTS(r.LTS) {
			continue
		}
		if bestVer == "" || bestV.less(v) {
			bestVer, bestV = r.Version, v
		}
	}
	return bestVer
}

func tarballNodeSum(sums, file string) (string, bool) {
	for _, line := range strings.Split(sums, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == file {
			return f[0], true
		}
	}
	return "", false
}

func (e *Env) tarballStrategy(ctx context.Context, id string) ([]Action, string) {
	home := e.Home
	dest := e.join(home, ".local", id)
	var resolve func(context.Context) (release, error)
	var generic, manual string
	switch id {
	case "go":
		resolve = e.latestGo
		generic = "download the newest stable Go from " + e.GoDLURL + ", check its sha256, extract to ~/.local/go"
		manual = "install Go from https://go.dev/dl/"
		if _, ok := goArch(e.GOARCH); !ok {
			return nil, manual
		}
	default:
		resolve = e.latestNode
		generic = "download the newest Node.js 24 LTS from " + e.NodeDistURL + ", check its sha256, extract to ~/.local/node"
		manual = "install Node.js 24 LTS from https://nodejs.org/en/download"
		if _, ok := nodeArch(e.GOARCH); !ok {
			return nil, manual
		}
	}
	var rel *release
	if r, err := resolve(ctx); err == nil {
		rel = &r
	}
	verb := "extract to"
	if _, err := os.Stat(filepath.FromSlash(dest)); err == nil {
		verb = "replace"
		generic = strings.Replace(generic, "extract to", verb, 1)
	}
	show := generic
	if rel != nil {
		show = "download " + rel.URL + ", check sha256 " + rel.SHA256 + ", " + verb + " ~/.local/" + id
	}
	act := Action{
		Show: show,
		Fn: func(ctx context.Context) error {
			r := rel
			if r == nil {
				got, err := resolve(ctx)
				if err != nil {
					return err
				}
				r = &got
			}
			return e.installTarball(ctx, *r, dest)
		},
	}
	return []Action{act}, manual
}

func (e *Env) installTarball(ctx context.Context, rel release, dest string) error {
	work, err := os.MkdirTemp(e.TempDir, "ssg-mono-dl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, "archive.tar.gz")
	got, err := e.download(ctx, rel.URL, archive)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, rel.SHA256) {
		return fmt.Errorf("checksum mismatch for %s: want %s, got %s", rel.URL, rel.SHA256, got)
	}
	parent := filepath.Dir(filepath.FromSlash(dest))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".ssg-staging-")
	if err != nil {
		return err
	}
	if err := extractTarGz(archive, staging); err != nil {
		os.RemoveAll(staging)
		return err
	}
	return swapDir(staging, filepath.FromSlash(dest))
}

func swapDir(staging, final string) error {
	backup := final + ".ssg-old"
	if err := os.RemoveAll(backup); err != nil {
		os.RemoveAll(staging)
		return err
	}
	hadOld := true
	if err := os.Rename(final, backup); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			os.RemoveAll(staging)
			return err
		}
		hadOld = false
	}
	if err := os.Rename(staging, final); err != nil {
		os.RemoveAll(staging)
		if hadOld {
			if rerr := os.Rename(backup, final); rerr != nil {
				return fmt.Errorf("%w (the old tree is at %s)", err, backup)
			}
		}
		return err
	}
	os.RemoveAll(backup)
	return nil
}

func (e *Env) download(ctx context.Context, url, file string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	f, err := os.Create(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchiveBytes+1))
	if err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	if n > maxArchiveBytes {
		return "", fmt.Errorf("download %s: archive is too large", url)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer zr.Close()
	realDest, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	var written int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		if err := tarballExtractEntry(tr, hdr, dest, realDest, &written); err != nil {
			return err
		}
	}
}

func tarballExtractEntry(tr *tar.Reader, hdr *tar.Header, dest, realDest string, written *int64) error {
	rel, ok, err := stripFirst(hdr.Name)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	target := filepath.Join(dest, filepath.FromSlash(rel))
	switch hdr.Typeflag {
	case tar.TypeDir, tar.TypeReg, tar.TypeSymlink:
		if err := checkParent(realDest, target, hdr.Name); err != nil {
			return err
		}
	}
	switch hdr.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(target, 0o755)
	case tar.TypeReg:
		return tarballExtractFile(tr, hdr, target, written)
	case tar.TypeSymlink:
		return tarballExtractLink(hdr, realDest, target)
	}
	return nil
}

func tarballExtractFile(tr *tar.Reader, hdr *tar.Header, target string, written *int64) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe file %q in archive: a symlink has this name", hdr.Name)
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, hdr.FileInfo().Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(tr, maxExtractBytes-*written+1))
	cerr := out.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	*written += n
	if *written > maxExtractBytes {
		return errors.New("archive is too large after extraction")
	}
	return nil
}

func tarballExtractLink(hdr *tar.Header, realDest, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := checkLink(realDest, target, hdr.Name, hdr.Linkname); err != nil {
		return err
	}
	return os.Symlink(hdr.Linkname, target)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func checkParent(realDest, target, name string) error {
	for p := filepath.Dir(target); ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); err == nil {
			real, err := filepath.EvalSymlinks(p)
			if err != nil || !within(realDest, real) {
				return fmt.Errorf("unsafe path %q in archive: it goes through a symlink out of the target", name)
			}
			return nil
		}
		if next := filepath.Dir(p); next == p {
			return nil
		}
	}
}

func checkLink(realDest, target, name, link string) error {
	bad := fmt.Errorf("unsafe symlink %q in archive", name)
	if path.IsAbs(link) || strings.HasPrefix(link, `\`) || filepath.IsAbs(link) || tarballDotDotAfterName(link) {
		return bad
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil || !within(realDest, parent) || !within(realDest, filepath.Join(parent, filepath.FromSlash(link))) {
		return bad
	}
	return nil
}

func tarballDotDotAfterName(link string) bool {
	named := false
	for _, part := range strings.Split(link, "/") {
		switch part {
		case "..":
			if named {
				return true
			}
		case "", ".":
		default:
			named = true
		}
	}
	return false
}

func stripFirst(name string) (string, bool, error) {
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false, fmt.Errorf("unsafe path %q in archive", name)
	}
	parts := strings.SplitN(clean, "/", 2)
	if len(parts) < 2 {
		return "", false, nil
	}
	rel := path.Clean(parts[1])
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false, fmt.Errorf("unsafe path %q in archive", name)
	}
	return rel, true, nil
}
