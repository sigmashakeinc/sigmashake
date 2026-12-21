package server

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"sync"
	"time"
)

//go:embed spa/index.html spa/assets
var embedFS embed.FS

const spaSentinel = "<!-- ssg-spa-placeholder -->"

func embeddedIndexHTML() string {
	b, err := embedFS.ReadFile("spa/index.html")
	if err != nil {
		return ""
	}
	s := string(b)
	if len(s) < 200 {
		return ""
	}
	if len(s) >= len(spaSentinel) && s[:len(spaSentinel)] == spaSentinel {
		return ""
	}
	return s
}

type embeddedAssetSlot struct {
	once sync.Once
	e    *phostAssetEntry
}

var embeddedAssetCache sync.Map

func embeddedAssetEntry(filename string) *phostAssetEntry {
	v, ok := embeddedAssetCache.Load(filename)
	if !ok {
		fi, err := fs.Stat(embedFS, "spa/assets/"+filename)
		if err != nil || fi.IsDir() || fi.Size() == 0 {
			return nil
		}
		v, _ = embeddedAssetCache.LoadOrStore(filename, &embeddedAssetSlot{})
	}
	slot := v.(*embeddedAssetSlot)
	slot.once.Do(func() {
		data, err := embedFS.ReadFile("spa/assets/" + filename)
		if err != nil || len(data) == 0 {
			return
		}
		slot.e = phostNewAssetEntry(data, time.Time{}, int64(len(data)))
	})
	return slot.e
}

func warmEmbeddedAssets() int {
	entries, err := embedFS.ReadDir("spa/assets")
	if err != nil {
		return 0
	}
	n := 0
	for _, de := range entries {
		if !de.IsDir() && embeddedAssetEntry(de.Name()) != nil {
			n++
		}
	}
	return n
}

func assetContentType(filename string) string {
	if ct := mime.TypeByExtension(filepath.Ext(filename)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

const assetImmutableCacheControl = "public, max-age=31536000, immutable"

var hashedChunkRE = lazyRe(`^chunk-[A-Za-z0-9_.-]+-[A-Za-z0-9_-]{8}\.js$`)

func isHashedChunk(filename string) bool { return hashedChunkRE().MatchString(filename) }

func assetCacheControl(filename string) string {
	if isHashedChunk(filename) {
		return assetImmutableCacheControl
	}
	return "no-cache"
}

func serveEmbeddedAsset(w http.ResponseWriter, req *http.Request, filename string) bool {
	e := embeddedAssetEntry(filename)
	if e == nil {
		return false
	}
	phostWriteCached(w, req, e, assetContentType(filename), assetCacheControl(filename))
	return true
}
