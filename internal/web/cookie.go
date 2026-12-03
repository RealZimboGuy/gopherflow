package web

import (
	"net/http"
	"strings"

	"github.com/RealZimboGuy/gopherflow/internal/config"
)

// cookieSecure reports whether the session cookie should carry the Secure flag. GFLOW_WEB_COOKIE_SECURE=true or
// false forces it; auto (the default) sets it when the request came over TLS or through a proxy that says
// X-Forwarded-Proto: https, and leaves it off for plain HTTP such as localhost.
func cookieSecure(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(config.GetSystemSettingString(config.WEB_COOKIE_SECURE))) {
	case "true":
		return true
	case "false":
		return false
	}
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}
