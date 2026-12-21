package server

import (
	"fmt"
	"os"
	"path/filepath"
)

type OfflineSignal struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	State    string   `json:"state"`
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence,omitempty"`
}

type OfflineAINativeResult struct {
	Slug    string          `json:"slug"`
	Dir     string          `json:"dir"`
	Score   int             `json:"score"`
	Tier    string          `json:"tier"`
	Native  bool            `json:"native"`
	Signals []OfflineSignal `json:"signals"`
}

type OfflineCertifyDimension struct {
	ID      string          `json:"id"`
	Label   string          `json:"label"`
	Score   int             `json:"score"`
	Signals []OfflineSignal `json:"signals"`
}

type OfflineCertifyResult struct {
	Slug       string                    `json:"slug"`
	Dir        string                    `json:"dir"`
	Score      int                       `json:"score"`
	Level      string                    `json:"level"`
	Gold       bool                      `json:"gold"`
	Dimensions []OfflineCertifyDimension `json:"dimensions"`
}

func offlineResolveProject(repoRoot, projectDir string) (string, string, error) {
	dir := projectDir
	if dir == "" {
		dir = repoRoot
	}
	if dir == "" {
		return "", "", fmt.Errorf("project directory is empty")
	}
	if !filepath.IsAbs(dir) && repoRoot != "" {
		dir = filepath.Join(repoRoot, dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", abs)
	}
	return filepath.Base(abs), abs, nil
}

func OfflineAINative(repoRoot, projectDir string) (OfflineAINativeResult, error) {
	slug, dir, err := offlineResolveProject(repoRoot, projectDir)
	if err != nil {
		return OfflineAINativeResult{}, err
	}
	rep := wsaiBuildReport(slug, dir, "", nil)
	out := OfflineAINativeResult{
		Slug:    slug,
		Dir:     dir,
		Score:   rep.Score,
		Tier:    rep.Tier,
		Native:  rep.Tier == "native",
		Signals: make([]OfflineSignal, 0, len(rep.Signals)),
	}
	for _, s := range rep.Signals {
		out.Signals = append(out.Signals, OfflineSignal{
			ID: s.ID, Label: s.Label, State: s.State, Reason: s.Note, Evidence: s.Evidence,
		})
	}
	return out, nil
}

func OfflineCertify(repoRoot, projectDir string) (OfflineCertifyResult, error) {
	slug, dir, err := offlineResolveProject(repoRoot, projectDir)
	if err != nil {
		return OfflineCertifyResult{}, err
	}
	rep := wscertCertifyService(slug, dir, repoRoot, wsprojEncodeTestKinds(wsprojDetectTestKinds(dir)))
	out := OfflineCertifyResult{
		Slug:       slug,
		Dir:        dir,
		Score:      rep.Score,
		Level:      rep.Level,
		Gold:       rep.Level == "gold",
		Dimensions: make([]OfflineCertifyDimension, 0, len(rep.Dimensions)),
	}
	for _, d := range rep.Dimensions {
		dim := OfflineCertifyDimension{
			ID: d.ID, Label: d.Label, Score: d.Score,
			Signals: make([]OfflineSignal, 0, len(d.Signals)),
		}
		for _, s := range d.Signals {
			dim.Signals = append(dim.Signals, OfflineSignal{
				ID: s.ID, Label: s.Label, State: s.State, Reason: s.Note,
			})
		}
		out.Dimensions = append(out.Dimensions, dim)
	}
	return out, nil
}
