package auth

// store.go — everything the auth package reads or writes, behind one interface so the session
// rules are unit-tested with a fake. PGStore is the real one (sqlc queries in
// internal/db/queries/auth.sql).

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/db"
)

// ErrNotFound: the query RAN and matched no row. Every other store error is infrastructure.
var ErrNotFound = errors.New("auth: not found")

type SessionRecord struct {
	ID            int64
	UserID        uuid.UUID
	ExpiresAt     time.Time
	MinAccessIAT  time.Time
	LastInvokedAt time.Time
	UserActive    bool
}

type ValidSession struct {
	UserID        uuid.UUID
	Email         string
	DisplayName   string
	SessionID     int64
	LastInvokedAt time.Time
}

type Account struct {
	ID              uuid.UUID
	Email           string
	PasswordHash    string // "" = none set yet
	DisplayName     string
	IsActive        bool
	MustSetPassword bool
}

type CodeRecord struct {
	ID        int64
	Hash      string
	Attempts  int
	ExpiresAt time.Time
}

type LoginLog struct {
	Email     string
	UserID    *uuid.UUID
	Success   bool
	Reason    string
	IP        string
	UserAgent string
}

type Profile struct {
	DisplayName string `json:"displayName"`
	RiskLevel   string `json:"riskLevel"`
	Timezone    string `json:"timezone"`
}

type Store interface {
	// sessions
	CreateSession(ctx context.Context, userID uuid.UUID, now, expiresAt time.Time, ip, userAgent string) (int64, error)
	SessionForReissue(ctx context.Context, id int64, now time.Time) (SessionRecord, error)
	MarkReissued(ctx context.Context, id int64, now time.Time) (bool, error)
	ValidateSession(ctx context.Context, userID uuid.UUID, sessionID int64, now time.Time) (ValidSession, error)
	RevokeSession(ctx context.Context, id int64) error
	TouchSession(ctx context.Context, id int64, now time.Time) error
	DeleteSession(ctx context.Context, id int64, userID uuid.UUID) error
	RevokeUserSessions(ctx context.Context, userID uuid.UUID) error
	// accounts
	UserByEmail(ctx context.Context, email string) (Account, error)
	IsInvited(ctx context.Context, email string) (bool, error)
	// ClaimOrCreateUser creates the account (or claims a migrated one with no password) and its
	// profile in one transaction. ErrNotFound: the email already has a password.
	ClaimOrCreateUser(ctx context.Context, email, passwordHash, displayName string) (Account, error)
	SetPassword(ctx context.Context, userID uuid.UUID, passwordHash string) error
	TouchLastLogin(ctx context.Context, userID uuid.UUID, now time.Time) error
	LogLogin(ctx context.Context, l LoginLog) error
	Profile(ctx context.Context, userID uuid.UUID) (Profile, error)
	// one-time codes
	ReplaceCode(ctx context.Context, email, purpose, codeHash string, expiresAt time.Time) error
	LatestCode(ctx context.Context, email, purpose string, now time.Time) (CodeRecord, error)
	SpendCodeAttempt(ctx context.Context, id int64, maxAttempts int) (bool, error)
	ConsumeCode(ctx context.Context, id int64) (bool, error)
}

// PGStore implements Store on Postgres.
type PGStore struct {
	Pool *pgxpool.Pool
	Q    *db.Queries
}

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{Pool: pool, Q: db.New(pool)} }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (p *PGStore) CreateSession(ctx context.Context, userID uuid.UUID, now, expiresAt time.Time, ip, ua string) (int64, error) {
	return p.Q.AuthCreateSession(ctx, db.AuthCreateSessionParams{UserID: userID, Now: ts(now), ExpiresAt: ts(expiresAt), Ip: strp(ip), UserAgent: strp(ua)})
}

func (p *PGStore) SessionForReissue(ctx context.Context, id int64, now time.Time) (SessionRecord, error) {
	r, err := p.Q.AuthGetSessionForReissue(ctx, db.AuthGetSessionForReissueParams{ID: id, Now: ts(now)})
	if err != nil {
		return SessionRecord{}, notFound(err)
	}
	return SessionRecord{ID: r.ID, UserID: r.UserID, ExpiresAt: r.ExpiresAt.Time, MinAccessIAT: r.MinAccessIat.Time,
		LastInvokedAt: r.LastInvokedAt.Time, UserActive: r.IsActive}, nil
}

func (p *PGStore) MarkReissued(ctx context.Context, id int64, now time.Time) (bool, error) {
	n, err := p.Q.AuthMarkReissued(ctx, db.AuthMarkReissuedParams{ID: id, Now: ts(now)})
	return n == 1, err
}

func (p *PGStore) ValidateSession(ctx context.Context, userID uuid.UUID, sessionID int64, now time.Time) (ValidSession, error) {
	r, err := p.Q.AuthValidateSession(ctx, db.AuthValidateSessionParams{UserID: userID, SessionID: sessionID, Now: ts(now)})
	if err != nil {
		return ValidSession{}, notFound(err)
	}
	return ValidSession{UserID: r.UserID, Email: r.Email, DisplayName: deref(r.DisplayName), SessionID: r.SessionID, LastInvokedAt: r.LastInvokedAt.Time}, nil
}

