package webview

import (
	"errors"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	defaultDownloadName = "download"
	maxDownloadNameLen  = 255
)

var scheduleDownloadConnect func()

func WireDownloads() {
	if scheduleDownloadConnect != nil {
		scheduleDownloadConnect()
	}
}

func SanitizeDownloadName(suggested, uri string) string {
	if name := cleanDownloadName(suggested); name != "" {
		return name
	}
	if name := cleanDownloadName(nameFromURI(uri)); name != "" {
		return name
	}
	return defaultDownloadName
}

func nameFromURI(uri string) string {
	if uri == "" || strings.HasPrefix(strings.ToLower(uri), "data:") {
		return ""
	}
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	return p
}

func cleanDownloadName(raw string) string {
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Trim(raw, ".") == "" {
		return ""
	}
	return limitDownloadName(raw)
}

func limitDownloadName(name string) string {
	if len(name) <= maxDownloadNameLen {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > 32 {
		ext = ""
	}
	stem := name[:maxDownloadNameLen-len(ext)]
	for len(stem) > 0 && !utf8.ValidString(stem) {
		stem = stem[:len(stem)-1]
	}
	return stem + ext
}

func IsAttachmentDisposition(header string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if typ, _, err := mime.ParseMediaType(header); err == nil {
		return typ == "attachment"
	}
	typ, _, _ := strings.Cut(header, ";")
	return strings.EqualFold(strings.TrimSpace(typ), "attachment")
}

func DownloadDestinationURI(path string) (string, error) {
	if path == "" {
		return "", errors.New("download destination is empty")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("download destination is not an absolute path")
	}
	path = filepath.Clean(path)
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	if !parent.IsDir() {
		return "", errors.New("download destination parent is not a directory")
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return "", errors.New("download destination is a directory")
	}
	return (&url.URL{Scheme: "file", Path: path}).String(), nil
}

func DecideDownload(suggested, uri string, dialog func(name string) string) (string, bool) {
	if dialog == nil {
		return "", false
	}
	chosen := dialog(SanitizeDownloadName(suggested, uri))
	if chosen == "" {
		return "", false
	}
	dest, err := DownloadDestinationURI(chosen)
	if err != nil {
		return "", false
	}
	return dest, true
}
