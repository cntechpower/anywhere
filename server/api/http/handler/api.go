package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/cntechpower/anywhere/pkg/authsig"
	"github.com/cntechpower/anywhere/server/api/auth"
	"github.com/cntechpower/anywhere/server/server"
)

var errForbidden = errors.New("forbidden: insufficient permissions")

type authUserContextKey struct{}
type authReadOnlyContextKey struct{}
type authTypeContextKey struct{}

func withAuthUser(ctx context.Context, userName string) context.Context {
	return context.WithValue(ctx, authUserContextKey{}, userName)
}

func withAuthMeta(ctx context.Context, userName, authType string, readOnly bool) context.Context {
	ctx = context.WithValue(ctx, authUserContextKey{}, userName)
	ctx = context.WithValue(ctx, authTypeContextKey{}, authType)
	ctx = context.WithValue(ctx, authReadOnlyContextKey{}, readOnly)
	return ctx
}

func authUserFromRequest(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	u, ok := r.Context().Value(authUserContextKey{}).(string)
	return u, ok && u != ""
}

func authMetaFromRequest(r *http.Request) (userName, authType string, readOnly bool) {
	if r == nil {
		return "", "none", false
	}
	userName, _ = r.Context().Value(authUserContextKey{}).(string)
	authType, _ = r.Context().Value(authTypeContextKey{}).(string)
	if authType == "" {
		authType = "none"
	}
	readOnly, _ = r.Context().Value(authReadOnlyContextKey{}).(bool)
	return userName, authType, readOnly
}

// API is the HTTP console application. All dependencies are injected so the
// handler layer has no package level singletons and can be exercised in tests.
type API struct {
	server    *server.Server
	users     *auth.UserValidator
	jwt       *auth.JwtValidator
	nonces    *authsig.NonceCache
	staticDir string
}

func New(s *server.Server, users *auth.UserValidator, jwt *auth.JwtValidator) *API {
	return &API{
		server:    s,
		users:     users,
		jwt:       jwt,
		nonces:    authsig.NewNonceCache(2 * authsig.MaxClockSkew),
		staticDir: "./static",
	}
}

func (a *API) SetStaticDir(dir string) {
	if dir != "" {
		a.staticDir = dir
	}
}

func (a *API) Server() *server.Server {
	return a.server
}

func (a *API) JWT() *auth.JwtValidator {
	return a.jwt
}

// scopedUser returns the username to restrict queries to when the caller is an
// authenticated non-admin user.
func (a *API) scopedUser(r *http.Request) (string, bool) {
	u, ok := authUserFromRequest(r)
	if !ok {
		return "", false
	}
	if a.users != nil && a.users.IsAdmin(u) {
		return "", false
	}
	return u, true
}

func (a *API) authorizeUser(r *http.Request, targetUser string) error {
	scoped, restricted := a.scopedUser(r)
	if !restricted || scoped == targetUser {
		return nil
	}
	return errForbidden
}
