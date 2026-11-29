package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// User is a local account.
type User struct {
	ID                 int64      `json:"id"`
	Username           string     `json:"username"`
	DisplayName        string     `json:"displayName"`
	Email              string     `json:"email"`
	Role               Role       `json:"role"`
	Disabled           bool       `json:"disabled"`
	MustChangePassword bool       `json:"mustChangePassword"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	LastLoginAt        *time.Time `json:"lastLoginAt,omitempty"`
}

// Session is an authenticated session.
type Session struct {
	User      User
	CSRF      string
	ExpiresAt time.Time
	tokenHash []byte
}

// Errors.
var (
	ErrBadCredentials = errors.New("wrong user name or password")
	ErrNoSession      = errors.New("not logged in, or the session has expired")
	ErrNotFound       = errors.New("user not found")
	ErrExists         = errors.New("a user with that name exists")
	ErrLastAdmin      = errors.New("the last active administrator cannot be removed, disabled or demoted")
)

// ThrottledError is returned while logins are locked.
type ThrottledError struct{ RetryAfter time.Duration }

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("too many failed logins; try again in %s", e.RetryAfter.Round(time.Second))
}

// Service implements users and sessions.
type Service struct {
	db      *db.DB
	cfg     config.Auth
	params  Params
	limiter *Limiter
	journal *journal.Journal
	log     *slog.Logger
	dummy   string
	now     func() time.Time
}

// NewService returns the auth service.
func NewService(d *db.DB, cfg config.Auth, j *journal.Journal, log *slog.Logger) (*Service, error) {
	p := Params{MemoryKiB: cfg.Argon2.MemoryKiB, Iterations: cfg.Argon2.Iterations, Parallelism: cfg.Argon2.Parallelism}
	dummy, err := HashPassword("not a real password, used to equalise timing", p)
	if err != nil {
		return nil, err
	}
	l := cfg.LoginLimit
	return &Service{
		db: d, cfg: cfg, params: p, journal: j, log: log, dummy: dummy, now: time.Now,
		limiter: NewLimiter(l.MaxFailures, l.Window.D(), l.Lockout.D(), l.MaxLockout.D()),
	}, nil
}

const userColumns = `id, username, display_name, email, role, disabled, must_change_password, created_at, updated_at, last_login_at`

func scanUser(row interface{ Scan(...any) error }, extra ...any) (User, error) {
	var u User
	var created, updated int64
	var last sql.NullInt64
	var role string
	dest := append([]any{&u.ID, &u.Username, &u.DisplayName, &u.Email, &role, &u.Disabled, &u.MustChangePassword, &created, &updated, &last}, extra...)
	if err := row.Scan(dest...); err != nil {
		return u, err
	}
	u.Role = Role(role)
	u.CreatedAt, u.UpdatedAt, u.LastLoginAt = db.FromMillis(created), db.FromMillis(updated), db.NullMillis(last)
	return u, nil
}

// Login checks a user name and password and opens a session. It returns
// the session token for the cookie.
func (s *Service) Login(ctx context.Context, username, password, remote, agent string) (string, *Session, error) {
	username = strings.TrimSpace(username)
	keys := []string{"ip:" + remote, "user:" + strings.ToLower(username)}
	if wait := s.limiter.Check(keys...); wait > 0 {
		return "", nil, &ThrottledError{RetryAfter: wait}
	}
	var hash string
	u, err := scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userColumns+`, password_hash FROM users WHERE username = ?`, username), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same time as a real check, so that timing does not
		// tell which user names exist.
		_, _, _ = VerifyPassword(s.dummy, password, s.params)
		s.fail(keys, username, remote, "unknown user")
		return "", nil, ErrBadCredentials
	}
	if err != nil {
		return "", nil, err
	}
	ok, rehash, err := VerifyPassword(hash, password, s.params)
	if err != nil {
		return "", nil, err
	}
	if !ok || u.Disabled {
		reason := "wrong password"
		if ok {
			reason = "account disabled"
		}
		s.fail(keys, username, remote, reason)
		return "", nil, ErrBadCredentials
	}
	s.limiter.Succeed(keys...)
	now := s.now()
	if rehash {
		if h, err := HashPassword(password, s.params); err == nil {
			_, _ = s.db.W.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, h, u.ID)
		}
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, db.Millis(now), u.ID); err != nil {
		return "", nil, err
	}
	u.LastLoginAt = &now
	token, sess, err := s.createSession(ctx, u, remote, agent)
	if err != nil {
		return "", nil, err
	}
	s.journal.Post(journal.Event{Kind: journal.KindAuth, Severity: journal.Info, Actor: u.Username, Source: remote, Message: "logged in"})
	return token, sess, nil
}

func (s *Service) fail(keys []string, username, remote, reason string) {
	s.limiter.Fail(keys...)
	s.journal.Post(journal.Event{
		Kind: journal.KindAuth, Severity: journal.Warning, Actor: username, Source: remote,
		Message: "login failed", Data: map[string]any{"reason": reason},
	})
}

func (s *Service) createSession(ctx context.Context, u User, remote, agent string) (string, *Session, error) {
	token, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	csrf, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	now := s.now()
	h := sha256.Sum256([]byte(token))
	sess := &Session{User: u, CSRF: csrf, ExpiresAt: now.Add(s.cfg.SessionMax.D()), tokenHash: h[:]}
	if len(agent) > 200 {
		agent = agent[:200]
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, csrf, created_at, last_seen_at, expires_at, remote_addr, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, h[:], u.ID, csrf, db.Millis(now), db.Millis(now), db.Millis(sess.ExpiresAt), remote, agent)
	if err != nil {
		return "", nil, err
	}
	return token, sess, nil
}

// Authenticate returns the session of a token, extending its idle timer.
func (s *Service) Authenticate(ctx context.Context, token string) (*Session, error) {
	if token == "" || len(token) > 100 {
		return nil, ErrNoSession
	}
	h := sha256.Sum256([]byte(token))
	var csrf string
	var lastSeen, expires int64
	u, err := scanUser(s.db.R.QueryRowContext(ctx, `SELECT u.`+strings.ReplaceAll(userColumns, ", ", ", u.")+`, s.csrf, s.last_seen_at, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, h[:]), &csrf, &lastSeen, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if u.Disabled || now.UnixMilli() >= expires || now.Sub(db.FromMillis(lastSeen)) > s.cfg.SessionIdle.D() {
		_, _ = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, h[:])
		return nil, ErrNoSession
	}
	// Refresh the idle timer at most every 30 s to spare the disk.
	if now.Sub(db.FromMillis(lastSeen)) > 30*time.Second {
		_, _ = s.db.W.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, db.Millis(now), h[:])
	}
	return &Session{User: u, CSRF: csrf, ExpiresAt: db.FromMillis(expires), tokenHash: h[:]}, nil
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, sess *Session) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, sess.tokenHash)
	if err == nil {
		s.journal.Post(journal.Event{Kind: journal.KindAuth, Severity: journal.Info, Actor: sess.User.Username, Message: "logged out"})
	}
	return err
}

