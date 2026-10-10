package notification

import "context"

type actionOriginKey struct{}

// WithActionOrigin is a routing hint, never an action URL. The provider adapter
// may use it only when it matches an explicitly configured frontend origin.
func WithActionOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, actionOriginKey{}, origin)
}

func ActionOrigin(ctx context.Context) string {
	origin, _ := ctx.Value(actionOriginKey{}).(string)
	return origin
}
