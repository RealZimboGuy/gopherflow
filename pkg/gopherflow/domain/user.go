package domain

import (
	"database/sql"
)

// User is a console or API account. Password holds a bcrypt hash, ApiKey
// authenticates REST requests, and SessionID with SessionExpiry backs the
// console's cookie session. Password and SessionID are never serialised to
// JSON, so no API response can expose them.
type User struct {
	ID            int64          `json:"id"`
	Username      string         `json:"username"`
	Password      string         `json:"-"`
	RetryCount    sql.NullInt32  `json:"retryCount"`
	SessionID     sql.NullString `json:"-"`
	ApiKey        sql.NullString `json:"apiKey"`
	SessionExpiry sql.NullTime   `json:"sessionExpiry"`
	Created       sql.NullTime   `json:"created"`
	Enabled       sql.NullBool   `json:"enabled"`
	Role          string         `json:"role"`
}

// The two user roles. ADMIN may do everything; READ_ONLY may view but not change anything.
const (
	RoleAdmin    = "ADMIN"
	RoleReadOnly = "READ_ONLY"
)

// ValidRole reports whether role is one of the two known roles.
func ValidRole(role string) bool {
	return role == RoleAdmin || role == RoleReadOnly
}

// EffectiveRole returns the user's role, treating an empty role as ADMIN so rows that predate roles keep working.
func (u *User) EffectiveRole() string {
	if u == nil || u.Role == "" {
		return RoleAdmin
	}
	return u.Role
}
