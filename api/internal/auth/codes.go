package auth

// codes.go — 6-digit email codes for sign-up and password reset: stored as an HMAC (never the
// code itself), 15 minutes, 5 attempts, one live code per (email, purpose).

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"prebell/api/internal/mailer"
)

const (
	purposeSignup = "signup"
	purposeReset  = "reset"
)

func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (s *Service) codeHash(purpose, email, code string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(purpose + "|" + email + "|" + code))
	return hex.EncodeToString(m.Sum(nil))
}

func validCodeFormat(c string) bool {
	if len(c) != 6 {
		return false
	}
	for _, r := range c {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// issueCode replaces any live code for (email, purpose) and mails the new one. The row is written
// before returning; the mail goes out in the background so the response time does not tell
// whether a mail was sent.
func (s *Service) issueCode(ctx context.Context, email, purpose string) error {
	code, err := newCode()
	if err != nil {
		return err
	}
	if err := s.store.ReplaceCode(ctx, email, purpose, s.codeHash(purpose, email, code), s.now().Add(CodeTTL)); err != nil {
		return err
	}
	msg := mailer.Message{To: email}
	switch purpose {
	case purposeSignup:
		msg.Subject = "Your PreBell sign-up code"
		msg.Text = fmt.Sprintf("Your PreBell sign-up code is %s\n\nIt expires in %d minutes. If you did not ask for it, ignore this email.\n", code, int(CodeTTL.Minutes()))
	default:
		msg.Subject = "Your PreBell password reset code"
		msg.Text = fmt.Sprintf("Your PreBell password reset code is %s\n\nIt expires in %d minutes. If you did not ask for it, ignore this email; your password is unchanged.\n", code, int(CodeTTL.Minutes()))
	}
	if s.mail == nil {
		return errors.New("auth: no mailer configured")
	}
	go func() {
		mctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := s.mail.Send(mctx, msg); err != nil {
			s.log.Error("auth: sending code email failed", "purpose", purpose, "err", err)
		}
	}()
	return nil
}

// verifyCode spends one attempt on the latest live code and consumes it on a match. ok=false
// covers wrong, expired, consumed and out-of-attempts alike; err is infrastructure.
func (s *Service) verifyCode(ctx context.Context, email, purpose, code string) (bool, error) {
	if !validCodeFormat(code) {
		return false, nil
	}
	rec, err := s.store.LatestCode(ctx, email, purpose, s.now())
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	spent, err := s.store.SpendCodeAttempt(ctx, rec.ID, CodeMaxAttempts)
	if err != nil || !spent {
		return false, err
	}
	if !hmac.Equal([]byte(s.codeHash(purpose, email, code)), []byte(rec.Hash)) {
		return false, nil
	}
	return s.store.ConsumeCode(ctx, rec.ID)
}