func (p *PGStore) RevokeSession(ctx context.Context, id int64) error {
	return p.Q.AuthRevokeSession(ctx, id)
}

func (p *PGStore) TouchSession(ctx context.Context, id int64, now time.Time) error {
	return p.Q.AuthTouchSession(ctx, db.AuthTouchSessionParams{ID: id, Now: ts(now)})
}

func (p *PGStore) DeleteSession(ctx context.Context, id int64, userID uuid.UUID) error {
	return p.Q.AuthDeleteSession(ctx, db.AuthDeleteSessionParams{ID: id, UserID: userID})
}

func (p *PGStore) RevokeUserSessions(ctx context.Context, userID uuid.UUID) error {
	return p.Q.AuthRevokeUserSessions(ctx, userID)
}

func (p *PGStore) UserByEmail(ctx context.Context, email string) (Account, error) {
	r, err := p.Q.AuthGetUserByEmail(ctx, email)
	if err != nil {
		return Account{}, notFound(err)
	}
	return Account{ID: r.ID, Email: r.Email, PasswordHash: deref(r.PasswordHash), DisplayName: deref(r.DisplayName),
		IsActive: r.IsActive, MustSetPassword: r.MustSetPassword}, nil
}

func (p *PGStore) IsInvited(ctx context.Context, email string) (bool, error) {
	return p.Q.AuthIsInvited(ctx, email)
}

func (p *PGStore) ClaimOrCreateUser(ctx context.Context, email, hash, name string) (Account, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := p.Q.WithTx(tx)
	r, err := q.AuthClaimOrCreateUser(ctx, db.AuthClaimOrCreateUserParams{Email: email, PasswordHash: hash, DisplayName: name})
	if err != nil {
		return Account{}, notFound(err)
	}
	if err := q.AuthUpsertProfile(ctx, db.AuthUpsertProfileParams{UserID: r.ID, DisplayName: name}); err != nil {
		return Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return Account{ID: r.ID, Email: r.Email, DisplayName: deref(r.DisplayName), PasswordHash: hash, IsActive: true}, nil
}

func (p *PGStore) SetPassword(ctx context.Context, userID uuid.UUID, hash string) error {
	return p.Q.AuthSetPassword(ctx, db.AuthSetPasswordParams{ID: userID, PasswordHash: hash})
}

func (p *PGStore) TouchLastLogin(ctx context.Context, userID uuid.UUID, now time.Time) error {
	return p.Q.AuthTouchLastLogin(ctx, db.AuthTouchLastLoginParams{ID: userID, Now: ts(now)})
}

func (p *PGStore) LogLogin(ctx context.Context, l LoginLog) error {
	var uid pgtype.UUID
	if l.UserID != nil {
		uid = pgtype.UUID{Bytes: *l.UserID, Valid: true}
	}
	return p.Q.AuthInsertLoginLog(ctx, db.AuthInsertLoginLogParams{Email: l.Email, UserID: uid, Success: l.Success,
		Reason: strp(l.Reason), Ip: strp(l.IP), UserAgent: strp(l.UserAgent)})
}

func (p *PGStore) Profile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	r, err := p.Q.AuthGetProfile(ctx, userID)
	if err != nil {
		return Profile{}, notFound(err)
	}
	return Profile{DisplayName: deref(r.DisplayName), RiskLevel: r.RiskLevel, Timezone: r.Timezone}, nil
}

func (p *PGStore) ReplaceCode(ctx context.Context, email, purpose, hash string, expiresAt time.Time) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := p.Q.WithTx(tx)
	if err := q.AuthInvalidateCodes(ctx, db.AuthInvalidateCodesParams{Email: email, Purpose: purpose}); err != nil {
		return err
	}
	if err := q.AuthInsertCode(ctx, db.AuthInsertCodeParams{Email: email, Purpose: purpose, CodeHash: hash, ExpiresAt: ts(expiresAt)}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *PGStore) LatestCode(ctx context.Context, email, purpose string, now time.Time) (CodeRecord, error) {
	r, err := p.Q.AuthLatestCode(ctx, db.AuthLatestCodeParams{Email: email, Purpose: purpose, Now: ts(now)})
	if err != nil {
		return CodeRecord{}, notFound(err)
	}
	return CodeRecord{ID: r.ID, Hash: r.CodeHash, Attempts: int(r.Attempts), ExpiresAt: r.ExpiresAt.Time}, nil
}

func (p *PGStore) SpendCodeAttempt(ctx context.Context, id int64, maxAttempts int) (bool, error) {
	_, err := p.Q.AuthSpendCodeAttempt(ctx, db.AuthSpendCodeAttemptParams{ID: id, MaxAttempts: int32(maxAttempts)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (p *PGStore) ConsumeCode(ctx context.Context, id int64) (bool, error) {
	n, err := p.Q.AuthConsumeCode(ctx, id)
	return n == 1, err
}
