package provider

import "context"

// Life115Change is an invalidation hint, never a remote mutation.
// The life feed can omit copies, restores and third party uploads.
type Life115Change struct {
	ID, Parent string
	Kind       int
}
type Life115Source interface {
	CookieEventsEnabled() bool
	Life115(context.Context, string) (changes []Life115Change, next string, full bool, err error)
}

func Life115For(b Backend) Life115Source {
	if scoped, ok := b.(*rootScopedBackend); ok {
		b = scoped.inner
	}
	if src, ok := b.(Life115Source); ok && src.CookieEventsEnabled() {
		return src
	}
	return nil
}
