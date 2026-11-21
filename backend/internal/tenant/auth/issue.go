package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
)

// LinkHours is how long a set-password link works (docs/05 §10; the same as Previa's onboarding links).
const LinkHours = 72

// SecretLink is a new one-time set-password link: URL is shown once to the person who issued it, TokenHash is what
// user_secret_links stores.
type SecretLink struct {
	URL       string
	TokenHash []byte
}

// NewSecretLink makes a link for a user of the request's school: `<portal>/set-password#<tenant_id>.<token>` (the
// fragment never reaches the server or Nginx logs; the page posts it to PathSetPassword).
func NewSecretLink(ctx context.Context, p *Principal) (SecretLink, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return SecretLink{}, err
	}
	if len(d.Origins) == 0 {
		return SecretLink{}, errors.New("auth: no portal origin configured")
	}
	token, hash, err := newToken(p.TenantID)
	if err != nil {
		return SecretLink{}, err
	}
	return SecretLink{URL: d.Origins[0] + "/set-password#" + token, TokenHash: hash}, nil
}

// UnusablePasswordHash is the Argon2id hash of a random secret nobody is told: a portal user must have a
// password_hash, and can't sign in until their one-time link replaces it.
func UnusablePasswordHash(ctx context.Context) (string, error) {
	return hashPassword(ctx, rand.Text()+rand.Text())
}

// NewPIN is a random 6-digit crew PIN (shown once) and its Argon2id hash.
func NewPIN(ctx context.Context) (pin, hash string, err error) {
	pin, err = randomPIN()
	if err != nil {
		return "", "", err
	}
	if hash, err = hashPassword(ctx, pin); err != nil {
		return "", "", err
	}
	return pin, hash, nil
}

var pinSpace = big.NewInt(1_000_000)

func randomPIN() (string, error) {
	n, err := rand.Int(rand.Reader, pinSpace)
	if err != nil {
		return "", fmt.Errorf("auth: pin: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
