package jwt

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/redantworks/antline/internal/domain"
)

type Maker struct {
	secret []byte
	expiry time.Duration
}

func New(secret, expiry string) (*Maker, error) {
	d, err := time.ParseDuration(expiry)
	if err != nil {
		d = 24 * time.Hour
	}
	if len(secret) < 16 {
		return nil, errors.New("JWT_SECRET is too short (min 16 characters)")
	}
	return &Maker{secret: []byte(secret), expiry: d}, nil
}

type claims struct {
	jwt.RegisteredClaims
	UserID uint `json:"user_id"`
}

func (m *Maker) Sign(userID uint) (string, error) {
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(m.expiry)),
		},
		UserID: userID,
	})
	return tok.SignedString(m.secret)
}

// MaxAgeSeconds keeps the httpOnly cookie lifetime in line with the JWT.
func (m *Maker) MaxAgeSeconds() int {
	return int(m.expiry.Seconds())
}

func (m *Maker) Verify(token string) (domain.AuthClaims, error) {
	var c claims
	t, err := jwt.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		return m.secret, nil
	})
	if err != nil || !t.Valid {
		return domain.AuthClaims{}, domain.ErrUnauthorized
	}
	return domain.AuthClaims{UserID: c.UserID}, nil
}
