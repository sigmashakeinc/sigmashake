package flow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const StatusRunning Status = "running"

const checkpointFormatVersion = 1

type Checkpoint struct {
	FormatVersion int            `json:"formatVersion"`
	RunID         string         `json:"runId"`
	SchemaFP      string         `json:"schemaFingerprint"`
	Values        map[string]any `json:"values"`
	Steps         []StepRecord   `json:"steps"`
	Ready         []string       `json:"ready"`
	Remaining     map[string]int `json:"remaining"`
	Visits        map[string]int `json:"visits"`
	TotalSteps    int            `json:"totalSteps"`
	Status        Status         `json:"status"`
	SavedAt       time.Time      `json:"savedAt"`
}

type Checkpointer interface {
	Save(ctx context.Context, cp Checkpoint) error
	Load(ctx context.Context, runID string) (Checkpoint, error)
	Delete(ctx context.Context, runID string) error
}

var (
	ErrCheckpointSave             = errors.New("flow: checkpoint save failed")
	ErrCheckpointNotFound         = errors.New("flow: no checkpoint for run id")
	ErrCheckpointCorrupt          = errors.New("flow: checkpoint is corrupt or truncated")
	ErrSchemaMismatch             = errors.New("flow: resume schema does not match the checkpointed schema")
	ErrInterruptNeedsCheckpointer = errors.New("flow: InterruptBefore/InterruptAfter require a non-nil RunOptions.Checkpointer")
	ErrInvalidRunID               = errors.New("flow: invalid run id")
)

var runIDPattern = &lazyPattern{expr: `^[A-Za-z0-9._-]{1,128}$`}

type lazyPattern struct {
	expr string
	once sync.Once
	re   *regexp.Regexp
}

func (p *lazyPattern) MatchString(s string) bool {
	p.once.Do(func() { p.re = regexp.MustCompile(p.expr) })
	return p.re.MatchString(s)
}

var randRead = rand.Read

func newRunID() string {
	var b [16]byte
	if _, err := randRead(b[:]); err != nil {
		return fmt.Sprintf("run-%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func SchemaFingerprint(schema Schema) string {
	names := make([]string, 0, len(schema))
	for name := range schema {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		spec := schema[name]
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00", name, spec.Name, stableTypeSig(reflect.TypeOf(spec.Zero)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func stableTypeSig(t reflect.Type) string {
	return typeSig(t, map[reflect.Type]bool{})
}

func typeSig(t reflect.Type, path map[reflect.Type]bool) string {
	if t == nil {
		return "<nil>"
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan, reflect.Map, reflect.Struct:
		if path[t] {
			return "@" + t.Kind().String()
		}
		path[t] = true
		defer delete(path, t)
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
		return t.Kind().String() + "{" + typeSig(t.Elem(), path) + "}"
	case reflect.Map:
		return "map{" + typeSig(t.Key(), path) + ":" + typeSig(t.Elem(), path) + "}"
	case reflect.Struct:
		var b strings.Builder
		b.WriteString("struct{")
		for i := 0; i < t.NumField(); i++ {
			if i > 0 {
				b.WriteByte(';')
			}
			f := t.Field(i)
			b.WriteString(string(f.Tag))
			b.WriteByte(':')
			b.WriteString(typeSig(f.Type, path))
		}
		b.WriteByte('}')
		return b.String()
	default:
		return t.Kind().String()
	}
}

func nameSet(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

func copyIntMap(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (g *Graph) snapshotCheckpoint(runID string, st *State, ready []string, remaining, visits map[string]int, steps []StepRecord, totalSteps int, status Status) Checkpoint {
	return Checkpoint{
		FormatVersion: checkpointFormatVersion,
		RunID:         runID,
		SchemaFP:      SchemaFingerprint(g.schema),
		Values:        st.Snapshot(),
		Steps:         append([]StepRecord(nil), steps...),
		Ready:         append([]string(nil), ready...),
		Remaining:     copyIntMap(remaining),
		Visits:        copyIntMap(visits),
		TotalSteps:    totalSteps,
		Status:        status,
		SavedAt:       time.Now(),
	}
}

func (g *Graph) saveCheckpoint(ctx context.Context, opts RunOptions, cp Checkpoint) error {
	if err := opts.Checkpointer.Save(ctx, cp); err != nil {
		return fmt.Errorf("%w: run %q: %v", ErrCheckpointSave, cp.RunID, err)
	}
	return nil
}

type FileCheckpointer struct {
	dir string
}

func NewFileCheckpointer(dir string) (*FileCheckpointer, error) {
	if dir == "" {
		d, err := defaultCheckpointDir()
		if err != nil {
			return nil, err
		}
		dir = d
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("flow: mkdir checkpoint dir %s: %w", dir, err)
	}
	return &FileCheckpointer{dir: dir}, nil
}

func defaultCheckpointDir() (string, error) {
	if testing.Testing() &&
		os.Getenv("SIGMASHAKE_TEST_DIR") == "" &&
		os.Getenv("SIGMASHAKE_HOME") == "" {
		return "", fmt.Errorf("flow: refusing to resolve default checkpoint dir under a test binary with no SIGMASHAKE_TEST_DIR/SIGMASHAKE_HOME override — would touch the real home")
	}
	return filepath.Join(config.Dir(), "flow", "checkpoints"), nil
}

func (f *FileCheckpointer) path(runID string) string {
	return filepath.Join(f.dir, runID+".json")
}

func (f *FileCheckpointer) Save(ctx context.Context, cp Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !runIDPattern.MatchString(cp.RunID) {
		return fmt.Errorf("%w: %q", ErrInvalidRunID, cp.RunID)
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("flow: marshal checkpoint: %w", err)
	}
	target := f.path(cp.RunID)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("flow: write checkpoint tmp: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("flow: rename checkpoint: %w", err)
	}
	return nil
}

func (f *FileCheckpointer) Load(ctx context.Context, runID string) (Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	if !runIDPattern.MatchString(runID) {
		return Checkpoint{}, fmt.Errorf("%w: %q", ErrInvalidRunID, runID)
	}
	path := f.path(runID)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Checkpoint{}, fmt.Errorf("%w: %q", ErrCheckpointNotFound, runID)
		}
		return Checkpoint{}, fmt.Errorf("flow: read checkpoint %q: %w", runID, err)
	}
	var cp Checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		f.quarantine(runID)
		return Checkpoint{}, fmt.Errorf("%w: run %q: %v", ErrCheckpointCorrupt, runID, err)
	}
	if cp.RunID != runID || cp.FormatVersion != checkpointFormatVersion || cp.SchemaFP == "" {
		f.quarantine(runID)
		return Checkpoint{}, fmt.Errorf("%w: run %q: id/version/fingerprint mismatch after decode", ErrCheckpointCorrupt, runID)
	}
	return cp, nil
}

func (f *FileCheckpointer) Delete(ctx context.Context, runID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !runIDPattern.MatchString(runID) {
		return fmt.Errorf("%w: %q", ErrInvalidRunID, runID)
	}
	if err := os.Remove(f.path(runID)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("flow: delete checkpoint %q: %w", runID, err)
	}
	return nil
}

func (f *FileCheckpointer) quarantine(runID string) {
	bad := f.path(runID) + ".bad"
	_ = os.Rename(f.path(runID), bad)
	log.Printf("[flow/checkpoint] quarantined corrupt checkpoint → %s", bad)
}
