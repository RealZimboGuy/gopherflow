package repository

import (
	"database/sql"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// UserRepository provides persistence methods for the users table.
type UserRepository struct {
	db    *sql.DB
	clock core.Clock
}

func NewUserRepository(db *sql.DB, clock core.Clock) *UserRepository {
	return &UserRepository{db: db, clock: clock}
}

// Save inserts a new user and returns its generated id.
// It will set Created to now if it's not provided (null or zero).
func (r *UserRepository) Save(u *domain.User) (int64, error) {
	// Ensure created timestamp is set if not valid
	if !u.Created.Valid {
		u.Created = sql.NullTime{Time: r.clock.Now().UTC(), Valid: true}
	}

	base := `
        INSERT INTO users (username, password, retry_count, session_id,api_key, sessionExpiry, created, enabled, role)
        VALUES (` + placeholder(1) + `,` + placeholder(2) + `,` + placeholder(3) + `,` + placeholder(4) + `,` + placeholder(5) + `,` + placeholder(6) + `,` + placeholder(7) + `,` + placeholder(8) + `,` + placeholder(9) + `)
    `

	if u.Role == "" {
		u.Role = domain.RoleAdmin
	}

	var id int64
	var err error
	if supportsReturning() {
		err = r.db.QueryRow(
			base+" RETURNING id",
			u.Username,
			u.Password,
			u.RetryCount,
			u.SessionID,
			u.ApiKey,
			u.SessionExpiry,
			u.Created,
			u.Enabled,
			u.Role,
		).Scan(&id)
	} else {
		res, e := r.db.Exec(base,
			u.Username,
			u.Password,
			u.RetryCount,
			u.SessionID,
			u.ApiKey,
			u.SessionExpiry,
			u.Created,
			u.Enabled,
			u.Role,
		)
		if e != nil {
			err = e
		} else {
			newID, e2 := res.LastInsertId()
			if e2 != nil {
				err = e2
			} else {
				id = newID
			}
		}
	}
	if err != nil {
		return 0, err
	}
	u.ID = id
	return id, nil
}

// FindByUsername fetches a user by exact username. Returns (nil, nil) if not found.
func (r *UserRepository) FindByUsername(username string) (*domain.User, error) {
	query := `
        SELECT id, username, password, retry_count, session_id, api_key,sessionExpiry, created, enabled, role
        FROM users
        WHERE username =` + placeholder(1) + `
        LIMIT 1
    `

	var u domain.User
	var role sql.NullString
	err := r.db.QueryRow(query, username).Scan(
		&u.ID,
		&u.Username,
		&u.Password,
		&u.RetryCount,
		&u.SessionID,
		&u.ApiKey,
		&u.SessionExpiry,
		&u.Created,
		&u.Enabled,
		&role,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = roleOrAdmin(role)
	return &u, nil
}

// FindBySessionID fetches a user by session_id and ensures sessionExpiry is in the future.
func (r *UserRepository) FindBySessionID(sessionID string, now time.Time) (*domain.User, error) {
	query := `
        SELECT id, username, password, retry_count, session_id,api_key, sessionExpiry, created, enabled, role
        FROM users
        WHERE session_id = ` + placeholder(1) + ` AND sessionExpiry > ` + placeholder(2) + `
        LIMIT 1
    `
	var u domain.User
	var role sql.NullString
	err := r.db.QueryRow(query, sessionID, now).Scan(
		&u.ID,
		&u.Username,
		&u.Password,
		&u.RetryCount,
		&u.SessionID,
		&u.ApiKey,
		&u.SessionExpiry,
		&u.Created,
		&u.Enabled,
		&role,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = roleOrAdmin(role)
	return &u, nil
}

// UpdateSession sets session_id and sessionExpiry for a user by id.
func (r *UserRepository) UpdateSession(userID int64, sessionID string, expiry time.Time) error {
	query := `
        UPDATE users
        SET session_id = ` + placeholder(1) + `, sessionExpiry = ` + placeholder(2) + `
        WHERE id = ` + placeholder(3) + `
    `
	_, err := r.db.Exec(query, sessionID, formatDateInDatabase(expiry), userID)
	return err
}

// ClearSessionBySessionID nulls session_id and sessionExpiry for the user with the given current session_id.
func (r *UserRepository) ClearSessionBySessionID(sessionID string) error {
	query := `
        UPDATE users
        SET session_id = NULL, sessionExpiry = NULL
        WHERE session_id =` + placeholder(1) + `
    `
	_, err := r.db.Exec(query, sessionID)
	return err
}

// FindByApiKey fetches a user by api_key (exact match). Returns (nil, nil) if not found.
func (r *UserRepository) FindByApiKey(apiKey string) (*domain.User, error) {
	query := `
        SELECT id, username, password, retry_count, session_id, api_key,sessionExpiry, created, enabled, role
        FROM users
        WHERE api_key = ` + placeholder(1) + `
        LIMIT 1
    `
	var u domain.User
	var role sql.NullString
	err := r.db.QueryRow(query, apiKey).Scan(
		&u.ID,
		&u.Username,
		&u.Password,
		&u.RetryCount,
		&u.SessionID,
		&u.ApiKey,
		&u.SessionExpiry,
		&u.Created,
		&u.Enabled,
		&role,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = roleOrAdmin(role)
	return &u, nil
}

// FindAll returns all users ordered by id ascending.
func (r *UserRepository) FindAll() (*[]domain.User, error) {
	query := `
        SELECT id, username, password, retry_count, session_id, api_key,sessionExpiry, created, enabled, role
        FROM users
        ORDER BY id ASC
    `

	rows, err := r.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]domain.User, 0)
	for rows.Next() {
		var u domain.User
		var role sql.NullString
		if err := rows.Scan(
			&u.ID,
			&u.Username,
			&u.Password,
			&u.RetryCount,
			&u.SessionID,
			&u.ApiKey,
			&u.SessionExpiry,
			&u.Created,
			&u.Enabled,
			&role,
		); err != nil {
			return nil, err
		}
		u.Role = roleOrAdmin(role)
		users = append(users, u)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &users, nil
}

// FindById fetches a user by ID. Returns (nil, nil) if not found.
func (r *UserRepository) FindById(id int64) (*domain.User, error) {
	query := `
        SELECT id, username, password, retry_count, session_id, api_key,sessionExpiry, created, enabled, role
        FROM users
        WHERE id = ` + placeholder(1) + `
        LIMIT 1
    `

	var u domain.User
	var role sql.NullString
	err := r.db.QueryRow(query, id).Scan(
		&u.ID,
		&u.Username,
		&u.Password,
		&u.RetryCount,
		&u.SessionID,
		&u.ApiKey,
		&u.SessionExpiry,
		&u.Created,
		&u.Enabled,
		&role,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = roleOrAdmin(role)
	return &u, nil
}

// DeleteById deletes a user by ID.
func (r *UserRepository) DeleteById(id int64) error {
	query := `
        DELETE FROM users 
        WHERE id = ` + placeholder(1) + `
    `
	_, err := r.db.Exec(query, id)
	return err
}

// roleOrAdmin maps a NULL or empty role column to ADMIN, so rows that predate roles keep full access.
func roleOrAdmin(role sql.NullString) string {
	if !role.Valid || role.String == "" {
		return domain.RoleAdmin
	}
	return role.String
}

// UpdateUser updates a user's username, API key, enabled status and role.
func (r *UserRepository) UpdateUser(id int64, username string, apiKey sql.NullString, enabled sql.NullBool, role string) error {
	if role == "" {
		role = domain.RoleAdmin
	}
	query := `
        UPDATE users
        SET username = ` + placeholder(1) + `,
            api_key = ` + placeholder(2) + `,
            enabled = ` + placeholder(3) + `,
            role = ` + placeholder(4) + `
        WHERE id = ` + placeholder(5) + `
    `
	_, err := r.db.Exec(query, username, apiKey, enabled, role, id)
	return err
}

// UpdatePassword stores a new bcrypt password hash for the user and changes nothing else.
func (r *UserRepository) UpdatePassword(id int64, passwordHash string) error {
	query := `UPDATE users SET password = ` + placeholder(1) + ` WHERE id = ` + placeholder(2)
	_, err := r.db.Exec(query, passwordHash, id)
	return err
}

// CountEnabledAdmins returns how many enabled users have the ADMIN role (a NULL or empty role counts as ADMIN).
func (r *UserRepository) CountEnabledAdmins() (int, error) {
	query := `
        SELECT COUNT(*) FROM users
        WHERE enabled = ` + placeholder(1) + ` AND (role = ` + placeholder(2) + ` OR role IS NULL OR role = '')
    `
	var n int
	if err := r.db.QueryRow(query, true, domain.RoleAdmin).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
