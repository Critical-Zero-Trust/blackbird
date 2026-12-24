package browser

// ResolveExisting resolves links in the longest existing part of p and appends the
// rest, exactly as the strong-guard root selector does (resolveExisting, used by
// StrongGuardRootUsable; the marker guard's own resolution is a different, looser
// function). It exists so that a caller outside this package compares folders by the
// same resolution, with no second implementation. ok is false when a component exists
// but cannot be resolved, for example a dangling link.
func ResolveExisting(p string) (string, bool) { return resolveExisting(p) }
