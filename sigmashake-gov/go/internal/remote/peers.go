package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type Peer struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Token   string `json:"token"`
	AddedAt int64  `json:"added_at"`
}

var (
	ErrBadPeerURL  = errors.New("remote: peer url must be http://<tailnet host>:5601")
	ErrBadPeerName = errors.New("remote: peer name must match [a-z0-9][a-z0-9-]{0,62}")
	ErrBadLink     = errors.New("remote: not a valid pair link")
	ErrPeersLocked = errors.New("remote: the peer store is locked by another ssg process; try again")
)

const pairLinkScheme = "sigmashake-remote"

var (
	peerNameRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	peerNameJunkRE = regexp.MustCompile(`[^a-z0-9-]+`)
	peerHostRE     = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+ts\.net$`)
	peersMu        sync.Mutex
	peersLockWait  = 5 * time.Second
)

func PeersPath() string { return config.Path("remote.peers.json") }

func peersLockPath() string { return PeersPath() + ".lock" }

func withPeersFileLock(fn func() error) error {
	acquired := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- config.WithPathLock(peersLockPath(), func() error {
			close(acquired)
			<-release
			return nil
		})
	}()
	timer := time.NewTimer(peersLockWait)
	defer timer.Stop()
	select {
	case <-acquired:
	case err := <-done:
		return fmt.Errorf("remote: lock peer store: %w", err)
	case <-timer.C:
		close(release)
		return ErrPeersLocked
	}
	defer func() {
		close(release)
		<-done
	}()
	return fn()
}

func ValidPeerName(s string) bool { return peerNameRE.MatchString(s) }

func readPeers() ([]Peer, error) {
	raw, err := os.ReadFile(PeersPath())
	if errors.Is(err, fs.ErrNotExist) {
		return []Peer{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("remote: read peers: %w", err)
	}
	var peers []Peer
	if err := json.Unmarshal(raw, &peers); err != nil {
		return nil, fmt.Errorf("remote: peers file is not valid JSON: %w", err)
	}
	if peers == nil {
		peers = []Peer{}
	}
	return peers, nil
}

func writePeers(peers []Peer) error {
	sort.Slice(peers, func(i, j int) bool { return peers[i].Name < peers[j].Name })
	raw, err := json.MarshalIndent(peers, "", "  ")
	if err != nil {
		return fmt.Errorf("remote: encode peers: %w", err)
	}
	if err := config.AtomicWriteSecret(PeersPath(), append(raw, '\n')); err != nil {
		return fmt.Errorf("remote: write peers: %w", err)
	}
	return nil
}

func ListPeers() ([]Peer, error) {
	peers, err := readPeers()
	if err != nil {
		return nil, err
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Name < peers[j].Name })
	return peers, nil
}

func LookupPeer(name string) (Peer, bool) {
	name = strings.ToLower(name)
	if !ValidPeerName(name) {
		return Peer{}, false
	}
	peers, err := readPeers()
	if err != nil {
		return Peer{}, false
	}
	for _, p := range peers {
		if p.Name == name {
			return p, true
		}
	}
	return Peer{}, false
}

func RemovePeer(name string) (bool, error) {
	name = strings.ToLower(name)
	peersMu.Lock()
	defer peersMu.Unlock()
	removed := false
	err := withPeersFileLock(func() (e error) {
		removed, e = removePeerLocked(name)
		return e
	})
	return removed, err
}

func removePeerLocked(name string) (bool, error) {
	peers, err := readPeers()
	if err != nil {
		return false, err
	}
	kept := make([]Peer, 0, len(peers))
	for _, p := range peers {
		if p.Name != name {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(peers) {
		return false, nil
	}
	if err := writePeers(kept); err != nil {
		return false, err
	}
	return true, nil
}

func ParsePairLink(link string) (baseURL, token, name string, err error) {
	u, perr := url.Parse(strings.TrimSpace(link))
	if perr != nil || u.Scheme != pairLinkScheme || u.Host != "pair" {
		return "", "", "", ErrBadLink
	}
	q, qerr := url.ParseQuery(u.RawQuery)
	if qerr != nil || q.Get("v") != "1" {
		return "", "", "", ErrBadLink
	}
	token = q.Get("token")
	if token == "" || strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return "", "", "", ErrBadLink
	}
	return q.Get("url"), token, q.Get("name"), nil
}

func peerHostOK(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return !strings.Contains(host, ":") && ip.To4() != nil && tailnetNet.Contains(ip)
	}
	return peerHostRE.MatchString(host)
}

func validatePeerURL(raw string) (base, host string, err error) {
	u, perr := url.Parse(raw)
	if perr != nil || raw == "" || strings.ContainsAny(raw, "?#") {
		return "", "", ErrBadPeerURL
	}
	if u.Scheme != "http" || u.User != nil || u.Port() != strconv.Itoa(Port) || (u.Path != "" && u.Path != "/") {
		return "", "", ErrBadPeerURL
	}
	host = strings.ToLower(u.Hostname())
	if !peerHostOK(host) {
		return "", "", ErrBadPeerURL
	}
	return "http://" + host + ":" + strconv.Itoa(Port), host, nil
}

func peerNameFromHost(host string) string {
	if net.ParseIP(host) != nil {
		return strings.ReplaceAll(host, ".", "-")
	}
	label, _, _ := strings.Cut(host, ".")
	return label
}

func sanitizePeerName(s string) string {
	s = strings.Trim(peerNameJunkRE.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

func resolvePeerName(linkName, override, host string) (string, error) {
	name := ""
	if override != "" {
		name = strings.ToLower(strings.TrimSpace(override))
	} else if name = sanitizePeerName(linkName); name == "" {
		name = peerNameFromHost(host)
	}
	if !ValidPeerName(name) {
		return "", ErrBadPeerName
	}
	return name, nil
}

func AddPeerFromLink(link string, nameOverride string) (Peer, error) {
	rawURL, token, name, err := ParsePairLink(link)
	if err != nil {
		return Peer{}, err
	}
	base, host, err := validatePeerURL(rawURL)
	if err != nil {
		return Peer{}, err
	}
	name, err = resolvePeerName(name, nameOverride, host)
	if err != nil {
		return Peer{}, err
	}
	peersMu.Lock()
	defer peersMu.Unlock()
	var peer Peer
	err = withPeersFileLock(func() (e error) {
		peer, e = addPeerLocked(Peer{Name: name, BaseURL: base, Token: token, AddedAt: time.Now().Unix()})
		return e
	})
	return peer, err
}

func addPeerLocked(peer Peer) (Peer, error) {
	name := peer.Name
	peers, err := readPeers()
	if err != nil {
		return Peer{}, err
	}
	kept := make([]Peer, 0, len(peers)+1)
	for _, p := range peers {
		if p.Name != name {
			kept = append(kept, p)
		}
	}
	if err := writePeers(append(kept, peer)); err != nil {
		return Peer{}, err
	}
	return peer, nil
}
