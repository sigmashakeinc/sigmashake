package server

import (
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	hostClaimsLimit      = "500"
	hostClaimsBodyMax    = 8 << 20
	hostClaimsMax        = 200
	hostClaimsMessageMax = 120
	hostClaimsPathsMax   = 5
)

var hostClaimsTimeout = 750 * time.Millisecond

var hostClaimsBoardBase = func() string {
	if testing.Testing() {
		return ""
	}
	return agentthreads.DefaultBoardURL
}

type hostClaim struct {
	WorkID  string   `json:"workId"`
	Project string   `json:"project"`
	Host    string   `json:"host"`
	Agent   string   `json:"agent"`
	Message string   `json:"message"`
	Paths   []string `json:"paths"`
}

type boardPost struct {
	Host    string   `json:"host"`
	Agent   string   `json:"agent"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	WorkID  string   `json:"work_id"`
	Paths   []string `json:"paths"`
}

var hostClaimsState struct {
	mu       sync.Mutex
	posts    []boardPost
	good     time.Time
	lastGood bool
}

func hostClaimsReset() {
	hostClaimsState.mu.Lock()
	defer hostClaimsState.mu.Unlock()
	hostClaimsState.posts = nil
	hostClaimsState.good = time.Time{}
	hostClaimsState.lastGood = false
}

func hostClaimsRefresh() {
	now := hostStatusNow()
	base := hostClaimsBoardBase()
	var out struct {
		Claims []boardPost `json:"claims"`
	}
	ok := base != "" &&
		hostStatusFetchMax(factoryHTTPClient, hostClaimsTimeout, base+"/api/claims?limit="+hostClaimsLimit, &out, hostClaimsBodyMax) == ""
	st := &hostClaimsState
	st.mu.Lock()
	defer st.mu.Unlock()
	st.lastGood = ok
	if ok {
		st.posts, st.good = out.Claims, now
	}
}

func hostClaimsPeek(now time.Time) ([]hostClaim, bool) {
	st := &hostClaimsState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.good.IsZero() || now.Sub(st.good) > hostGateStaleMax {
		return []hostClaim{}, true
	}
	return hostClaimsMap(st.posts), !st.lastGood
}

type claimPaths struct {
	project string
	paths   []string
}

func groupClaimPaths(paths []string) []claimPaths {
	var out []claimPaths
	index := map[string]int{}
	for _, p := range paths {
		proj := terminalSubProject(agentthreads.DeriveProject(p))
		if proj == "" {
			continue
		}
		i, seen := index[proj]
		if !seen {
			i = len(out)
			index[proj] = i
			out = append(out, claimPaths{project: proj})
		}
		if len(out[i].paths) < hostClaimsPathsMax {
			out[i].paths = append(out[i].paths, hostCutRunes(claimRelPath(p, proj), hostStatusHolderMax))
		}
	}
	return out
}

func claimRelPath(p, project string) string {
	parts := strings.Split(strings.ReplaceAll(p, `\`, "/"), "/")
	for i, c := range parts {
		if c == project || strings.HasPrefix(c, project+".") {
			return strings.Join(parts[i:], "/")
		}
	}
	return p
}

func hostClaimsMap(claims []boardPost) []hostClaim {
	out := []hostClaim{}
	for _, c := range claims {
		msg := c.Subject
		if msg == "" {
			msg = c.Body
		}
		for _, g := range groupClaimPaths(c.Paths) {
			if len(out) >= hostClaimsMax {
				return sortHostClaims(out)
			}
			out = append(out, hostClaim{
				WorkID:  hostCutRunes(c.WorkID, hostStatusHolderMax),
				Project: g.project,
				Host:    hostCutRunes(c.Host, hostStatusHolderMax),
				Agent:   hostCutRunes(c.Agent, hostStatusHolderMax),
				Message: hostCutRunes(msg, hostClaimsMessageMax),
				Paths:   g.paths,
			})
		}
	}
	return sortHostClaims(out)
}

func sortHostClaims(c []hostClaim) []hostClaim {
	sort.SliceStable(c, func(i, j int) bool {
		a, b := c[i], c[j]
		switch {
		case a.Project != b.Project:
			return a.Project < b.Project
		case a.WorkID != b.WorkID:
			return a.WorkID < b.WorkID
		case a.Agent != b.Agent:
			return a.Agent < b.Agent
		case a.Host != b.Host:
			return a.Host < b.Host
		}
		return a.Message < b.Message
	})
	return c
}