// ChangePassword changes the caller's own password and ends their other
// sessions.
func (s *Service) ChangePassword(ctx context.Context, sess *Session, current, next string) error {
	var hash string
	if err := s.db.R.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, sess.User.ID).Scan(&hash); err != nil {
		return err
	}
	ok, _, err := VerifyPassword(hash, current, s.params)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBadCredentials
	}
	if err := CheckPassword(next, sess.User.Username); err != nil {
		return err
	}
	if err := s.setPassword(ctx, sess.User.ID, next, false); err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, sess.User.ID, sess.tokenHash)
	s.journal.Post(journal.Event{Kind: journal.KindAuth, Severity: journal.Info, Actor: sess.User.Username, Message: "changed own password"})
	return err
}

func (s *Service) setPassword(ctx context.Context, id int64, pw string, mustChange bool) error {
	h, err := HashPassword(pw, s.params)
	if err != nil {
		return err
	}
	res, err := s.db.W.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = ?, updated_at = ? WHERE id = ?`,
		h, mustChange, db.Millis(s.now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// NewUser holds the fields of a user to create.
type NewUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	Role        Role   `json:"role"`
	Password    string `json:"password"`
	// MustChangePassword asks the user to choose a new password at the
	// first login. Defaults to true for accounts created by an admin.
	MustChangePassword *bool `json:"mustChangePassword"`
}

// CreateUser adds a user. actor is who does it, for the journal.
func (s *Service) CreateUser(ctx context.Context, n NewUser, actor string) (User, error) {
	n.Username = strings.TrimSpace(n.Username)
	if !model.ValidID(strings.ToLower(n.Username)) || len(n.Username) < 2 {
		return User{}, errors.New("a user name has 2-64 characters from a-z, 0-9, '-' and '_'")
	}
	if _, err := ParseRole(string(n.Role)); err != nil {
		return User{}, err
	}
	if err := CheckPassword(n.Password, n.Username); err != nil {
		return User{}, err
	}
	h, err := HashPassword(n.Password, s.params)
	if err != nil {
		return User{}, err
	}
	must := n.MustChangePassword == nil || *n.MustChangePassword
	now := db.Millis(s.now())
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO users (username, display_name, email, role, password_hash, must_change_password, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n.Username, n.DisplayName, n.Email, string(n.Role), h, must, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, ErrExists
		}
		return User{}, err
	}
	id, _ := res.LastInsertId()
	s.journal.Post(journal.Event{Kind: journal.KindAuth, Severity: journal.Info, Actor: actor, Source: n.Username,
		Message: "user created", Data: map[string]any{"role": n.Role}})
	return s.User(ctx, id)
}

// User returns a user by id.
func (s *Service) User(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// Users lists every user by name.
func (s *Service) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserUpdate holds the fields to change; nil fields stay.
type UserUpdate struct {
	DisplayName *string `json:"displayName"`
	Email       *string `json:"email"`
	Role        *Role   `json:"role"`
	Disabled    *bool   `json:"disabled"`
	// Password resets the password; the user must change it at the next
	// login.
	Password *string `json:"password"`
}

// UpdateUser changes a user.
func (s *Service) UpdateUser(ctx context.Context, id int64, up UserUpdate, actor string) (User, error) {
	u, err := s.User(ctx, id)
	if err != nil {
		return User{}, err
	}
	if up.Role != nil {
		if _, err := ParseRole(string(*up.Role)); err != nil {
			return User{}, err
		}
	}
	demotes := (up.Role != nil && *up.Role != RoleAdmin) || (up.Disabled != nil && *up.Disabled)
	if u.Role == RoleAdmin && !u.Disabled && demotes {
		if err := s.keepAnAdmin(ctx, id); err != nil {
			return User{}, err
		}
	}
	if up.Password != nil {
		if err := CheckPassword(*up.Password, u.Username); err != nil {
			return User{}, err
		}
		if err := s.setPassword(ctx, id, *up.Password, true); err != nil {
			return User{}, err
		}
		_, _ = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	}
	set := func(v *string, dst *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(up.DisplayName, &u.DisplayName)
	set(up.Email, &u.Email)
	if up.Role != nil {
		u.Role = *up.Role
	}
	if up.Disabled != nil {
		u.Disabled = *up.Disabled
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE users SET display_name = ?, email = ?, role = ?, disabled = ?, updated_at = ? WHERE id = ?`,
		u.DisplayName, u.Email, string(u.Role), u.Disabled, db.Millis(s.now()), id); err != nil {
		return User{}, err
	}
	if u.Disabled {
		_, _ = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	}
	s.journal.Post(journal.Event{Kind: journal.KindAuth, Severity: journal.Info, Actor: actor, Source: u.Username, Message: "user changed",
		Data: map[string]any{"role": u.Role, "disabled": u.Disabled, "passwordReset": up.Password != nil}})
	return s.User(ctx, id)
}

