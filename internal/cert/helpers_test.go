package cert

import (
	"path/filepath"
	"testing"

	"github.com/springeye/opentunnel-go/internal/store"
)

// newTestStore opens a store on a fresh database.
func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tunnels.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}
