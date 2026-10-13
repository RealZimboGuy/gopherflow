package gopherflow

import "strings"

// redactDSN masks the password in a database URL so it can be logged.
//
// net/url's Redacted is not used because it cannot parse MySQL DSNs of the
// form mysql://user:pass@tcp(host:3306)/db. The userinfo is taken to end at
// the last "@" before any query string, so passwords containing "@" or "/"
// are still masked whole.
func redactDSN(dsn string) string {
	schemeEnd := strings.Index(dsn, "://")
	if schemeEnd < 0 {
		return dsn
	}
	rest := dsn[schemeEnd+3:]
	if q := strings.Index(rest, "?"); q >= 0 {
		rest = rest[:q]
	}
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return dsn
	}
	colon := strings.Index(rest[:at], ":")
	if colon < 0 {
		return dsn
	}
	start := schemeEnd + 3 + colon + 1
	end := schemeEnd + 3 + at
	return dsn[:start] + "xxxxx" + dsn[end:]
}
