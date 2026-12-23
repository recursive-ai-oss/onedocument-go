// Package slidecache hands what the layout of a presentation resolved on to the
// painting of the same pages, so that one render resolves it once.
package slidecache

import (
	"context"

	"recursiveai.org/go/onedocument/presentation"
)

type key struct{}

// entry ties a cache to its presentation: a context outlives one call, and a
// cache must not.
type entry struct {
	p *presentation.Presentation
	r *presentation.ResolveCache
}

// With returns a context that carries r for one pass over p.
func With(ctx context.Context, p *presentation.Presentation, r *presentation.ResolveCache) context.Context {
	return context.WithValue(ctx, key{}, entry{p, r})
}

// From returns the cache the context carries for p, or a new one.
func From(ctx context.Context, p *presentation.Presentation) *presentation.ResolveCache {
	if e, ok := ctx.Value(key{}).(entry); ok && e.p == p {
		return e.r
	}
	return &presentation.ResolveCache{}
}
