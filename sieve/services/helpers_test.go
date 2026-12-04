package services_test

import (
	"testing"

	"sieve/store/filestore"
)

// missingUUID names nothing in any store.
const missingUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a77"

// newTestStore is a store over a fresh temporary directory.
func newTestStore(t *testing.T) *filestore.FileStore {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return st
}

// reopenedStore is a fresh store at st's root, resolving everything from disk.
func reopenedStore(t *testing.T, st *filestore.FileStore) *filestore.FileStore {
	t.Helper()
	fresh, err := filestore.NewFileStore(st.Root(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return fresh
}

// refreshes records every uuid the change listener is told of.
type refreshes struct{ uuids []string }

func (r *refreshes) Refresh(uuid string) error {
	r.uuids = append(r.uuids, uuid)
	return nil
}
