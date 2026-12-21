package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
)

const (
	decisionsAcceptDefault  = "http://127.0.0.1:7952"
	decisionsBrainDefault   = "http://127.0.0.1:7948"
	decisionsTrafficDefault = "http://127.0.0.1:7912"
	decisionsTimeout        = time.Second
	decisionsCacheTTL       = 4 * time.Second
	decisionsMaxStale       = 30 * time.Second
	decisionsMaxBody        = 1 << 20

	decisionsStateFileMax      = 256 << 10
	decisionsStateFileMaxAgeMs = 120_000
	decisionsStateSessionMaxMs = 300_000
)

type decisionsInput struct {
	SessionID string   `json:"sessionId"`
	Kind      string   `json:"kind"`
	State     string   `json:"state"`
	Since     float64  `json:"since"`
	AutoAt    *float64 `json:"autoAt"`
	By        string   `json:"by"`
}

type decisionsAccept struct {
	Available bool             `json:"available"`
	Inputs    []decisionsInput `json:"inputs"`
}

type decisionsBrain struct {
	Available bool     `json:"available"`
	Choosing  bool     `json:"choosing"`
	Phase     *string  `json:"phase"`
	Since     *float64 `json:"since"`
}

type decisionsResponse struct {
	Accept     decisionsAccept                      `json:"accept"`
	Brain      decisionsBrain                       `json:"brain"`
	At         int64                                `json:"at"`
	Gates      map[string]map[string]decisionsStage `json:"gates"`
	GatesStale bool                                 `json:"gatesStale"`
	GatesAt    int64                                `json:"gatesAt"`
	Engine     map[string]accept.Activity           `json:"engine"`
	BrainOwned map[string]decisionsBrainOwned       `json:"brainOwned"`
}

var decisionsCache struct {
	sync.Mutex
	key      string
	at       time.Time
	resp     decisionsResponse
	inflight chan struct{}
}

var decisionsNow = time.Now

var decisionsRenewWait = 300 * time.Millisecond

var decisionsHTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (r *Router) registerDecisions() {
	r.mux.HandleFunc("GET /api/decisions", r.handleDecisions)
}

type decisionsSources struct {
	accept, brain, traffic, stateFile string
}

func (s decisionsSources) key() string {
	return s.accept + "\n" + s.brain + "\n" + s.traffic + "\n" + s.stateFile
}

func (r *Router) handleDecisions(w http.ResponseWriter, req *http.Request) {
	src := decisionsSources{
		accept:    decisionsEnv("ACCEPT_URL", decisionsAcceptDefault),
		brain:     decisionsEnv("BRAIN_URL", decisionsBrainDefault),
		traffic:   decisionsEnv("TRAFFIC_URL", decisionsTrafficDefault),
		stateFile: decisionsStateFilePath(),
	}
	key := src.key()
	now := decisionsNow()
	for {
		plan, resp, ch := r.decisionsPlan(src, key, now)
		switch plan {
		case decisionsServe:
			writeJSON(w, http.StatusOK, resp)
			return
		case decisionsServeRenewed:
			writeJSON(w, http.StatusOK, decisionsAwaitRenewal(req.Context(), key, resp, ch))
			return
		case decisionsFetch:
			writeJSON(w, http.StatusOK, r.decisionsLoad(req.Context(), src, now, ch))
			return
		}
		select {
		case <-ch:
		case <-req.Context().Done():
			return
		}
	}
}

type decisionsAction int

const (
	decisionsServe decisionsAction = iota
	decisionsServeRenewed
	decisionsWait
	decisionsFetch
)

func decisionsAwaitRenewal(ctx context.Context, key string, stale decisionsResponse, done chan struct{}) decisionsResponse {
	timer := time.NewTimer(decisionsRenewWait)
	defer timer.Stop()
	select {
	case <-done:
		decisionsCache.Lock()
		defer decisionsCache.Unlock()
		if decisionsCache.key == key && !decisionsCache.at.IsZero() {
			return decisionsCache.resp
		}
	case <-timer.C:
	case <-ctx.Done():
	}
	return stale
}

func (r *Router) decisionsPlan(src decisionsSources, key string, now time.Time) (decisionsAction, decisionsResponse, chan struct{}) {
	decisionsCache.Lock()
	defer decisionsCache.Unlock()
	have := decisionsCache.key == key && !decisionsCache.at.IsZero()
	age := now.Sub(decisionsCache.at)
	if have && age < decisionsMaxStale {
		if age >= decisionsCacheTTL && decisionsCache.inflight == nil {
			done := make(chan struct{})
			decisionsCache.inflight = done
			go r.decisionsRenew(src, now, done)
			return decisionsServeRenewed, decisionsCache.resp, done
		}
		return decisionsServe, decisionsCache.resp, nil
	}
	if wait := decisionsCache.inflight; wait != nil {
		return decisionsWait, decisionsResponse{}, wait
	}
	done := make(chan struct{})
	decisionsCache.inflight = done
	return decisionsFetch, decisionsResponse{}, done
}

