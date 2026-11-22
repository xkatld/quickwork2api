package store

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	ErrAdminAlreadyExists = errors.New("admin user already initialized")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrInvalidSession     = errors.New("invalid or expired session")
)

const pbkdf2Iterations = 100000

type AdminUser struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

type AdminSession struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	TokenHash  string `json:"-"`
	ExpiresAt  int64  `json:"expires_at"`
	CreatedAt  int64  `json:"created_at"`
	LastSeenAt int64  `json:"last_seen_at"`
}

type APIKey struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	KeyHash    string `json:"-"`
	KeyPrefix  string `json:"key_prefix"`
	Disabled   bool   `json:"disabled"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	LastUsedAt int64  `json:"last_used_at"`
	UseCount   int64  `json:"use_count"`
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func MaskKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 2 {
		return "***"
	}
	if len(s) <= 8 {
		return s[:2] + "..."
	}
	if len(s) <= 14 {
		return s[:4] + "..." + s[len(s)-2:]
	}
	return s[:10] + "..." + s[len(s)-4:]
}

func (s *Store) AdminInitialized(ctx context.Context) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM admin_users`).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) CreateAdminUser(ctx context.Context, username, password string) (*AdminUser, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("username is required")
	}
	if len(password) < 8 {
		return nil, errors.New("password must be at least 8 characters")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM admin_users`).Scan(&count); err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, ErrAdminAlreadyExists
	}

	now := time.Now().Unix()
	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO admin_users (username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?) RETURNING id`,
		username, hash, now, now,
	).Scan(&id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &AdminUser{
		ID:           id,
		Username:     username,
		PasswordHash: hash,
		CreatedAt:    now,
		UpdatedAt:    now,
	}, nil
}

func (s *Store) AuthenticateAdmin(ctx context.Context, username, password string) (*AdminUser, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	var u AdminUser
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, created_at, updated_at FROM admin_users WHERE username = ?`,
		username,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	if !verifyPassword(password, u.PasswordHash) {
		return nil, ErrInvalidCredentials
	}
	return &u, nil
}

func (s *Store) UpdateAdminPassword(ctx context.Context, userID int64, oldPassword, newPassword string) error {
	if len(newPassword) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	var currentHash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM admin_users WHERE id = ?`, userID).Scan(&currentHash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidCredentials
	}
	if err != nil {
		return err
	}
	if !verifyPassword(oldPassword, currentHash) {
		return ErrInvalidCredentials
	}
	nextHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE admin_users SET password_hash = ?, updated_at = ? WHERE id = ?`,
		nextHash, time.Now().Unix(), userID,
	)
	return err
}

func (s *Store) CreateAdminSession(ctx context.Context, userID int64, ttl time.Duration) (string, *AdminSession, error) {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, err
	}
	plain := base64.RawURLEncoding.EncodeToString(buf)
	tokenHash := sha256Hex(plain)
	now := time.Now().Unix()
	expiresAt := now + int64(ttl.Seconds())

	_, _ = s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at <= ?`, now)

	var id int64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO admin_sessions (user_id, token_hash, expires_at, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?) RETURNING id`,
		userID, tokenHash, expiresAt, now, now,
	).Scan(&id)
	if err != nil {
		return "", nil, err
	}
	return plain, &AdminSession{
		ID:         id,
		UserID:     userID,
		TokenHash:  tokenHash,
		ExpiresAt:  expiresAt,
		CreatedAt:  now,
		LastSeenAt: now,
	}, nil
}

func (s *Store) ValidateAdminSession(ctx context.Context, plainToken string) (*AdminUser, *AdminSession, error) {
	plainToken = strings.TrimSpace(plainToken)
	if plainToken == "" {
		return nil, nil, ErrInvalidSession
	}
	tokenHash := sha256Hex(plainToken)
	now := time.Now().Unix()

	var u AdminUser
	var sess AdminSession
	err := s.db.QueryRowContext(ctx, `
SELECT u.id, u.username, u.password_hash, u.created_at, u.updated_at,
       s.id, s.user_id, s.token_hash, s.expires_at, s.created_at, s.last_seen_at
FROM admin_sessions s
JOIN admin_users u ON u.id = s.user_id
WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, now,
	).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt,
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.ExpiresAt, &sess.CreatedAt, &sess.LastSeenAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrInvalidSession
	}
	if err != nil {
		return nil, nil, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE admin_sessions SET last_seen_at = ? WHERE id = ?`, now, sess.ID)
	sess.LastSeenAt = now
	return &u, &sess, nil
}

func (s *Store) DeleteAdminSession(ctx context.Context, plainToken string) error {
	plainToken = strings.TrimSpace(plainToken)
	if plainToken == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash = ?`, sha256Hex(plainToken))
	return err
}

func (s *Store) DeleteOtherAdminSessions(ctx context.Context, userID int64, keepPlainToken string) error {
	keepPlainToken = strings.TrimSpace(keepPlainToken)
	if keepPlainToken == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE user_id = ?`, userID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE user_id = ? AND token_hash != ?`, userID, sha256Hex(keepPlainToken))
	return err
}

func scanAPIKey(row scanner) (*APIKey, error) {
	var k APIKey
	var disabled int
	err := row.Scan(
		&k.ID, &k.Name, &k.KeyHash, &k.KeyPrefix, &disabled,
		&k.CreatedAt, &k.UpdatedAt, &k.LastUsedAt, &k.UseCount,
	)
	if err != nil {
		return nil, err
	}
	k.Disabled = disabled != 0
	return &k, nil
}

func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, key_hash, key_prefix, disabled, created_at, updated_at, last_used_at, use_count
FROM api_keys ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]APIKey, 0)
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

func (s *Store) CreateAPIKey(ctx context.Context, name string) (string, *APIKey, error) {
	name = strings.TrimSpace(name)
	suffix, err := randomHex(24)
	if err != nil {
		return "", nil, err
	}
	plaintext := "sk-qw-" + suffix
	keyHash := sha256Hex(plaintext)
	prefix := MaskKey(plaintext)
	now := time.Now().Unix()

	var id int64
	err = s.db.QueryRowContext(ctx, `
INSERT INTO api_keys (name, key_hash, key_prefix, disabled, created_at, updated_at, last_used_at, use_count)
VALUES (?, ?, ?, 0, ?, ?, 0, 0) RETURNING id`,
		name, keyHash, prefix, now, now,
	).Scan(&id)
	if err != nil {
		return "", nil, err
	}
	return plaintext, &APIKey{
		ID:        id,
		Name:      name,
		KeyHash:   keyHash,
		KeyPrefix: prefix,
		Disabled:  false,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func (s *Store) ToggleAPIKey(ctx context.Context, id int64) (*APIKey, error) {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE api_keys SET disabled = 1 - disabled, updated_at = ? WHERE id = ?`,
		now, id,
	)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, sql.ErrNoRows
	}
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, key_hash, key_prefix, disabled, created_at, updated_at, last_used_at, use_count
FROM api_keys WHERE id = ?`, id)
	return scanAPIKey(row)
}

func (s *Store) DeleteAPIKey(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) CountAPIKeys(ctx context.Context) (total int, enabled int, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(SUM(CASE WHEN disabled = 0 THEN 1 ELSE 0 END), 0) FROM api_keys`,
	).Scan(&total, &enabled)
	return total, enabled, err
}

func (s *Store) ValidateAndUseAPIKey(ctx context.Context, plaintext string) (bool, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return false, nil
	}
	keyHash := sha256Hex(plaintext)
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE api_keys SET use_count = use_count + 1, last_used_at = ? WHERE key_hash = ? AND disabled = 0`,
		now, keyHash,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
