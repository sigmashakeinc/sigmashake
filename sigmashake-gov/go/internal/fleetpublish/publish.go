package fleetpublish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/synchash"
)

const (
	publisherPath = "/api/v1/agents/rulesets/publisher"
	versionsPath  = "/api/v1/agents/rulesets/%s/versions"
)

type Options struct {
	Client    AgentHTTP
	Sources   []string
	RulesetID string
	Logf      func(string, ...any)

	SSGVersion string
	Host       string

	Debounce     time.Duration
	PollInterval time.Duration
	BackoffMin   time.Duration
	BackoffMax   time.Duration
}

type Result struct {
	RulesetID   string      `json:"ruleset_id,omitempty"`
	Hash        string      `json:"ruleset_hash,omitempty"`
	FileCount   int         `json:"file_count"`
	Bytes       int         `json:"bytes"`
	Files       []string    `json:"files"`
	DryRun      bool        `json:"dry_run"`
	Published   bool        `json:"published"`
	Unchanged   bool        `json:"unchanged"`
	Version     int         `json:"version,omitempty"`
	BaseVersion *int        `json:"base_version,omitempty"`
	Status      string      `json:"status,omitempty"`
	Targets     int         `json:"targets,omitempty"`
	Findings    []Finding   `json:"secret_findings"`
	InertAllow  []InertRule `json:"inert_allow"`
}

type PublishError struct {
	Code          string
	Status        int
	Message       string
	Local         bool
	Findings      []Finding
	ActiveVersion int
}

