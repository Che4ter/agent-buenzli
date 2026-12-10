package speccheck

import "testing"

// ResetResolversForTest empties the resolver registry for the test and restores it afterwards.
// (Exported so the external test package can use it; it is part of the test binary only.)
func ResetResolversForTest(t *testing.T) {
	t.Helper()
	resolversMu.Lock()
	saved := resolvers
	resolvers = map[string]registration{}
	resolversMu.Unlock()
	t.Cleanup(func() {
		resolversMu.Lock()
		resolvers = saved
		resolversMu.Unlock()
	})
}
