package provider

import (
	"context"
	"sync"
)

type fullListingKey struct{}

// WithFullListing scopes provider snapshots to one traversal, including its workers.
func WithFullListing(ctx context.Context) context.Context {
	return context.WithValue(ctx, fullListingKey{}, new(sync.Map))
}

func FullListing(ctx context.Context) *sync.Map {
	m, _ := ctx.Value(fullListingKey{}).(*sync.Map)
	return m
}
