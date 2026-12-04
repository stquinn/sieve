package services_test

import (
	"slices"
	"testing"

	"sieve/sieve/domain"
	"sieve/store"
)

// Each container's service tells its ContainerEvents of every write it makes, as the write is: a
// content write is saved, at the version it wrote, and updated too when it changed what the
// container is called or its facts; a .meta write, a create, a filing and a move are updated; a
// delete is deleted; a write that changes nothing is told nothing.
func TestContainerEvents_EachServiceTellsEachWrite(t *testing.T) {
	type write func(t *testing.T, r containersRig, uuid string)
	buffer := func(t *testing.T, r containersRig) string { return r.buffer(t, "Draft").UUID() }
	note := func(t *testing.T, r containersRig) string {
		t.Helper()
		filed, err := r.documents.File(r.buffer(t, "Draft"))
		if err != nil {
			t.Fatal(err)
		}
		return filed.UUID()
	}
	chat := func(exchanges ...domain.SieveBlock) func(t *testing.T, r containersRig) string {
		return func(t *testing.T, r containersRig) string {
			t.Helper()
			c, err := r.chats.Create("")
			if err != nil {
				t.Fatal(err)
			}
			if len(exchanges) > 0 {
				c.SetExchanges(exchanges)
				if _, err := r.chats.Save(c); err != nil {
					t.Fatal(err)
				}
			}
			return c.UUID()
		}
	}
	notebook := func(t *testing.T, r containersRig) string {
		t.Helper()
		nb, err := r.notebooks.Create(notebookFacts("Ideas", "companion", nil))
		if err != nil {
			t.Fatal(err)
		}
		return nb.UUID()
	}
	document := func(t *testing.T, r containersRig, uuid string) domain.Document {
		t.Helper()
		doc, err := r.documents.LoadByUUID(uuid)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	asked := func(t *testing.T, r containersRig, uuid string) {
		t.Helper()
		c, err := r.chats.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		c.SetExchanges(append(c.Exchanges(), askedChat("And a turn?")))
		if _, err := r.chats.Save(c); err != nil {
			t.Fatal(err)
		}
	}
	update := func(edit func(*domain.Notebook)) write {
		return func(t *testing.T, r containersRig, uuid string) {
			t.Helper()
			if _, err := r.notebooks.Update(uuid, edit); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		made  func(t *testing.T, r containersRig) string
		write write
		want  []string
	}{
		{"a document created", nil, func(t *testing.T, r containersRig, _ string) {
			if _, err := r.documents.New(); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated created"}},
		{"a document's content saved", buffer, func(t *testing.T, r containersRig, uuid string) {
			doc := document(t, r, uuid)
			doc.SetBody([]byte("kitchen units"))
			if _, err := r.documents.Save(doc); err != nil {
				t.Fatal(err)
			}
		}, []string{"saved buffer"}},
		{"a document saved unchanged", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Save(document(t, r, uuid)); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a document's intent set", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.SetUserIntent(document(t, r, uuid), "keep"); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a buffer renamed", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Rename(document(t, r, uuid), "Plans"); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a note renamed", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Rename(document(t, r, uuid), "Plans"); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a buffer filed", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.File(document(t, r, uuid)); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a note moved", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Move(document(t, r, uuid), "Projects"); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a document deleted", buffer, func(t *testing.T, r containersRig, uuid string) {
			if err := r.documents.Delete(document(t, r, uuid)); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted buffer"}},
		{"a folder deleted with a note in it", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Move(document(t, r, uuid), "Doomed"); err != nil {
				t.Fatal(err)
			}
			r.heard.take()
			if _, err := r.documents.DeleteFolder("Doomed"); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted note"}},
		{"a folder made", nil, func(t *testing.T, r containersRig, _ string) {
			if err := r.documents.NewFolder("Work"); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a chat created", nil, func(t *testing.T, r containersRig, _ string) { chat()(t, r) }, []string{"updated created"}},
		{"a chat asked first", chat(), asked, []string{"saved chat", "updated"}},
		{"a chat asked again", chat(askedChat("What is a chat?")), asked, []string{"saved chat"}},
		{"a chat saved unchanged", chat(askedChat("What is a chat?")), func(t *testing.T, r containersRig, uuid string) {
			c, err := r.chats.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.chats.Save(c); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a chat renamed", chat(), func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.chats.Rename(uuid, "Mine"); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a chat described", chat(askedChat("What is a chat?")), func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.chats.Describe(uuid, domain.NoteMetadata{Title: "Chats", Summary: "On chats."}, 1); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a chat deleted", chat(), func(t *testing.T, r containersRig, uuid string) {
			c, err := r.chats.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.chats.Delete(c); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted chat"}},
		{"a notebook created", nil, func(t *testing.T, r containersRig, _ string) { notebook(t, r) }, []string{"updated created"}},
		{"a page synced in", notebook, update(func(nb *domain.Notebook) { nb.Rebuild([]domain.SieveBlock{notebookPage("fixed")}) }),
			[]string{"saved digital-note", "updated"}},
		{"a notebook's facts alone", notebook, update(func(nb *domain.Notebook) { nb.SetSyncedSeq(5) }), []string{"updated"}},
		{"a notebook update that changes nothing", notebook, update(func(*domain.Notebook) {}), nil},
		{"a notebook saved unchanged", notebook, func(t *testing.T, r containersRig, uuid string) {
			nb, err := r.notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.notebooks.Save(nb); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a notebook renamed", notebook, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.notebooks.Rename(uuid, "Kitchen"); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a notebook described", notebook, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.notebooks.Describe(uuid, domain.NoteMetadata{Title: "Kitchen"}, 3); err != nil {
				t.Fatal(err)
			}
		}, []string{"updated"}},
		{"a notebook deleted", notebook, func(t *testing.T, r containersRig, uuid string) {
			nb, err := r.notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.notebooks.Delete(nb); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted " + domain.NotebookKind}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newContainersRig(t)
			uuid := ""
			if tc.made != nil {
				uuid = tc.made(t, r)
			}
			r.heard.take()
			tc.write(t, r, uuid)
			if got := r.heard.take(); !slices.Equal(got, tc.want) {
				t.Errorf("heard %q, want %q", got, tc.want)
			}
		})
	}
}

// A save is told at the version it wrote, the one the store now holds.
func TestContainerEvents_ASaveIsToldAtTheVersionItWrote(t *testing.T) {
	r := newContainersRig(t)
	doc := r.buffer(t, "Draft")
	doc.SetBody([]byte("kitchen units"))
	saved, err := r.documents.Save(doc)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.heard.versions; len(got) != 1 || got[0] != saved.Meta().Version() || got[0] == 0 {
		t.Errorf("told versions %v, want the one written, %d", got, saved.Meta().Version())
	}
}

// What the store read off the disk is told as each container's service tells its own writes:
// content as saved at the version stored, .meta or a move as updated, a container the store did
// not hold as updated and created, one gone as deleted by the kind it was. A folder's change, an
// asset's and one naming no container are told nothing.
func TestContainers_ChangedTellsWhatADiskChangeIs(t *testing.T) {
	r := newContainersRig(t)
	doc := r.buffer(t, "Draft")
	chat, err := r.chats.Create("")
	if err != nil {
		t.Fatal(err)
	}
	gone, err := r.st.LoadByUUID(chat.UUID())
	if err != nil {
		t.Fatal(err)
	}
	r.heard.take()
	r.containers.Changed([]store.Change{
		{UUID: doc.UUID(), Part: store.ChangedContent},
		{UUID: doc.UUID(), Part: store.ChangedMeta},
		{UUID: chat.UUID(), Part: store.ChangedCreated},
		{UUID: chat.UUID(), Part: store.ChangedRemoved, Was: gone.(store.MetaStorable)},
		{UUID: doc.UUID(), Part: store.ChangedAsset},
		{Part: store.ChangedFolder},
		{UUID: missingUUID, Part: store.ChangedMeta},
	})
	want := []string{"saved buffer", "updated", "updated created", "deleted chat"}
	if got := r.heard.take(); !slices.Equal(got, want) {
		t.Errorf("heard %q, want %q", got, want)
	}
	if got := r.heard.versions; len(got) != 1 || got[0] != doc.Meta().Version() {
		t.Errorf("told versions %v, want the stored %d", got, doc.Meta().Version())
	}
}
