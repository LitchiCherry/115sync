package provider

import (
	"context"
	"time"
)

// ListingProgress describes the most recent page of a paginated listing.
type ListingProgress struct {
	Phase    string
	Page     int64
	LastName string
	Dirs *int
	Files *int
	Wait     *ListingWait
}

type ListingWait struct {
	Reason   string     `json:"reason"`
	Since    time.Time  `json:"since"`
	Deadline *time.Time `json:"deadline,omitempty"`
}

func ReportListingWait(ctx context.Context, reason string, deadline time.Time) {
	wait := &ListingWait{Reason: reason, Since: time.Now()}
	if !deadline.IsZero() {
		wait.Deadline = &deadline
	}
	ReportListingProgress(ctx, ListingProgress{Wait: wait})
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
