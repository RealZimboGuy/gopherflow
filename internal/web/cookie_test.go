package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/internal/config"
)

func TestCookieSecure(t *testing.T) {
	cases := []struct {
		name, setting string
		tls           bool
		proto         string
		want          bool
	}{
		{"auto plain", "", false, "", false},
		{"auto tls", "auto", true, "", true},
		{"auto behind https proxy", "auto", false, "HTTPS", true},
		{"auto behind http proxy", "auto", false, "http", false},
		{"forced true", "true", false, "", true},
		{"forced false", "false", true, "https", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(config.WEB_COOKIE_SECURE, c.setting)
			r := httptest.NewRequest("GET", "/", nil)
			if c.tls {
				r.TLS = &tls.ConnectionState{}
			}
			if c.proto != "" {
				r.Header.Set("X-Forwarded-Proto", c.proto)
			}
			if got := cookieSecure(r); got != c.want {
				t.Errorf("cookieSecure = %v, want %v", got, c.want)
			}
		})
	}
}

func TestLoginSetsSecureCookieBehindHTTPSProxy(t *testing.T) {
	rw := newRoleWeb(t)
	seedPasswordUser(t, rw, "proxied", "ADMIN", "proxied-password", "sess-proxied")

	req := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"username": {"proxied"}, "password": {"proxied-password"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	rw.mux.ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d", w.Code)
	}
	if sc := w.Header().Get("Set-Cookie"); !strings.Contains(sc, "Secure") {
		t.Errorf("Set-Cookie %q lacks Secure", sc)
	}
}
