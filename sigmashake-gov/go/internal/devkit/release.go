package devkit

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
)

const (
	releaseBase      = "https://github.com/sigmashakeinc/sigmashake/releases/download"
	nextAfterRelease = "available after the next ssg release"
)

var (
	releaseVerRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)
	sha256HexRe  = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

func checksumFor(text []byte, name string) string {
	for _, line := range strings.Split(string(text), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && sha256HexRe.MatchString(f[0]) {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

func (k *kit) releaseName(t Tool) (string, *Result) {
	v := k.o.SSGVersion
	if v == "" || v == "dev" {
		return "", &Result{Status: StatusUnavailable, NextStep: nextAfterRelease}
	}
	if !releaseVerRe.MatchString(v) {
		r := failed(errors.New("devkit: bad ssg version"), "")
		return "", &r
	}
	if k.o.ReleaseVerifier == nil {
		r := failed(errors.New("devkit: no release verifier, refusing to install an unverified file"), "")
		return "", &r
	}
	plat, ok := releasePlatform(k.o.GOOS, k.o.GOARCH)
	if !ok {
		r := failed(errors.New("devkit: no release build for "+k.o.GOOS+"/"+k.o.GOARCH), "")
		return "", &r
	}
	ext := ".tar.gz"
	if k.o.GOOS == "windows" {
		ext = ".zip"
	}
	return t.Bin + "-" + plat + ext, nil
}

func (k *kit) releaseBaseURL() string {
	if b := k.o.BaseURLs["release"]; b != "" {
		return strings.TrimRight(b, "/") + "/" + k.o.SSGVersion
	}
	return releaseBase + "/ssg-v" + k.o.SSGVersion
}

func releaseMissing(id string) *Result {
	return &Result{Status: StatusUnavailable, NextStep: nextAfterRelease + ", then run " + installStep(id)}
}

func (k *kit) fetchRelease(ctx context.Context, id, name string) (src string, sums []byte, want string, res *Result) {
	none := releaseMissing(id)
	base := k.releaseBaseURL()
	sums, err := k.fetchText(ctx, base+"/checksums.sha256")
	if err == nil {
		if want = checksumFor(sums, name); want == "" {
			return "", nil, "", none
		}
		src, err = k.download(ctx, base+"/"+name, want)
	}
	if err == nil {
		return src, sums, want, nil
	}
	if isNotFound(err) {
		return "", nil, "", none
	}
	r := failed(err, NextStepInstall)
	return "", nil, "", &r
}

func (k *kit) installRelease(ctx context.Context, t Tool) Result {
	name, res := k.releaseName(t)
	if res != nil {
		return *res
	}
	src, sums, want, res := k.fetchRelease(ctx, t.ID, name)
	if res != nil {
		return *res
	}
	defer os.Remove(src)
	asset := ReleaseAsset{Version: k.o.SSGVersion, Name: name, Path: src, SHA256: want, Checksums: sums}
	if err := k.o.ReleaseVerifier.VerifyRelease(ctx, asset); err != nil {
		return failed(errors.New("release verification failed: "+err.Error()), "")
	}
	return k.placeRelease(ctx, t, name, src)
}

func (k *kit) placeRelease(ctx context.Context, t Tool, name, src string) Result {
	stage, err := k.stage()
	if err != nil {
		return failed(err, "")
	}
	defer os.RemoveAll(stage)
	if err := extractArchive(src, name, stage, k.o.MaxBytes); err != nil {
		return failed(err, NextStepInstall)
	}
	if err := k.placeBin(stage, t.Bin); err != nil {
		return failed(err, NextStepInstall)
	}
	return k.verifyInstalled(ctx, t)
}
