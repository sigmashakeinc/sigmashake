package devkit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
)

func (k *kit) assetURL(id string, a Asset) string {
	if b := k.o.BaseURLs[id]; b != "" {
		return strings.TrimRight(b, "/") + "/" + a.File
	}
	return a.URL
}

func (k *kit) stage() (string, error) {
	tmp, err := k.tmpDir()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(tmp, "x-*")
}

func (k *kit) installArchive(ctx context.Context, t Tool) Result {
	a, ok := t.Assets[k.o.GOOS+"/"+k.o.GOARCH]
	if !ok {
		return failed(fmt.Errorf("no %s build for %s/%s", t.ID, k.o.GOOS, k.o.GOARCH), "")
	}
	src, err := k.download(ctx, k.assetURL(t.ID, a), a.SHA256)
	if err != nil {
		return failed(err, NextStepInstall)
	}
	defer os.Remove(src)
	stage, err := k.stage()
	if err != nil {
		return failed(err, "")
	}
	defer os.RemoveAll(stage)
	if err := extractArchive(src, a.File, stage, k.o.MaxBytes); err != nil {
		return failed(err, NextStepInstall)
	}
	root := stripTop(stage)
	if t.ID == IDNode {
		err = k.placeNode(root)
	} else {
		err = k.placeBin(root, t.Bin)
	}
	if err != nil {
		return failed(err, NextStepInstall)
	}
	return k.verifyInstalled(ctx, t)
}

func (k *kit) verifyInstalled(ctx context.Context, t Tool) Result {
	p := k.managedPath(t)
	v, err := k.runVersion(ctx, p, t.VersionArg)
	if err != nil {
		return failed(fmt.Errorf("installed %s does not run: %w", t.ID, err), NextStepInstall)
	}
	return Result{Status: StatusInstalled, Source: sourceDevkit, Version: v, Path: p}
}

func (k *kit) placeBin(root, bin string) error {
	name := bin + k.exeExt()
	src := findFile(root, name)
	if src == "" {
		return fmt.Errorf("%s is not in the archive", name)
	}
	dst := filepath.Join(k.o.BinDir, name)
	if err := k.guardWrite(dst); err != nil {
		return err
	}
	if err := copyExecutable(src, dst); err != nil {
		return err
	}
	k.markWrote(dst)
	return nil
}

func copyExecutable(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o755)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

func (k *kit) nodePaths() (node, npm, npx string) {
	d := filepath.Join(k.o.Root, "node")
	lib := filepath.Join(d, "lib", "node_modules", "npm", "bin")
	node = filepath.Join(d, "bin", "node")
	if k.o.GOOS == "windows" {
		node = filepath.Join(d, "node.exe")
		lib = filepath.Join(d, "node_modules", "npm", "bin")
	}
	return node, filepath.Join(lib, "npm-cli.js"), filepath.Join(lib, "npx-cli.js")
}

func (k *kit) placeNode(root string) error {
	rel := filepath.Join("bin", "node")
	if k.o.GOOS == "windows" {
		rel = "node.exe"
	}
	if !fileExists(filepath.Join(root, rel)) {
		return errors.New("node binary is not in the archive")
	}
	if err := k.guardShims("node", "npm", "npx"); err != nil {
		return err
	}
	if err := swapDir(root, filepath.Join(k.o.Root, "node")); err != nil {
		return err
	}
	node, npm, npx := k.nodePaths()
	for _, s := range []struct {
		name string
		argv []string
	}{{"node", []string{node}}, {"npm", []string{node, npm}}, {"npx", []string{node, npx}}} {
		if err := k.writeShim(s.name, s.argv...); err != nil {
			return err
		}
	}
	return nil
}

func swapDir(root, dest string) error {
	old := dest + ".old"
	_ = os.RemoveAll(old)
	hadOld := false
	if _, err := os.Stat(dest); err == nil {
		if err := os.Rename(dest, old); err != nil {
			return err
		}
		hadOld = true
	}
	if err := os.Rename(root, dest); err != nil {
		if hadOld {
			_ = os.Rename(old, dest)
		}
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

func (k *kit) guardShims(names ...string) error {
	for _, n := range names {
		if err := k.guardWrite(filepath.Join(k.o.BinDir, n+k.shimExt())); err != nil {
			return err
		}
	}
	return nil
}

func (k *kit) shimText(argv []string) (string, error) {
	win := k.o.GOOS == "windows"
	bad := "\x00\r\n"
	if win {
		bad += `"%`
	}
	var b strings.Builder
	if win {
		b.WriteString("@echo off\r\n")
	} else {
		b.WriteString("#!/bin/sh\nexec")
	}
	for _, a := range argv {
		if strings.ContainsAny(a, bad) || !shimArgOK(a) {
			return "", fmt.Errorf("devkit: refusing shim argument %q", a)
		}
		if win {
			b.WriteString(`"` + a + `" `)
		} else {
			b.WriteString(" '" + strings.ReplaceAll(a, "'", `'\''`) + "'")
		}
	}
	if win {
		b.WriteString("%*\r\n")
	} else {
		b.WriteString(" \"$@\"\n")
	}
	return b.String(), nil
}

func shimArgOK(a string) bool {
	if a == "--no-env-file" {
		return true
	}
	if rest, ok := strings.CutPrefix(a, "--config="); ok {
		return filepath.IsAbs(rest)
	}
	return filepath.IsAbs(a)
}

func (k *kit) writeShim(name string, argv ...string) error {
	text, err := k.shimText(argv)
	if err != nil {
		return err
	}
	dst := filepath.Join(k.o.BinDir, name+k.shimExt())
	if err := k.guardWrite(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(k.o.BinDir, 0o755); err != nil {
		return err
	}
	if err := allowrule.WriteFileAtomic(dst, []byte(text), 0o755); err != nil {
		return err
	}
	k.markWrote(dst)
	return nil
}

func checkTreeLinks(root string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil || (real != realRoot && !strings.HasPrefix(real, realRoot+string(filepath.Separator))) {
			return fmt.Errorf("%w: link %q", ErrUnsafePath, d.Name())
		}
		return nil
	})
}
