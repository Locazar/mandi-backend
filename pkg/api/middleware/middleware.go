package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/token"
)

type Middleware interface {
	AuthenticateUser() gin.HandlerFunc
	AuthenticateAdmin() gin.HandlerFunc
	TrimSpaces() gin.HandlerFunc
}

type middleware struct {
	tokenService token.TokenService
	accountGate  AccountGate
}

// AccountGate says whether a token's account has been deleted. Access tokens
// are long-lived and not stored, so without this a deleted account's token
// keeps working until it expires.
type AccountGate interface {
	IsClosed(ctx context.Context, id string) (bool, error)
}

// Option configures the middleware.
type Option func(*middleware)

// WithAccountGate rejects tokens of deleted accounts.
func WithAccountGate(g AccountGate) Option {
	return func(m *middleware) { m.accountGate = g }
}

func NewMiddleware(tokenService token.TokenService, opts ...Option) Middleware {
	m := &middleware{
		tokenService: tokenService,
	}
	for _, o := range opts {
		o(m)
	}
	return m
}
