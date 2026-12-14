package services_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// containersRig is every service that owns a kind of container, and Containers
// over them, sharing one temporary store; heard is what all of them tell.
type containersRig struct {
	st         *filestore.FileStore
	documents  *services.DocumentService
	chats      *services.ChatService
	notebooks  *services.NotebookService
	containers *services.Containers
	heard      *heardEvents
}

func newContainersRig(t *testing.T) containersRig {
	t.Helper()
	return containersRigOver(t, newTestStore(t))
}

// containersRigOver is the rig over st, the real formats behind each service.
func containersRigOver(t *testing.T, st *filestore.FileStore) containersRig {
	t.Helper()
	documents, err := services.NewDocumentService(st, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	r := containersRig{st: st, documents: documents, chats: chatsOver(t, st), notebooks: notebooksOver(t, st), heard: &heardEvents{}}
	r.containers = services.NewContainers(st, r.documents, r.chats, r.notebooks)
	r.documents.SetEvents(r.heard)
	r.chats.SetEvents(r.heard)
	r.notebooks.SetEvents(r.heard)
	r.containers.SetEvents(r.heard)
	return r
}

// buffer is a new buffer called name.
func (r containersRig) buffer(t *testing.T, name string) domain.Document {
	t.Helper()
	doc, err := r.documents.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if doc, err = r.documents.Rename(doc.UUID(), name); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	return doc
}

// Each kind of container a uuid can name is loaded through the service that
// owns it, with its .meta, a notebook's migrated as it is read; a uuid naming nothing, or a storable no container service owns, is
// domain.ErrNotContainer; and a chat or a notebook whose body will not parse is
// another error.
func TestContainers_Load(t *testing.T) {
	r := newContainersRig(t)
	buffer := r.buffer(t, "Groceries")
	note, err := r.documents.File(r.buffer(t, "Recipes").UUID())
	if err != nil {
		t.Fatalf("File: %v", err)
	}
	chat, err := r.chats.Create("Planning")
	if err != nil {
		t.Fatalf("Create chat: %v", err)
	}
	nb, err := r.notebooks.Create(notebookFacts("Ideas", "", nil))
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	legacy := legacyNotebook(t, r.st, "named-page", nil)
	for _, tc := range []struct {
		uuid string
		kind domain.ContainerKind
		name string
	}{
		{buffer.UUID(), domain.KindBuffer, "Groceries"},
		{note.UUID(), domain.KindNote, "Recipes"},
		{chat.UUID(), domain.ChatKind, "Planning"},
		{nb.UUID(), domain.NotebookKind, "Ideas"},
		{legacy, domain.NotebookKind, "Ideas"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			c, err := r.containers.Load(tc.uuid)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.UUID() != tc.uuid || c.Kind() != tc.kind || c.Name() != tc.name {
				t.Errorf("loaded %s, a %s called %q; want %s, a %s called %q", c.UUID(), c.Kind(), c.Name(), tc.uuid, tc.kind, tc.name)
			}
			if c.Meta().All()["uuid"] != tc.uuid {
				t.Errorf("meta %v", c.Meta().All())
			}
		})
	}

	if err := r.st.PrepareCategory(domain.Blocks); err != nil {
		t.Fatal(err)
	}
	other, err := r.st.CreateTyped(domain.Blocks, ident.New(), store.TypeBlock, map[string]string{store.MetaKeyKind: "test-sticky"}, []byte("kind: test-sticky\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, uuid := range map[string]string{"nothing": missingUUID, "a block of another kind": other.Key()} {
		if _, err := r.containers.Load(uuid); !errors.Is(err, domain.ErrNotContainer) {
			t.Errorf("%s: err = %v, want ErrNotContainer", name, err)
		}
	}

	for _, broken := range []struct{ uuid, file, body string }{
		{chat.UUID(), chat.UUID() + ".chat", "kind: block\n"},
		{nb.UUID(), nb.UUID() + ".notebook", "a: [unclosed\n"},
	} {
		dir, _ := r.st.DocDirByUUID(broken.uuid)
		if err := os.WriteFile(filepath.Join(dir, broken.file), []byte(broken.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reopened := containersRigOver(t, reopenedStore(t, r.st))
	for name, uuid := range map[string]string{"a chat": chat.UUID(), "a notebook": nb.UUID()} {
		if _, err := reopened.containers.Load(uuid); err == nil || errors.Is(err, domain.ErrNotContainer) {
			t.Errorf("%s whose body will not parse: err = %v, want a parse error and not ErrNotContainer", name, err)
		}
	}
}

// Each kind of container is renamed and deleted through the service that owns
// it, which says what a blank name is to it and tells each write; a uuid naming
// no container is domain.ErrNotContainer for either verb, and nothing is told.
func TestContainers_RenameAndDeleteEachKind(t *testing.T) {
	for _, tc := range []struct {
		kind  domain.ContainerKind
		make  func(t *testing.T, r containersRig) string
		blank error
	}{
		{domain.KindBuffer, func(t *testing.T, r containersRig) string { return r.buffer(t, "Draft").UUID() }, services.ErrBlankDocumentName},
		{domain.KindNote, func(t *testing.T, r containersRig) string {
			note, err := r.documents.File(r.buffer(t, "Recipes").UUID())
			if err != nil {
				t.Fatal(err)
			}
			return note.UUID()
		}, services.ErrBlankDocumentName},
		{domain.ChatKind, func(t *testing.T, r containersRig) string {
			chat, err := r.chats.Create("Planning")
			if err != nil {
				t.Fatal(err)
			}
			return chat.UUID()
		}, nil},
		{domain.NotebookKind, func(t *testing.T, r containersRig) string {
			nb, err := r.notebooks.Create(notebookFacts("Ideas", "", nil))
			if err != nil {
				t.Fatal(err)
			}
			return nb.UUID()
		}, nil},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r := newContainersRig(t)
			uuid := tc.make(t, r)
			r.heard.take()
			renamed, err := r.containers.Rename(uuid, "  Kitchen  ")
			if err != nil {
				t.Fatalf("Rename: %v", err)
			}
			if renamed.UUID() != uuid || renamed.Kind() != tc.kind || renamed.Name() != "Kitchen" {
				t.Errorf("renamed to %s, a %s called %q", renamed.UUID(), renamed.Kind(), renamed.Name())
			}
			if _, err := r.containers.Rename(uuid, " "); !errors.Is(err, tc.blank) || (tc.blank == nil && err != nil) {
				t.Errorf("renamed blank: %v, want %v", err, tc.blank)
			}
			if err := r.containers.Delete(uuid); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if _, err := r.containers.Load(uuid); !errors.Is(err, domain.ErrNotContainer) {
				t.Errorf("Load after Delete: %v, want ErrNotContainer", err)
			}
			wantHeard := []string{"meta", "meta", "deleted " + string(tc.kind)}
			if tc.blank != nil {
				wantHeard = []string{"meta", "deleted " + string(tc.kind)}
			}
			if heard := r.heard.take(); !slices.Equal(heard, wantHeard) {
				t.Errorf("heard %v, want %v", heard, wantHeard)
			}
		})
	}

	r := newContainersRig(t)
	if _, err := r.containers.Rename(missingUUID, "x"); !errors.Is(err, domain.ErrNotContainer) {
		t.Errorf("Rename of nothing: %v, want ErrNotContainer", err)
	}
	if err := r.containers.Delete(missingUUID); !errors.Is(err, domain.ErrNotContainer) {
		t.Errorf("Delete of nothing: %v, want ErrNotContainer", err)
	}
	if heard := r.heard.take(); len(heard) != 0 {
		t.Errorf("heard %v of nothing", heard)
	}
}

// Every tab that shows a stored container follows it as stored now: its kind and
// name, and a document's filed status and the intent the user declared for it.
// A tab whose container does not load, a prompt's and a node's keep what they
// had; and the tabs handed in are not mutated.
func TestContainers_RefreshTabs(t *testing.T) {
	r := newContainersRig(t)

	filed := r.buffer(t, "Untitled 1")
	filed, err := r.documents.SetUserIntent(filed.UUID(), "keep")
	if err != nil {
		t.Fatalf("SetUserIntent: %v", err)
	}
	if filed, err = r.documents.File(filed.UUID()); err != nil {
		t.Fatalf("File: %v", err)
	}
	if _, err := r.documents.Rename(filed.UUID(), "Recipes"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	undecided := r.buffer(t, "Draft")

	chat, err := r.chats.Create("")
	if err != nil {
		t.Fatalf("Create chat: %v", err)
	}
	chat.SetExchanges([]domain.SieveBlock{askedChat("What next?")})
	if _, err := r.chats.Save(chat); err != nil {
		t.Fatalf("Save chat: %v", err)
	}

	nb, err := r.notebooks.Create(notebookFacts("Ideas", "", nil))
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	if _, err := r.notebooks.Rename(nb.UUID(), "Kitchen"); err != nil {
		t.Fatalf("Rename notebook: %v", err)
	}

	for _, tc := range []struct {
		name string
		tab  domain.Tab
		want domain.Tab
	}{
		{
			name: "a buffer filed and renamed since its tab was saved",
			tab:  domain.Tab{ID: filed.UUID(), Kind: string(domain.KindBuffer), Status: "unfiled", DisplayName: "Untitled 1", Scroll: 40},
			want: domain.Tab{ID: filed.UUID(), Kind: string(domain.KindNote), Status: "filed", DisplayName: "Recipes", UserIntent: "keep", Scroll: 40},
		},
		{
			name: "a buffer whose intent was cleared",
			tab:  domain.Tab{ID: undecided.UUID(), Status: "unfiled", DisplayName: "Untitled 2", UserIntent: "trash"},
			want: domain.Tab{ID: undecided.UUID(), Kind: string(domain.KindBuffer), Status: "unfiled", DisplayName: "Draft"},
		},
		{
			name: "a chat called by its first question",
			tab:  domain.Tab{ID: chat.UUID(), Kind: string(domain.ChatKind), DisplayName: "Untitled chat"},
			want: domain.Tab{ID: chat.UUID(), Kind: string(domain.ChatKind), DisplayName: "What next?"},
		},
		{
			name: "a notebook renamed since its tab was saved",
			tab:  domain.Tab{ID: nb.UUID(), Kind: string(domain.NotebookKind), DisplayName: "Ideas"},
			want: domain.Tab{ID: nb.UUID(), Kind: string(domain.NotebookKind), DisplayName: "Kitchen"},
		},
		{
			name: "a container that is gone",
			tab:  domain.Tab{ID: missingUUID, Kind: string(domain.ChatKind), DisplayName: "Gone", Status: "unfiled"},
			want: domain.Tab{ID: missingUUID, Kind: string(domain.ChatKind), DisplayName: "Gone", Status: "unfiled"},
		},
		{
			name: "a node no store holds, under a document's uuid",
			tab:  domain.Tab{ID: undecided.UUID(), Kind: "live", DisplayName: "Live"},
			want: domain.Tab{ID: undecided.UUID(), Kind: "live", DisplayName: "Live"},
		},
		{
			name: "a prompt",
			tab:  domain.Tab{ID: "prompt:explain", Kind: string(domain.TabKindPrompt), DisplayName: "explain Prompt", Status: "filed"},
			want: domain.Tab{ID: "prompt:explain", Kind: string(domain.TabKindPrompt), DisplayName: "explain Prompt", Status: "filed"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := []domain.Tab{tc.tab}
			got := r.containers.RefreshTabs(in)
			if got[0] != tc.want {
				t.Errorf("refreshed to %+v, want %+v", got[0], tc.want)
			}
			if in[0] != tc.tab {
				t.Errorf("the tab handed in became %+v", in[0])
			}
		})
	}
}
