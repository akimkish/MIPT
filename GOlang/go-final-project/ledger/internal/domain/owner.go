package domain

import "context"

type ownerKey struct{}

func WithOwner(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ownerKey{}, id)
}
func Owner(ctx context.Context) string { id, _ := ctx.Value(ownerKey{}).(string); return id }