func (e *PublishError) Error() string {
	msg := "fleet publish: " + e.Code
	if e.Status != 0 {
		msg += fmt.Sprintf(" (http %d)", e.Status)
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	return msg
}

type PublisherRuleset struct {
	RulesetID     string `json:"ruleset_id"`
	Name          string `json:"name"`
	GroupID       string `json:"group_id"`
	GroupName     string `json:"group_name"`
	ActiveVersion *int   `json:"active_version"`
	ActiveHash    string `json:"active_hash"`
	Approval      string `json:"approval"`
}

func remoteError(status int, body []byte) *PublishError {
	pe := &PublishError{Code: fmt.Sprintf("http_%d", status), Status: status}
	var b struct {
		Error         string `json:"error"`
		ActiveVersion int    `json:"active_version"`
	}
	if json.Unmarshal(body, &b) == nil {
		if validCode(b.Error) {
			pe.Code = b.Error
		}
		pe.ActiveVersion = b.ActiveVersion
	}
	return pe
}

func validCode(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r == '_' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func transportError(err error) *PublishError {
	return &PublishError{Code: "request_failed", Message: err.Error()}
}

func ListPublisherRulesets(ctx context.Context, c AgentHTTP) ([]PublisherRuleset, error) {
	if c == nil {
		return nil, &PublishError{Code: "no_client", Local: true, Message: "no fleet client"}
	}
	status, body, _, err := c.GetJSON(ctx, publisherPath, "")
	if err != nil {
		return nil, transportError(err)
	}
	if status != 200 {
		return nil, remoteError(status, body)
	}
	var out struct {
		Rulesets []PublisherRuleset `json:"rulesets"`
	}
	if json.Unmarshal(body, &out) != nil {
		return nil, &PublishError{Code: "bad_response", Status: status, Message: "publisher list is not valid JSON"}
	}
	return out.Rulesets, nil
}

func ResolveRuleset(list []PublisherRuleset, selector string) (PublisherRuleset, error) {
	var hit []PublisherRuleset
	for _, r := range list {
		if selector == "" || selector == r.RulesetID || selector == r.Name || selector == r.GroupID || selector == r.GroupName {
			hit = append(hit, r)
		}
	}
	switch len(hit) {
	case 0:
		return PublisherRuleset{}, &PublishError{Code: "not_publisher", Local: true, Message: "this agent is not the publisher of a matching ruleset"}
	case 1:
		return hit[0], nil
	default:
		return PublisherRuleset{}, &PublishError{Code: "ruleset_ambiguous", Local: true, Message: "more than one ruleset matches: name one with --group"}
	}
}

func PublishOnce(ctx context.Context, opts Options, dryRun bool) (Result, error) {
	return publish(ctx, opts, dryRun, "")
}

func syncCode(err error) string {
	var typed *synchash.Error
	if errors.As(err, &typed) {
		return string(typed.Code)
	}
	return "digest_failed"
}

func publish(ctx context.Context, opts Options, dryRun bool, lastHash string) (Result, error) {
	res := Result{RulesetID: opts.RulesetID, DryRun: dryRun, Files: []string{}, Findings: []Finding{}, InertAllow: []InertRule{}}
	files, err := CollectFiles(opts.Sources)
	if err != nil {
		return res, err
	}
	scanPublishFiles(&res, files)

	digest, digestErr := synchash.DigestFiles(files)
	if digestErr == nil {
		res.Hash = digest
	}
	if err := publishLocalError(res, digestErr); err != nil {
		return res, err
	}
	if dryRun {
		return res, nil
	}
	if lastHash != "" && lastHash == digest {
		res.Unchanged = true
		return res, nil
	}
	if opts.Client == nil {
		return res, &PublishError{Code: "no_client", Local: true, Message: "no fleet client"}
	}

	err = publishUpload(ctx, opts, files, digest, &res)
	return res, err
}

func scanPublishFiles(res *Result, files []synchash.File) {
	for _, f := range files {
		res.Files = append(res.Files, f.Path)
		res.Bytes += len(normalizeLF(f.Content))
		res.Findings = append(res.Findings, ScanSecrets(f.Path, f.Content)...)
		res.InertAllow = append(res.InertAllow, FindInertAllow(f.Path, f.Content)...)
	}
	res.FileCount = len(files)
	sort.SliceStable(res.Findings, func(i, j int) bool {
		a, b := res.Findings[i], res.Findings[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
}

func publishLocalError(res Result, digestErr error) error {
	if len(res.Findings) > 0 {
		return &PublishError{Code: "secret_detected", Local: true, Findings: res.Findings,
			Message: fmt.Sprintf("%d secret finding(s); nothing was published", len(res.Findings))}
	}
	if digestErr != nil {
		return &PublishError{Code: syncCode(digestErr), Local: true, Message: "the rule set is not valid"}
	}
	return nil
}

func publishUpload(ctx context.Context, opts Options, files []synchash.File, digest string, res *Result) error {
	pr, err := lookupRuleset(ctx, opts)
	if err != nil {
		return err
	}
	res.RulesetID = pr.RulesetID
	for attempt := 0; ; attempt++ {
		noteActiveBase(res, pr)
		if pr.ActiveHash != "" && pr.ActiveHash == digest {
			res.Unchanged = true
			return nil
		}
		perr := send(ctx, opts, files, digest, pr, res)
		if perr == nil {
			return nil
		}
		if perr.Code != "base_version_stale" || attempt >= 1 {
			return perr
		}
		if pr, err = lookupRuleset(ctx, opts); err != nil {
			return err
		}
	}
}

func noteActiveBase(res *Result, pr PublisherRuleset) {
	if pr.ActiveVersion != nil {
		res.Version = *pr.ActiveVersion
	}
	res.BaseVersion = pr.ActiveVersion
}

func lookupRuleset(ctx context.Context, opts Options) (PublisherRuleset, error) {
	list, err := ListPublisherRulesets(ctx, opts.Client)
	if err != nil {
		return PublisherRuleset{}, err
	}
	return ResolveRuleset(list, opts.RulesetID)
}

func normalizeLF(b []byte) []byte {
	return []byte(strings.ReplaceAll(string(b), "\r\n", "\n"))
}

type uploadSource struct {
	Host       string `json:"host"`
	SSGVersion string `json:"ssg_version"`
	GitHead    string `json:"git_head,omitempty"`
	Dirty      bool   `json:"dirty"`
}

type uploadBody struct {
	BaseVersion *int              `json:"base_version"`
	RulesetHash string            `json:"ruleset_hash"`
	Source      uploadSource      `json:"source"`
	Files       map[string]string `json:"files"`
}

var gitProbe = func(ctx context.Context, dir string) (head string, dirty, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	run := func(args ...string) (string, bool) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err == nil
	}
	h, good := run("rev-parse", "--short=10", "HEAD")
	if !good || h == "" {
		return "", false, false
	}
	st, good := run("status", "--porcelain", "--", ".")
	if !good {
		return h, false, false
	}
	return h, st != "", true
}

func send(ctx context.Context, opts Options, files []synchash.File, digest string, pr PublisherRuleset, res *Result) *PublishError {
	host := opts.Host
	if host == "" {
		host, _ = os.Hostname()
	}
	src := uploadSource{Host: host, SSGVersion: opts.SSGVersion}
	if len(opts.Sources) > 0 {
		if head, dirty, ok := gitProbe(ctx, opts.Sources[0]); ok {
			src.GitHead, src.Dirty = head, dirty
		}
	}
	body := uploadBody{BaseVersion: pr.ActiveVersion, RulesetHash: digest, Source: src, Files: make(map[string]string, len(files))}
	for _, f := range files {
		body.Files[f.Path] = string(normalizeLF(f.Content))
	}
	path := fmt.Sprintf(versionsPath, url.PathEscape(pr.RulesetID))
	status, raw, err := opts.Client.PostJSON(ctx, path, body)
	if err != nil {
		return transportError(err)
	}
	switch status {
	case 200, 201:
		var ok struct {
			Version   int    `json:"version"`
			Hash      string `json:"ruleset_hash"`
			Status    string `json:"status"`
			Targets   int    `json:"targets"`
			Unchanged bool   `json:"unchanged"`
		}
		if json.Unmarshal(raw, &ok) != nil {
			return &PublishError{Code: "bad_response", Status: status, Message: "the answer is not valid JSON"}
		}
		res.Version = ok.Version
		res.Unchanged = ok.Unchanged
		res.Published = status == 201 && !ok.Unchanged
		res.Status = ok.Status
		res.Targets = ok.Targets
		return nil
	default:
		return remoteError(status, raw)
	}
}