func (r *Router) decisionsRenew(src decisionsSources, now time.Time, done chan struct{}) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[decisions] renewal panic: %v", rec)
		}
	}()
	r.decisionsLoad(context.Background(), src, now, done)
}

func (r *Router) decisionsLoad(ctx context.Context, src decisionsSources, now time.Time, done chan struct{}) decisionsResponse {
	var resp decisionsResponse
	complete := false
	defer func() {
		decisionsCache.Lock()
		if complete && ctx.Err() == nil {
			decisionsCache.key, decisionsCache.at, decisionsCache.resp = src.key(), now, resp
		}
		decisionsCache.inflight = nil
		decisionsCache.Unlock()
		close(done)
	}()
	var brainState decisionsBrainState
	ids := r.decisionsSessionIDs()
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		resp.Accept = decisionsFetchAccept(ctx, src.accept)
	}()
	go func() {
		defer wg.Done()
		resp.Brain, brainState = decisionsReadBrain(ctx, src.brain)
	}()
	go func() {
		defer wg.Done()
		resp.Gates, resp.GatesAt, resp.GatesStale = r.decisionsGatesFor(ctx, src.traffic, ids, now.UnixMilli())
	}()
	wg.Wait()
	resp.At = now.UnixMilli()
	resp.Accept = decisionsMergeStateFile(resp.Accept, decisionsReadStateFile(src.stateFile, resp.At))
	resp.BrainOwned = brainState.owned
	resp.Engine = map[string]accept.Activity{}
	if r.acceptEngine != nil {
		resp.Engine = r.acceptEngine.Activity()
	}
	complete = true
	return resp
}

func decisionsEnv(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

func decisionsStateFilePath() string {
	if v := strings.TrimSpace(os.Getenv("ACCEPT_DECIDING_FILE")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".sigmashake", "accept", "deciding.json")
}

func decisionsLoopbackURL(base, path string) string {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return ""
	}
	host := u.Hostname()
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return ""
		}
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host, "/") + path
}

func decisionsGetJSON(ctx context.Context, base, path string, out any) bool {
	target := decisionsLoopbackURL(base, path)
	if target == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, decisionsTimeout)
	defer cancel()
	rq, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false
	}
	rs, err := decisionsHTTPClient.Do(rq)
	if err != nil {
		return false
	}
	defer rs.Body.Close()
	if rs.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(io.LimitReader(rs.Body, decisionsMaxBody)).Decode(out) == nil
}

func decisionsFetchAccept(ctx context.Context, base string) decisionsAccept {
	out := decisionsAccept{Inputs: []decisionsInput{}}
	var raw json.RawMessage
	if !decisionsGetJSON(ctx, base, "/api/inbox", &raw) {
		return out
	}
	list, answered, ok := decisionsFetchAcceptSplit(raw)
	if !ok {
		return out
	}
	out.Available = true
	out.Inputs = decisionsFetchAcceptMerge(out.Inputs, list, "")
	out.Inputs = decisionsFetchAcceptMerge(out.Inputs, answered, "answered")
	return out
}

func decisionsFetchAcceptSplit(raw json.RawMessage) (list, answered []json.RawMessage, ok bool) {
	if json.Unmarshal(raw, &list) == nil {
		return list, answered, true
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return list, answered, false
	}
	found := false
	for _, k := range []string{"inputs", "items", "inbox"} {
		if v, has := obj[k]; has && json.Unmarshal(v, &list) == nil {
			found = true
			break
		}
	}
	if !found {
		return list, answered, false
	}
	if v, has := obj["answered"]; has {
		_ = json.Unmarshal(v, &answered)
	}
	return list, answered, true
}

func decisionsFetchAcceptMerge(inputs []decisionsInput, items []json.RawMessage, state string) []decisionsInput {
	for _, item := range items {
		if in, ok := decisionsParseInput(item); ok {
			if state != "" {
				in.State = state
			}
			in.By = "accept"
			inputs = decisionsMergeInput(inputs, in)
		}
	}
	return inputs
}

