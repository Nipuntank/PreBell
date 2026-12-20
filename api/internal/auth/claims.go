package auth

// claims.go — the inner token:
// HS256 over SECRET_KEY, naming the user and the user_session row. newAccessClaims is the ONE
// place claims are built; sign-in and renewal both go through mint().

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const tokenTypeAccess = "access"

// TokenClaims is the JWT payload inside the JWE.
type TokenClaims struct {
	User      string `json:"user"`       // app_user.id
	SessionID int64  `json:"session_id"` // user_session.id
	TokenType string `json:"token_type"` // always "access"
	jwt.RegisteredClaims
}

func newAccessClaims(userID uuid.UUID, sessionID int64, now time.Time, ttl time.Duration) TokenClaims {
	return TokenClaims{
		User:      userID.String(),
		SessionID: sessionID,
		TokenType: tokenTypeAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
}

var errBadToken = errors.New("invalid token")

// mint signs and encrypts a token for an existing session row.
func (s *Service) mint(userID uuid.UUID, sessionID int64, now time.Time) (string, error) {
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, newAccessClaims(userID, sessionID, now, AccessTokenTTL)).
		SignedString(s.secret)
	if err != nil {
		return "", err
	}
	return encryptJWE(s.jweKey, signed)
}

// parsedToken is a token whose envelope and signature verified. expired reports that exp has
// passed — its ONLY fault (any other fault is an error), so it may be renewed.
type parsedToken struct {
	userID    uuid.UUID
	sessionID int64
	issuedAt  time.Time
	expired   bool
}

// parse decrypts the JWE, verifies the HS256 signature (only HMAC accepted: alg=none, RS256 and
// anything else are refused) and then checks the claims against the service clock. Claims are
// validated here rather than by jwt's validator so "only expired" is exact.
func (s *Service) parse(raw string) (*parsedToken, error) {
	inner, err := decryptJWE(s.jweKey, raw)
	if err != nil {
		return nil, errBadToken
	}
	var c TokenClaims
	tok, err := jwt.ParseWithClaims(inner, &c, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return s.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithoutClaimsValidation())
	if err != nil || tok == nil || !tok.Valid {
		return nil, errBadToken
	}
	if c.TokenType != tokenTypeAccess || c.SessionID <= 0 || c.IssuedAt == nil || c.NotBefore == nil || c.ExpiresAt == nil {
		return nil, errBadToken
	}
	uid, err := uuid.Parse(c.User)
	if err != nil {
		return nil, errBadToken
	}
	now := s.now()
	if c.NotBefore.After(now) || c.IssuedAt.After(now) {
		return nil, errBadToken // not yet valid
	}
	return &parsedToken{
		userID:    uid,
		sessionID: c.SessionID,
		issuedAt:  c.IssuedAt.Time,
		expired:   !now.Before(c.ExpiresAt.Time),
	}, nil
}
