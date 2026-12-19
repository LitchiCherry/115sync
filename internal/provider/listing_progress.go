package provider

import "context"

// ListingProgress describes the most recent page of a paginated listing.
type ListingProgress struct {
	Phase    string
	Page     int64
	LastName string
}

type listingProgressKey struct{}

func WithListingProgress(ctx context.Context, report func(ListingProgress)) context.Context {
	return context.WithValue(ctx, listingProgressKey{}, report)
}

func ReportListingProgress(ctx context.Context, update ListingProgress) {
	if report, ok := ctx.Value(listingProgressKey{}).(func(ListingProgress)); ok {
		report(update)
	}
}
