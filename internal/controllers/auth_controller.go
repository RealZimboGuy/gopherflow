package controllers

import (
	"context"
	"net/http"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

type AuthController struct {
	UserRepo engine.UserRepo
}

func NewBaseController(userRepo engine.UserRepo) *AuthController {
	return &AuthController{UserRepo: userRepo}
}

func (wc *AuthController) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			next(w, r)
			return
		}
		// 1) Try session cookie
		if c, err := r.Cookie("sessionId"); err == nil && c.Value != "" {
			u, err := wc.UserRepo.FindBySessionID(c.Value, time.Now().UTC())
			if err == nil && isUserEnabled(u) {
				next(w, withUser(r, u))
				return
			}
		}
		// 2) Try API key from headers
		// Supported headers: X-API-Key: <key>
		apiKey := r.Header.Get("X-API-Key")
		if apiKey != "" {
			u, err := wc.UserRepo.FindByApiKey(apiKey)
			if err == nil && isUserEnabled(u) {

				// Proceed as authenticated, with the username and role in the request context
				next(w, withUser(r, u))
				return
			}
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		// An htmx request (a polling fragment, a search, a tab) must not follow a redirect: htmx would swap the
		// login page into the fragment's target and leave the rest of the page in place. HX-Redirect makes htmx
		// navigate the whole window to the login page instead.
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", "/login")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		// Otherwise redirect to login for browser flows
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
}

// withUser returns r with the user's name and role (re-read from the database on every request, so a demotion
// takes effect immediately) stored in its context.
func withUser(r *http.Request, u *domain.User) *http.Request {
	ctx := context.WithValue(r.Context(), core.CtxKeyUsername, u.Username)
	ctx = context.WithValue(ctx, core.CtxKeyUserRole, u.EffectiveRole())
	return r.WithContext(ctx)
}

// IsAdmin reports whether the authenticated user of r has the ADMIN role. A request that carries no role
// (not authenticated through RequireAuth) is not an admin.
func IsAdmin(r *http.Request) bool {
	role, _ := r.Context().Value(core.CtxKeyUserRole).(string)
	return role == domain.RoleAdmin
}

// ForbiddenMessage is the body of the 403 returned to a read-only user.
const ForbiddenMessage = "Forbidden: read-only user"

// RequireAdmin is RequireAuth plus a 403 for any user whose role is not ADMIN.
func (wc *AuthController) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return wc.RequireAdminOr(next, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, ForbiddenMessage, http.StatusForbidden)
	})
}

// RequireAdminOr is like RequireAdmin but lets the caller render the 403 response.
func (wc *AuthController) RequireAdminOr(next http.HandlerFunc, forbidden http.HandlerFunc) http.HandlerFunc {
	return wc.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		// RequireAuth lets /login through unauthenticated; never treat that as an admin.
		if !IsAdmin(r) {
			forbidden(w, r)
			return
		}
		next(w, r)
	})
}

func isUserEnabled(u *domain.User) bool {
	if u == nil {
		return false
	}
	return u.Enabled.Valid && u.Enabled.Bool
}
