package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	LedgerSourceSSG  = "ssg-ledger"
	LedgerSourceLive = "live"
)

type LedgerRule struct {
	Decision  string `json:"decision"`
	Proto     string `json:"proto"`
	Port      int    `json:"port"`
	From      string `json:"from"`
	Comment   string `json:"comment"`
	Source    string `json:"source"`
	AppliedAt string `json:"applied_at"`
}

var errLedgerCorrupt = errors.New("firewall: rule ledger is not valid JSON")

var (
	ledgerPathFn = func() string { return config.Path("firewall-rules.json") }

	ledgerNow = func() time.Time { return time.Now().UTC() }

	ledgerMu sync.Mutex
)

func ledgerRead() ([]LedgerRule, error) {
	data, err := os.ReadFile(ledgerPathFn())
	if err != nil {
		return nil, err
	}
	var rows []LedgerRule
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("%w: %v", errLedgerCorrupt, err)
	}
	out := make([]LedgerRule, 0, len(rows))
	for _, row := range rows {
		if row.Source == "" {
			row.Source = LedgerSourceSSG
		}
		out = append(out, row)
	}
	return out, nil
}

func ledgerWrite(rows []LedgerRule) error {
	path := ledgerPathFn()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func ledgerMatches(row LedgerRule, r Rule) bool {
	return row.Port == r.Port &&
		row.Proto == string(r.Proto) &&
		ledgerFrom(row.From) == ledgerFrom(r.From) &&
		row.Comment == r.Comment
}

func ledgerFrom(from string) string {
	if from == "" {
		return ""
	}
	return canonicalCIDR(from)
}

func ledgerRecord(r Rule, d Decision) {
	ledgerMu.Lock()
	defer ledgerMu.Unlock()

	rows, err := ledgerRead()
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return
		}
		rows = nil
	}

	next := LedgerRule{
		Decision:  string(d),
		Proto:     string(r.Proto),
		Port:      r.Port,
		From:      ledgerFrom(r.From),
		Comment:   r.Comment,
		Source:    LedgerSourceSSG,
		AppliedAt: ledgerNow().Format(time.RFC3339),
	}
	for i := range rows {
		if ledgerMatches(rows[i], r) {
			rows[i] = next
			_ = ledgerWrite(rows)
			return
		}
	}
	_ = ledgerWrite(append(rows, next))
}

func ledgerForget(r Rule) {
	ledgerMu.Lock()
	defer ledgerMu.Unlock()

	rows, err := ledgerRead()
	if err != nil {
		return
	}
	kept := make([]LedgerRule, 0, len(rows))
	for _, row := range rows {
		if ledgerMatches(row, r) {
			continue
		}
		kept = append(kept, row)
	}
	if len(kept) == len(rows) {
		return
	}
	_ = ledgerWrite(kept)
}
