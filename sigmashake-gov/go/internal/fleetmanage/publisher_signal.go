package fleetmanage

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/fleetpublish"
)

const (
	publisherHeaderName = "X-Fleet-Publisher"
	publisherNone       = "none"
	publisherProbeEvery = 5 * time.Minute
	publisherRulesDir   = "rules"
)

type publisherSignal struct {
	present   bool
	none      bool
	rulesetID string
	groupID   string
}

func readPublisherSignal(status int, hdr http.Header, body []byte) publisherSignal {
	if status != http.StatusOK && status != http.StatusNotModified && status != http.StatusNotFound {
		return publisherSignal{}
	}
	v := strings.TrimSpace(hdr.Get(publisherHeaderName))
	if sig, done := readPublisherHeader(v); done {
		return sig
	}
	sig := publisherSignal{present: true, rulesetID: v}
	if status != http.StatusOK {
		return sig
	}
	return readPublisherBody(sig, body)
}

func readPublisherHeader(v string) (sig publisherSignal, done bool) {
	switch {
	case v == "":
		return publisherSignal{}, true
	case v == publisherNone:
		return publisherSignal{present: true, none: true}, true
	case !policyIDRe.MatchString(v) || strings.Contains(v, ".."):
		return publisherSignal{}, true
	}
	return publisherSignal{}, false
}

func readPublisherBody(sig publisherSignal, body []byte) publisherSignal {
	var doc struct {
		Publisher *struct {
			GroupID   string `json:"group_id"`
			RulesetID string `json:"ruleset_id"`
			Source    string `json:"source"`
		} `json:"publisher"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Publisher == nil || doc.Publisher.RulesetID != sig.rulesetID {
		return sig
	}
	if s := doc.Publisher.Source; s != "" && s != "user_rules" {
		return publisherSignal{}
	}
	if g := doc.Publisher.GroupID; policyIDRe.MatchString(g) {
		sig.groupID = g
	}
	return sig
}

func applyPublisherSignal(env *Env, sig publisherSignal) {
	if !sig.present || env == nil {
		return
	}
	dir := env.StateDir
	if dir == "" {
		dir = DefaultStateDir()
	}
	path := filepath.Join(dir, FleetConfigFileName)
	if sig.none {
		if removed, err := fleetpublish.ClearAutoConfig(path); err == nil && removed {
			env.logf("publisher: the fleet no longer names this host as the publisher. The setting that ssg wrote was removed")
		}
		return
	}
	applyPublisherSet(env, dir, path, sig)
}

func applyPublisherSet(env *Env, dir, path string, sig publisherSignal) {
	cfg, present, err := fleetpublish.LoadConfig(path)
	if err != nil || (present && !cfg.Auto) {
		return
	}
	if present && cfg.RulesetID == sig.rulesetID {
		if cfg.GroupID == "" && sig.groupID != "" {
			cfg.GroupID = sig.groupID
			_ = fleetpublish.SaveConfig(path, cfg)
		}
		return
	}
	rules := filepath.Join(dir, publisherRulesDir)
	if os.MkdirAll(rules, 0o755) != nil {
		return
	}
	err = fleetpublish.SaveConfig(path, fleetpublish.Config{
		RulesetID: sig.rulesetID,
		Sources:   []string{rules},
		Enabled:   true,
		GroupID:   sig.groupID,
		Auto:      true,
	})
	if err == nil {
		env.logf("publisher: the fleet names this host as the publisher of ruleset %s. The setting was written", sig.rulesetID)
	}
}
