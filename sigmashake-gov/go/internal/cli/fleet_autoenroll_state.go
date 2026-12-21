package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	fleetAutoEnrollNoOrgWait     = 24 * time.Hour
	fleetAutoEnrollRetryWait     = 30 * time.Second
	fleetAutoEnrollStateMaxBytes = 64 << 10
)

var fleetAutoEnrollNow = time.Now

type fleetAutoEnrollState struct {
	LastResult       string `json:"last_result"`
	NextTry          int64  `json:"next_try"`
	CredentialSHA256 string `json:"credential_sha256"`
	UpdatedAt        int64  `json:"updated_at"`
}

func fleetAutoEnrollStatePath() string { return config.Path("fleet-autoenroll-state.json") }

func fleetAutoEnrollReadState() (st fleetAutoEnrollState, ok bool) {
	p := fleetAutoEnrollStatePath()
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > fleetAutoEnrollStateMaxBytes {
		return st, false
	}
	raw, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(raw, &st) != nil {
		return fleetAutoEnrollState{}, false
	}
	return st, true
}

func fleetAutoEnrollWriteState(st fleetAutoEnrollState) {
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	p := fleetAutoEnrollStatePath()
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	if authWriteFile0600(p, string(b)+"\n") == nil {
		if herr := fleetHardenFileFn(p); herr != nil {
			fmt.Fprintln(os.Stderr, "Warning: "+config.HardenWarning(p, herr))
		}
	}
}

func fleetAutoEnrollCredentialHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func fleetAutoEnrollCredentialExpired(token string, now time.Time) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := fleetDecodeBase64URL(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return false
	}
	return claims.Exp <= now.Unix()
}

func fleetAutoEnrollStateFor(res fleetAutoEnrollResult, credHash string, now time.Time) fleetAutoEnrollState {
	st := fleetAutoEnrollState{CredentialSHA256: credHash, UpdatedAt: now.Unix()}
	switch res {
	case fleetAutoEnrollJoined:
		st.LastResult = "joined"
	case fleetAutoEnrollNoOrg:
		st.LastResult = "no_org"
		st.NextTry = now.Add(fleetAutoEnrollNoOrgWait).Unix()
	case fleetAutoEnrollRetry:
		st.LastResult = "retry"
		st.NextTry = now.Add(fleetAutoEnrollRetryWait).Unix()
	default:
		st.LastResult = "skipped"
	}
	return st
}

func fleetAutoEnrollForDaemon(ctx context.Context) bool {
	token := fleetAutoEnrollCredential()
	if token == "" {
		return fleetAutoEnrollFn(ctx, os.Stderr) == fleetAutoEnrollRetry
	}
	now := fleetAutoEnrollNow()
	hash := fleetAutoEnrollCredentialHash(token)
	if st, ok := fleetAutoEnrollReadState(); ok && st.CredentialSHA256 == hash && now.Unix() < st.NextTry &&
		st.NextTry-now.Unix() <= int64(fleetAutoEnrollNoOrgWait/time.Second) {
		return st.LastResult == "retry"
	}
	if fleetAutoEnrollCredentialExpired(token, now) {
		return true
	}
	res := fleetAutoEnrollFn(ctx, os.Stderr)
	fleetAutoEnrollWriteState(fleetAutoEnrollStateFor(res, hash, now))
	return res == fleetAutoEnrollRetry
}