func decisionsParseInput(item json.RawMessage) (decisionsInput, bool) {
	var e struct {
		SessionID string `json:"sessionId"`
		Session   struct {
			ID string `json:"id"`
		} `json:"session"`
		Kind     string `json:"kind"`
		Analysis *struct {
			State  string   `json:"state"`
			Since  float64  `json:"since"`
			AutoAt *float64 `json:"autoAt"`
		} `json:"analysis"`
	}
	if json.Unmarshal(item, &e) != nil {
		return decisionsInput{}, false
	}
	id := e.SessionID
	if id == "" {
		id = e.Session.ID
	}
	if id == "" {
		return decisionsInput{}, false
	}
	in := decisionsInput{SessionID: id, Kind: e.Kind, State: "manual"}
	if e.Analysis != nil {
		switch e.Analysis.State {
		case "waiting", "deciding", "answered", "paused", "manual":
			in.State = e.Analysis.State
		}
		in.Since, in.AutoAt = e.Analysis.Since, e.Analysis.AutoAt
	}
	return in, true
}

func decisionsMergeInput(list []decisionsInput, in decisionsInput) []decisionsInput {
	for i := range list {
		if list[i].SessionID != in.SessionID {
			continue
		}
		cur := list[i]
		switch {
		case cur.State == "deciding" && in.State != "deciding":
		case in.State == "deciding" && cur.State != "deciding":
			list[i] = in
		case in.Since > cur.Since:
			list[i] = in
		}
		return list
	}
	return append(list, in)
}

type decisionsStateFile struct {
	Version   int     `json:"version"`
	By        string  `json:"by"`
	UpdatedAt float64 `json:"updatedAt"`
	Sessions  map[string]struct {
		State string  `json:"state"`
		Since float64 `json:"since"`
		Kind  string  `json:"kind"`
	} `json:"sessions"`
}

func decisionsReadStateFile(path string, nowMs int64) *decisionsStateFile {
	data := decisionsReadStateFileBytes(path)
	if data == nil {
		return nil
	}
	var sf decisionsStateFile
	if json.Unmarshal(data, &sf) != nil {
		return nil
	}
	if float64(nowMs)-sf.UpdatedAt > decisionsStateFileMaxAgeMs {
		return nil
	}
	decisionsReadStateFilePrune(&sf, nowMs)
	if strings.TrimSpace(sf.By) == "" {
		sf.By = "decider"
	}
	return &sf
}

func decisionsReadStateFileBytes(path string) []byte {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, decisionsStateFileMax+1))
	if err != nil || len(data) > decisionsStateFileMax {
		return nil
	}
	return data
}

func decisionsReadStateFilePrune(sf *decisionsStateFile, nowMs int64) {
	for id, s := range sf.Sessions {
		if id == "" || (s.State != "deciding" && s.State != "answered") || float64(nowMs)-s.Since > decisionsStateSessionMaxMs {
			delete(sf.Sessions, id)
		}
	}
}

func decisionsMergeStateFile(acc decisionsAccept, sf *decisionsStateFile) decisionsAccept {
	if sf == nil {
		return acc
	}
	acc.Available = true
	ids := make([]string, 0, len(sf.Sessions))
	for id := range sf.Sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := sf.Sessions[id]
		acc.Inputs = decisionsMergeInput(acc.Inputs, decisionsInput{
			SessionID: id, Kind: s.Kind, State: s.State, Since: s.Since, AutoAt: nil, By: sf.By,
		})
	}
	return acc
}

func decisionsReadBrain(ctx context.Context, base string) (decisionsBrain, decisionsBrainState) {
	var s struct {
		Choosing    json.RawMessage `json:"choosing"`
		Phase       *string         `json:"phase"`
		Since       *float64        `json:"since"`
		TickRunning bool            `json:"tickRunning"`
		LastTickAt  *float64        `json:"lastTickAt"`
		Ledger      json.RawMessage `json:"ledger"`
	}
	if !decisionsGetJSON(ctx, base, "/api/state", &s) {
		return decisionsBrain{}, decisionsBrainState{owned: map[string]decisionsBrainOwned{}}
	}
	state := decisionsBrainLedger(s.Ledger)
	var obj struct {
		Active bool     `json:"active"`
		Since  *float64 `json:"since"`
		Phase  *string  `json:"phase"`
	}
	if len(s.Choosing) > 0 && s.Choosing[0] == '{' && json.Unmarshal(s.Choosing, &obj) == nil {
		return decisionsBrain{Available: true, Choosing: obj.Active, Phase: obj.Phase, Since: obj.Since}, state
	}
	out := decisionsBrain{Available: true, Choosing: s.TickRunning, Phase: s.Phase, Since: s.Since}
	switch string(s.Choosing) {
	case "true":
		out.Choosing = true
	case "false":
		out.Choosing = false
	}
	if out.Phase == nil {
		p := "idle"
		if out.Choosing {
			p = "choosing"
		}
		out.Phase = &p
	}
	if out.Since == nil {
		out.Since = s.LastTickAt
	}
	return out, state
}
