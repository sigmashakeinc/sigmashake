package server

import (
	"context"
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

const (
	principalSourceOwner  = "owner"
	principalSourcePlugin = "plugin"
)

type principal struct {
	ID     string
	Name   string
	Role   string
	Source string
	Minter string
}

func ownerPrincipal() principal {
	return principal{ID: roleOwner, Name: roleOwner, Role: roleOwner, Source: principalSourceOwner}
}

func operatorPrincipal(op operators.Operator) principal {
	return principal{ID: op.ID, Name: op.Name, Role: string(op.Role), Source: operators.NormalizeSource(op.Source)}
}

func pluginPrincipal(p browserPluginPrincipal) principal {
	return principal{ID: "plugin:" + p.ID, Name: p.ID, Role: p.Role, Source: principalSourcePlugin, Minter: p.Minter}
}

type principalCtxKey struct{}

type gateIdentity struct {
	p            principal
	credential   string
	session      bool
	legacyCookie bool
	exchange     *sessionExchange
}

func withAuthPrincipal(req *http.Request, auth authResult) *http.Request {
	if auth.principal.ID == "" {
		return req
	}
	return req.WithContext(context.WithValue(req.Context(), principalCtxKey{}, gateIdentity{
		p: auth.principal, credential: auth.credential, session: auth.session, legacyCookie: auth.legacyCookie && !auth.session,
		exchange: auth.exchange,
	}))
}

func withPrincipal(req *http.Request, p principal, credential string) *http.Request {
	return withSessionPrincipal(req, p, credential, false)
}

func withSessionPrincipal(req *http.Request, p principal, credential string, session bool) *http.Request {
	if p.ID == "" {
		return req
	}
	return req.WithContext(context.WithValue(req.Context(), principalCtxKey{}, gateIdentity{p: p, credential: credential, session: session}))
}

func principalFromContext(ctx context.Context) (principal, bool) {
	id, ok := ctx.Value(principalCtxKey{}).(gateIdentity)
	return id.p, ok
}

func roleFromContext(ctx context.Context) string {
	if p, ok := principalFromContext(ctx); ok {
		return p.Role
	}
	return roleOwner
}

func (r *Router) shellRole(req *http.Request) (string, bool) {
	if p, ok := principalFromContext(req.Context()); ok {
		return p.Role, true
	}
	if r.ownerToken() == "" {
		return roleOwner, true
	}
	return "", false
}

func (r *Router) shellCredential(req *http.Request) string {
	id, ok := req.Context().Value(principalCtxKey{}).(gateIdentity)
	if !ok {
		return ""
	}
	if id.session {
		return id.credential
	}
	if id.p.Source == principalSourceOwner {
		if _, inURL := explicitQueryToken(req); inURL {
			return ""
		}
		if id.legacyCookie {
			return ""
		}
		return r.ownerToken()
	}
	return id.credential
}

func allowedClasses(role string) []routeClass {
	out := make([]routeClass, 0, len(allRouteClasses))
	for _, c := range allRouteClasses {
		if roleAllows(role, c) {
			out = append(out, c)
		}
	}
	return out
}
