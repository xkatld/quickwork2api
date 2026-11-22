package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAdminUsersAndSessions(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	init, err := st.AdminInitialized(ctx)
	if err != nil || init {
		t.Fatalf("expected uninitialized, got init=%v err=%v", init, err)
	}

	if _, err := st.CreateAdminUser(ctx, "admin", "short"); err == nil {
		t.Fatalf("expected short password error")
	}

	u, err := st.CreateAdminUser(ctx, "admin", "secret123")
	if err != nil {
		t.Fatalf("CreateAdminUser failed: %v", err)
	}
	if !strings.HasPrefix(u.PasswordHash, "pbkdf2_sha256$") {
		t.Fatalf("unexpected password hash format: %s", u.PasswordHash)
	}
	if strings.Contains(u.PasswordHash, "secret123") {
		t.Fatalf("password hash must not contain plaintext")
	}

	if _, err := st.CreateAdminUser(ctx, "admin2", "secret123"); !errors.Is(err, ErrAdminAlreadyExists) {
		t.Fatalf("expected ErrAdminAlreadyExists, got %v", err)
	}

	if _, err := st.AuthenticateAdmin(ctx, "admin", "wrongpass"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	authUser, err := st.AuthenticateAdmin(ctx, "ADMIN", "secret123")
	if err != nil || authUser.ID != u.ID {
		t.Fatalf("AuthenticateAdmin failed: %v", err)
	}

	token, sess, err := st.CreateAdminSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatalf("CreateAdminSession failed: %v", err)
	}
	if token == "" || sess.TokenHash == token {
		t.Fatalf("session token must not be stored in plaintext")
	}

	gotUser, _, err := st.ValidateAdminSession(ctx, token)
	if err != nil || gotUser.Username != "admin" {
		t.Fatalf("ValidateAdminSession failed: %v", err)
	}

	if err := st.UpdateAdminPassword(ctx, u.ID, "wrong", "newsecret123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on wrong old password, got %v", err)
	}
	if err := st.UpdateAdminPassword(ctx, u.ID, "secret123", "newsecret123"); err != nil {
		t.Fatalf("UpdateAdminPassword failed: %v", err)
	}
	if _, err := st.AuthenticateAdmin(ctx, "admin", "newsecret123"); err != nil {
		t.Fatalf("AuthenticateAdmin with new password failed: %v", err)
	}

	token2, _, err := st.CreateAdminSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatalf("CreateAdminSession second failed: %v", err)
	}
	if err := st.DeleteOtherAdminSessions(ctx, u.ID, token); err != nil {
		t.Fatalf("DeleteOtherAdminSessions failed: %v", err)
	}
	if _, _, err := st.ValidateAdminSession(ctx, token); err != nil {
		t.Fatalf("expected current session to remain valid, got %v", err)
	}
	if _, _, err := st.ValidateAdminSession(ctx, token2); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected ErrInvalidSession for other session, got %v", err)
	}

	if err := st.DeleteAdminSession(ctx, token); err != nil {
		t.Fatalf("DeleteAdminSession failed: %v", err)
	}
	if _, _, err := st.ValidateAdminSession(ctx, token); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected ErrInvalidSession after delete, got %v", err)
	}
}

func TestMaskKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"a", "***"},
		{"ab", "***"},
		{"abc", "ab..."},
		{"12345678", "12..."},
		{"123456789", "1234...89"},
		{"sk-static-1234567890", "sk-static-...7890"},
	}
	for _, tc := range cases {
		if got := MaskKey(tc.in); got != tc.want {
			t.Fatalf("MaskKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAPIKeysLifecycle(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	plain, k, err := st.CreateAPIKey(ctx, "dev-key")
	if err != nil {
		t.Fatalf("CreateAPIKey failed: %v", err)
	}
	if !strings.HasPrefix(plain, "sk-qw-") {
		t.Fatalf("expected sk-qw- prefix, got %s", plain)
	}
	if k.KeyHash == plain || strings.Contains(k.KeyPrefix, plain) {
		t.Fatalf("plaintext key must not be stored in DB fields")
	}

	ok, err := st.ValidateAndUseAPIKey(ctx, plain)
	if err != nil || !ok {
		t.Fatalf("ValidateAndUseAPIKey failed: ok=%v err=%v", ok, err)
	}

	keys, err := st.ListAPIKeys(ctx)
	if err != nil || len(keys) != 1 {
		t.Fatalf("ListAPIKeys failed: len=%d err=%v", len(keys), err)
	}
	if keys[0].UseCount != 1 || keys[0].LastUsedAt == 0 {
		t.Fatalf("expected use_count=1 and last_used_at>0, got %+v", keys[0])
	}

	toggled, err := st.ToggleAPIKey(ctx, k.ID)
	if err != nil || !toggled.Disabled {
		t.Fatalf("ToggleAPIKey failed: %+v err=%v", toggled, err)
	}

	ok, err = st.ValidateAndUseAPIKey(ctx, plain)
	if err != nil || ok {
		t.Fatalf("expected disabled key to be rejected, got ok=%v err=%v", ok, err)
	}

	total, enabled, err := st.CountAPIKeys(ctx)
	if err != nil || total != 1 || enabled != 0 {
		t.Fatalf("expected total=1 enabled=0, got total=%d enabled=%d err=%v", total, enabled, err)
	}

	deleted, err := st.DeleteAPIKey(ctx, k.ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteAPIKey failed: deleted=%v err=%v", deleted, err)
	}
}