// DeleteUser removes a user and their sessions.
func (s *Service) DeleteUser(ctx context.Context, id int64, actor string) error {
	u, err := s.User(ctx, id)
	if err != nil {
		return err
	}
	if u.Role == RoleAdmin && !u.Disabled {
		if err := s.keepAnAdmin(ctx, id); err != nil {
			return err
		}
	}
	if _, err := s.db.W.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	s.journal.Post(journal.Event{Kind: journal.KindAuth, Severity: journal.Info, Actor: actor, Source: u.Username, Message: "user deleted"})
	return nil
}

func (s *Service) keepAnAdmin(ctx context.Context, except int64) error {
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id <> ?`, except).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// Bootstrap creates the first administrator from the secrets file when the
// user table is empty. It reports whether any user exists afterwards.
func (s *Service) Bootstrap(ctx context.Context, b *config.BootstrapAdmin) (bool, error) {
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	if b == nil {
		return false, nil
	}
	must := true
	_, err := s.CreateUser(ctx, NewUser{Username: b.Username, Role: RoleAdmin, Password: b.Password, MustChangePassword: &must}, "bootstrap")
	return err == nil, err
}

// PruneSessions deletes expired sessions.
func (s *Service) PruneSessions(ctx context.Context) error {
	now := s.now()
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR last_seen_at <= ?`,
		db.Millis(now), db.Millis(now.Add(-s.cfg.SessionIdle.D())))
	return err
}

// SetPassword sets a password from the command line, without the old one.
func (s *Service) SetPassword(ctx context.Context, username, pw string) error {
	var id int64
	if err := s.db.R.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if err := CheckPassword(pw, username); err != nil {
		return err
	}
	if err := s.setPassword(ctx, id, pw, false); err != nil {
		return err
	}
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	return err
}
