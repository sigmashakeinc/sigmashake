package scanstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/tokenomics/usage"
	"github.com/sigmashakeinc/ssg-go/internal/transcriptscan"
)

const Version = 1

const (
	SourceCLI   = "cli"
	SourceServe = "serve"
	SourceAuto  = "auto"
)

type LastRedact struct {
	At           string `json:"at"`
	Redacted     int    `json:"redacted"`
	FilesChanged int    `json:"filesChanged"`
	Unlocated    int    `json:"unlocated"`
	Skipped      int    `json:"skipped"`
}

type Report struct {
	Version    int                    `json:"version"`
	ScannedAt  string                 `json:"scannedAt"`
	DurationMs int64                  `json:"durationMs"`
	Source     string                 `json:"source"`
	Result     *transcriptscan.Result `json:"result"`
	LastRedact *LastRedact            `json:"lastRedact"`
}

func Path() string { return config.Path("scan", "last.json") }

func DefaultRoots() []transcriptscan.Root {
	o := usage.DefaultOptions(config.Home(), "")
	return []transcriptscan.Root{
		{Agent: transcriptscan.AgentClaude, Dir: o.ClaudeRoot},
		{Agent: transcriptscan.AgentCodex, Dir: o.CodexRoot},
	}
}

func New(res *transcriptscan.Result, source string, started time.Time, took time.Duration) *Report {
	transcriptscan.GuardResult(res)
	return &Report{
		Version:    Version,
		ScannedAt:  started.UTC().Format(time.RFC3339),
		DurationMs: took.Milliseconds(),
		Source:     source,
		Result:     res,
	}
}

func NewLastRedact(rr *transcriptscan.RedactResult, at time.Time) *LastRedact {
	return &LastRedact{
		At:           at.UTC().Format(time.RFC3339),
		Redacted:     rr.Redacted,
		FilesChanged: rr.FilesChanged,
		Unlocated:    rr.Unlocated,
		Skipped:      len(rr.Skipped),
	}
}

func Load() *Report {
	b, err := os.ReadFile(Path())
	if err != nil {
		return nil
	}
	var r Report
	if json.Unmarshal(b, &r) != nil || r.Version != Version || r.Result == nil {
		return nil
	}
	return &r
}

func Save(r *Report) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	p := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return config.AtomicWriteSecretWith(p, b, config.HardenFileACL)
}

func FilesOf(res *transcriptscan.Result) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range res.Findings {
		if f.File != "" && !seen[f.File] {
			seen[f.File] = true
			out = append(out, f.File)
		}
	}
	return out
}

func Merge(old, rescan *transcriptscan.Result, files []string) *transcriptscan.Result {
	transcriptscan.GuardResult(rescan)
	asked := make(map[string]bool, len(files))
	for _, p := range files {
		asked[filepath.Clean(p)] = true
	}
	read := make(map[string]bool, len(rescan.FilesRead))
	for _, p := range rescan.FilesRead {
		if key := filepath.Clean(p); asked[key] {
			read[key] = true
		}
	}
	out := *old
	out.Findings = []transcriptscan.Finding{}
	for _, f := range old.Findings {
		if !read[filepath.Clean(f.File)] {
			out.Findings = append(out.Findings, f)
		}
	}
	for _, f := range rescan.Findings {
		if read[filepath.Clean(f.File)] {
			out.Findings = append(out.Findings, f)
		}
	}
	out.Summary = Count(out.Findings, old.Summary.Files)
	return &out
}

func Count(findings []transcriptscan.Finding, files int) transcriptscan.Summary {
	sessions := map[string]bool{}
	s := transcriptscan.Summary{Findings: len(findings), Files: files}
	for _, f := range findings {
		sessions[f.Agent+"/"+f.Session] = true
		if f.SentToProvider {
			s.SentToProvider++
		}
	}
	s.Sessions = len(sessions)
	return s
}
