package tracking

import "context"

type restoreKind int

const (
	restoreNone restoreKind = iota
	restoreForeground
	restoreBackground
)

type restoreKey struct{}

// WithRestore marks the history queries made with the context as part of restoring an entity's state, which the history
// provider limits to a few at a time, so that restoring many entities at startup does not crowd out the queries of a
// page that is waiting. Restores that gate live tracking use this.
func WithRestore(ctx context.Context) context.Context {
	return context.WithValue(ctx, restoreKey{}, restoreForeground)
}

// WithBackgroundRestore marks the queries as part of a restore that nothing is waiting for, such as one that fills in
// older totals after live tracking has started. The provider lets fewer of these run at once than foreground restores,
// and never so many that a foreground restore cannot get a turn.
func WithBackgroundRestore(ctx context.Context) context.Context {
	return context.WithValue(ctx, restoreKey{}, restoreBackground)
}

// IsRestore reports whether the context is marked as a restore of either kind.
func IsRestore(ctx context.Context) bool {
	return kindOf(ctx) != restoreNone
}

// IsBackgroundRestore reports whether the context is marked as a background restore.
func IsBackgroundRestore(ctx context.Context) bool {
	return kindOf(ctx) == restoreBackground
}

func kindOf(ctx context.Context) restoreKind {
	kind, _ := ctx.Value(restoreKey{}).(restoreKind)

	return kind
}
