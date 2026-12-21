package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

const browserPluginOperatorLabel = "ssg-plugin-op/v1\x00"

const maxPluginOperatorSources = 16

const pluginKeyCacheMax = 256

type pluginKeyCacheKey struct {
	id, hash, role string
	epoch          int
}

type pluginKeyCache struct {
	mu   sync.Mutex
	gen  uint64
	keys map[pluginKeyCacheKey][]byte
}

func (c *pluginKeyCache) get(gen uint64, key browserPluginAuthKey, op operators.Operator) []byte {
	if c == nil {
		return browserPluginOperatorKey(key, op)
	}
	k := pluginKeyCacheKey{id: op.ID, hash: op.TokenSHA256, role: string(op.Role), epoch: op.RoleEpoch}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keys == nil || c.gen != gen {
		c.keys = make(map[pluginKeyCacheKey][]byte)
		c.gen = gen
	}
	if v, ok := c.keys[k]; ok {
		return v
	}
	v := browserPluginOperatorKey(key, op)
	if len(c.keys) >= pluginKeyCacheMax {
		c.keys = make(map[pluginKeyCacheKey][]byte)
	}
	c.keys[k] = v
	return v
}

type pluginOperatorSource struct {
	store *operators.Store
	now   func() time.Time
	keys  *pluginKeyCache
}

var pluginOperatorSources = struct {
	sync.RWMutex
	m map[browserPluginAuthKey][]pluginOperatorSource
}{m: map[browserPluginAuthKey][]pluginOperatorSource{}}

func bindPluginOperators(key browserPluginAuthKey, store *operators.Store, now func() time.Time) {
	if key == (browserPluginAuthKey{}) || store == nil {
		return
	}
	if now == nil {
		now = time.Now
	}
	pluginOperatorSources.Lock()
	defer pluginOperatorSources.Unlock()
	list := pluginOperatorSources.m[key]
	for i := range list {
		if list[i].store == store {
			list[i].now = now
			return
		}
	}
	if len(list) >= maxPluginOperatorSources {
		list = list[1:]
	}
	pluginOperatorSources.m[key] = append(list, pluginOperatorSource{store: store, now: now, keys: &pluginKeyCache{}})
}

func (r *Router) attachOperatorStore(store *operators.Store) {
	r.opStore = store
	ks := r.pluginKeys()
	bindPluginOperators(ks.Cur, store, r.now)
	bindPluginOperators(ks.Prev, store, r.now)
}

func pluginOperatorSourcesFor(key browserPluginAuthKey) []pluginOperatorSource {
	pluginOperatorSources.RLock()
	defer pluginOperatorSources.RUnlock()
	return append([]pluginOperatorSource(nil), pluginOperatorSources.m[key]...)
}

func browserPluginOperatorKey(key browserPluginAuthKey, op operators.Operator) []byte {
	mac := hmac.New(sha256.New, key[:])
	input := browserPluginOperatorLabel + op.ID + "\x00" + op.TokenSHA256 + "\x00" + string(op.Role)
	if op.RoleEpoch != 0 {
		input += "\x00" + strconv.Itoa(op.RoleEpoch)
	}
	_, _ = mac.Write([]byte(input))
	return mac.Sum(nil)
}

func mintBrowserPluginTokenFor(id string, key browserPluginAuthKey, op operators.Operator, scope ...string) string {
	selected := browserPluginScopeOrdinary
	if len(scope) > 0 {
		selected = scope[0]
	}
	role := string(op.Role)
	if _, ok := operators.ParseRole(role); !ok || op.ID == "" || op.TokenSHA256 == "" {
		return ""
	}
	if key == (browserPluginAuthKey{}) || !browserPluginIDRE().MatchString(id) || !validBrowserPluginScope(id, selected) {
		return ""
	}
	mac := browserPluginMACWith(browserPluginOperatorKey(key, op), selected, role, id)
	return browserPluginTokenPrefix + selected + "." + role + "." + id + "." + base64.RawURLEncoding.EncodeToString(mac)
}

func browserPluginOperatorPrincipal(key browserPluginAuthKey, scope, role, id string, provided []byte) browserPluginPrincipal {
	for _, src := range pluginOperatorSourcesFor(key) {
		list := src.store.ActiveWithRole(operators.Role(role), src.now())
		gen := src.store.Generation()
		for _, op := range list {
			if hmac.Equal(provided, browserPluginMACWith(src.keys.get(gen, key, op), scope, role, id)) {
				return browserPluginPrincipal{ID: id, Scope: scope, Role: role, Minter: op.ID}
			}
		}
	}
	return browserPluginPrincipal{}
}

func authOffShellMintAllowed(req *http.Request) bool {
	if site := req.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if origin := req.Header.Get("Origin"); origin != "" {
		return originIsServeHost(origin, req.Host)
	}
	return true
}

func (r *Router) mintShellPluginCredential(req *http.Request, id, role, scope string) string {
	if role == roleOwner {
		st := r.ownerState()
		if (st == nil || st.cur == "") && !authOffShellMintAllowed(req) {
			return ""
		}
		return mintBrowserPluginTokenRole(id, r.pluginKeysOf(st).Cur, roleOwner, scope)
	}
	if r.opStore == nil {
		return ""
	}
	p, ok := principalFromContext(req.Context())
	if !ok {
		return ""
	}
	minter := p.ID
	if p.Source == principalSourcePlugin {
		minter = p.Minter
	}
	op, ok := r.opStore.Active(minter, r.now())
	if !ok || string(op.Role) != role {
		return ""
	}
	key := r.pluginKeys().Cur
	bindPluginOperators(key, r.opStore, r.now)
	return mintBrowserPluginTokenFor(id, key, op, scope)
}
