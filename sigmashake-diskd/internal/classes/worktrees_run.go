package classes

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/proc"
)

const wtRunHexLen = 6

const wtRunTreesName = "trees.txt"

var (
	wtRunClaims = boardRunClaims
)

func ValidRunID(id string) error {
	if id == "" || len(id) > 100 || strings.HasPrefix(id, ".") || strings.HasPrefix(id, "-") {
		return fmt.Errorf("the work id %q is not valid", id)
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return fmt.Errorf("the work id %q holds the character %q", id, c)
		}
	}
	if _, err := RunIDSuffix(id); err != nil {
		return err
	}
	return nil
}

func RunIDSuffix(id string) (string, error) {
	i := strings.LastIndexByte(id, '-')
	if i < 0 {
		return "", fmt.Errorf("the work id %q has no \"-\" field", id)
	}
	suffix := strings.ToLower(id[i+1:])
	if len(suffix) != wtRunHexLen || !isHex(suffix) {
		return "", fmt.Errorf("the last field of the work id %q is not %d hex digits", id, wtRunHexLen)
	}
	return suffix, nil
}

func wtRunTreesFile(home, id string) string {
	return filepath.Join(home, ".sigmashake", liveRunPrefix+id, wtRunTreesName)
}

func wtRunTrees(home, id string) ([]string, error) {
	f, err := os.Open(wtRunTreesFile(home, id))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || wtMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !filepath.IsAbs(line) {
			return out, fmt.Errorf("%s holds a path that is not absolute: %q", wtRunTreesName, line)
		}
		out = append(out, filepath.Clean(line))
	}
	return out, sc.Err()
}

func (t *wtTick) wtRunMatch(e wtEntry) bool {
	if e.branch != "" && strings.HasSuffix(strings.ToLower(e.branch), "-"+t.runSuffix) {
		return true
	}
	if base := filepath.Base(e.path); !wsHeadName.MatchString(base) && strings.HasSuffix(strings.ToLower(base), "-"+t.runSuffix) {
		return true
	}
	if rec, ok := t.recordFor(e.path); ok && strings.EqualFold(rec.RunID, t.o.RunID) {
		return true
	}
	return t.inRunTrees(e.path)
}

func (t *wtTick) inRunTrees(path string) bool {
	for _, tree := range t.runTrees {
		for _, a := range proc.Roots(tree) {
			for _, b := range proc.Roots(path) {
				if wtLower(a) == wtLower(b) {
					return true
				}
			}
		}
	}
	return false
}

func (t *wtTick) capped() bool { return t.o.RunID == "" && t.done >= wtMaxRemovals }

func (t *wtTick) runInit() error {
	if t.o.RunID == "" {
		return nil
	}
	suffix, err := RunIDSuffix(t.o.RunID)
	if err != nil {
		return fmt.Errorf("worktrees: %w", err)
	}
	t.runSuffix = suffix
	trees, terr := wtRunTrees(t.o.Home, t.o.RunID)
	t.runTrees = trees
	if terr != nil {
		t.res.Errors = append(t.res.Errors, "worktrees: read "+wtRunTreesFile(t.o.Home, t.o.RunID)+": "+terr.Error())
	}
	return nil
}

func boardAllPosts(ctx context.Context, kind string) ([]boardPost, error) {
	base, err := boardBase()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, srBoardTimeout)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	var all []boardPost
	var cursor int64
	for page := 0; ; page++ {
		if page >= srBoardMaxPages {
			return nil, fmt.Errorf("the board has too many %s pages", kind)
		}
		posts, err := boardPageKind(ctx, client, base, cursor, kind)
		if err != nil {
			return nil, err
		}
		if all == nil && len(posts) > 0 {
			all = make([]boardPost, 0, len(posts))
		}
		for _, b := range posts {
			all = append(all, b)
			cursor = max(cursor, b.ID)
		}
		if len(posts) < srBoardPage {
			return all, nil
		}
	}
}

func boardPageKind(ctx context.Context, client *http.Client, base *url.URL, cursor int64, kind string) ([]boardPost, error) {
	u := *base
	u.Path = "/api/board"
	u.RawQuery = url.Values{
		"kind": {kind}, "since": {strconv.FormatInt(cursor, 10)}, "limit": {strconv.Itoa(srBoardPage)},
	}.Encode()
	return boardGet(ctx, client, u.String())
}

func boardRunClaims(ctx context.Context, now time.Time, runID string) ([]string, error) {
	claims, err := boardAllPosts(ctx, "claim")
	if err != nil {
		return nil, err
	}
	dones, err := boardAllPosts(ctx, "done")
	if err != nil {
		return nil, err
	}
	return runClaimTexts(claims, dones, now, runID), nil
}

func runClaimTexts(claims, dones []boardPost, now time.Time, runID string) []string {
	done := map[string]bool{}
	for _, d := range dones {
		if d.WorkID != nil && d.Kind == "done" {
			done[*d.WorkID] = true
		}
	}
	var texts []string
	for _, b := range claims {
		if !b.live(now) {
			continue
		}
		text := b.text()
		if b.WorkID != nil && done[*b.WorkID] && strings.Contains(strings.ToLower(text), strings.ToLower(runID)) {
			continue
		}
		texts = append(texts, text)
	}
	return texts
}
