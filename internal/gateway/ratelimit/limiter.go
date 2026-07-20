package ratelimit

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalidPolicy      = errors.New("invalid rate limit policy")
	ErrInvalidKey         = errors.New("invalid rate limit key")
	ErrLimiterUnavailable = errors.New("rate limiter is unavailable")
)

type FailureMode string

const (
	FailOpen   FailureMode = "open"
	FailClosed FailureMode = "closed"
)

// Policy describes one named traffic limit. Policies are configured by route
// class rather than embedded in business handlers.
type Policy struct {
	Name        string
	Limit       int
	Window      time.Duration
	FailureMode FailureMode
}

type Decision struct {
	Allowed   bool
	Limit     int
	Remaining int
	ResetAt   time.Time
}

// Limiter is implemented by a distributed Redis adapter in production.
// A Redis outage must fail according to the route's documented policy without
// corrupting business state.
type Limiter interface {
	Allow(ctx context.Context, key string, policy Policy) (Decision, error)
}
