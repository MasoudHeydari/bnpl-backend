package objectstorage

// disabledReporter is implemented by stores that never persist objects.
type disabledReporter interface {
	Disabled() bool
}

// IsDisabled reports whether store is a disabled (noop) provider that
// fails closed on writes. Use it at construction time to reject wiring a
// disabled store where durable evidence is mandatory.
func IsDisabled(store Store) bool {
	reporter, ok := store.(disabledReporter)

	return ok && reporter.Disabled()
}
