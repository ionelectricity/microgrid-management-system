package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
)

var fast = Params{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1}

func service(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "u.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.Auth{SessionIdle: config.Duration(30 * time.Minute), SessionMax: config.Duration(12 * time.Hour),
		Argon2:     config.Argon2{MemoryKiB: fast.MemoryKiB, Iterations: fast.Iterations, Parallelism: fast.Parallelism},
		LoginLimit: config.LoginLimit{MaxFailures: 3, Window: config.Duration(time.Minute), Lockout: config.Duration(time.Minute), MaxLockout: config.Duration(10 * time.Minute)}}
	s, err := NewService(d, cfg, journal.New(d, log), log)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.limiter.now = s.now
	return s, &now
}

func TestPasswordHashes(t *testing.T) {
	h, err := HashPassword("correct horse battery staple", fast)
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("hash %q %v", h, err)
	}
	ok, rehash, err := VerifyPassword(h, "correct horse battery staple", fast)
	if !ok || rehash || err != nil {
		t.Fatal("the right password must verify")
	}
	if ok, _, _ := VerifyPassword(h, "wrong", fast); ok {
		t.Fatal("a wrong password must not verify")
	}
	if _, rehash, _ := VerifyPassword(h, "correct horse battery staple", Params{MemoryKiB: 19456, Iterations: 2, Parallelism: 1}); !rehash {
		t.Fatal("other parameters must ask for a rehash")
	}
	if CheckPassword("short", "x") == nil || CheckPassword("operatorname", "OperatorName") == nil || CheckPassword("long enough passphrase", "x") != nil {
		t.Fatal("password policy")
	}
}

func TestRoles(t *testing.T) {
	if !RoleAdmin.AtLeast(RoleOperator) || RoleViewer.AtLeast(RoleOperator) || !RoleMaintenance.AtLeast(RoleMaintenance) || Role("x").AtLeast(RoleViewer) {
		t.Fatal("role order")
	}
}

func TestLoginSessionsAndThrottling(t *testing.T) {
	s, now := service(t)
	ctx := context.Background()
	ok, err := s.Bootstrap(ctx, &config.BootstrapAdmin{Username: "admin", Password: "first admin password"})
	if err != nil || !ok {
		t.Fatal(err)
	}
	token, sess, err := s.Login(ctx, "ADMIN", "first admin password", "10.0.0.5", "test")
	if err != nil || sess.User.Role != RoleAdmin || !sess.User.MustChangePassword || len(sess.CSRF) < 40 {
		t.Fatalf("login: %+v %v", sess, err)
	}
	got, err := s.Authenticate(ctx, token)
	if err != nil || got.CSRF != sess.CSRF {
		t.Fatalf("authenticate: %v", err)
	}
	// Idle timeout.
	*now = now.Add(31 * time.Minute)
	if _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("an idle session must expire, got %v", err)
	}

	// Three failures lock the user name and the address.
	for i := 0; i < 3; i++ {
		if _, _, err := s.Login(ctx, "admin", "nope", "10.0.0.9", ""); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	var th *ThrottledError
	if _, _, err := s.Login(ctx, "admin", "first admin password", "10.0.0.9", ""); !errors.As(err, &th) {
		t.Fatalf("want throttling, got %v", err)
	}
	*now = now.Add(61 * time.Second)
	if _, _, err := s.Login(ctx, "admin", "first admin password", "10.0.0.9", ""); err != nil {
		t.Fatalf("after the lockout: %v", err)
	}
	if _, _, err := s.Login(ctx, "ghost", "whatever password", "10.0.0.7", ""); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("unknown users read as bad credentials: %v", err)
	}
}

func TestUserManagementKeepsAnAdmin(t *testing.T) {
	s, _ := service(t)
	ctx := context.Background()
	admin, err := s.CreateUser(ctx, NewUser{Username: "boss", Role: RoleAdmin, Password: "a long admin password"}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, NewUser{Username: "Boss", Role: RoleViewer, Password: "another long password"}, "t"); !errors.Is(err, ErrExists) {
		t.Fatalf("user names are case-insensitive: %v", err)
	}
	viewer := RoleViewer
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Role: &viewer}, "t"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("the last admin cannot be demoted: %v", err)
	}
	if err := s.DeleteUser(ctx, admin.ID, "t"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("the last admin cannot be deleted: %v", err)
	}
	op, err := s.CreateUser(ctx, NewUser{Username: "op1", Role: RoleOperator, Password: "operator password 1"}, "boss")
	if err != nil || !op.MustChangePassword {
		t.Fatalf("admin-created users must change their password: %+v %v", op, err)
	}
	token, sess, err := s.Login(ctx, "op1", "operator password 1", "1.2.3.4", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, sess, "operator password 1", "a brand new password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, token); err != nil {
		t.Fatal("the session that changed the password stays valid")
	}
	disabled := true
	if _, err := s.UpdateUser(ctx, op.ID, UserUpdate{Disabled: &disabled}, "boss"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatal("disabling a user ends their sessions")
	}
}
