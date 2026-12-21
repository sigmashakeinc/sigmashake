package server

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

const factoryEngineFile = "preflight-engine.js"

const factoryEngineMaxBytes = 8 << 20

//go:embed factory_engine_manifest.json
var factoryEngineManifestJSON []byte

type factoryEnginePin struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Size   int    `json:"size"`
}

var factoryEnginePinFn = factoryEngineEmbeddedPin

func factoryEngineEmbeddedPin() (factoryEnginePin, bool) {
	var pin factoryEnginePin
	if err := json.Unmarshal(factoryEngineManifestJSON, &pin); err != nil {
		return factoryEnginePin{}, false
	}
	if pin.File != factoryEngineFile || pin.Size <= 0 || pin.Size > factoryEngineMaxBytes {
		return factoryEnginePin{}, false
	}
	if raw, err := hex.DecodeString(pin.SHA256); err != nil || len(raw) != sha256.Size || pin.SHA256 != strings.ToLower(pin.SHA256) {
		return factoryEnginePin{}, false
	}
	return pin, true
}

func factoryEngineBytes() ([]byte, bool) {
	if b, ok := factoryEngineEmbedded(); ok {
		return b, true
	}
	root, rel, _, ok := phostDistFile(factoryPluginID, factoryEngineFile)
	if !ok {
		return nil, false
	}
	b, err := safeReadUnderRoot(root, rel, factoryEngineMaxBytes)
	if err != nil {
		return nil, false
	}
	return b, true
}

func factoryPluginIsBundleFile(clean string) bool {
	for _, pair := range factoryPluginBundleFiles {
		if clean == pair[1] {
			return true
		}
	}
	return false
}

func factoryEngineRefuse(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "message": message})
}

func (r *Router) serveFactoryEngine(w http.ResponseWriter) {
	pin, ok := factoryEnginePinFn()
	if !ok {
		factoryEngineRefuse(w, http.StatusNotFound, "engine_not_in_build", "The PreFlight engine is not part of this build.")
		return
	}
	body, found := factoryEngineBytes()
	if !found {
		factoryEngineRefuse(w, http.StatusNotFound, "engine_not_installed", "The PreFlight engine is not installed.")
		return
	}
	sum := sha256.Sum256(body)
	if len(body) != pin.Size || hex.EncodeToString(sum[:]) != pin.SHA256 {
		factoryEngineRefuse(w, http.StatusForbidden, "engine_integrity", "The PreFlight engine file does not match its pinned hash.")
		return
	}
	w.Header().Set("Content-Type", phostAssetMIME(factoryEngineFile))
	w.Header().Set("Cache-Control", phostAssetCacheControl(factoryPluginID))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
