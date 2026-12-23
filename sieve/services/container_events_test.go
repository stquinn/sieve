package services_test

import (
	"slices"
	"testing"

	"sieve/sieve/domain"
	"sieve/store"
)

// Each container's service publishes every write it makes, as the write is:
// a content write the editor holds is saved, and its .meta changed too when it changed what the
// container is called or its facts; a .meta write is its .meta changed; a create is created; a
// filing and a move are moved; a delete is deleted; a folder
// made, renamed or deleted is the folders gone stale; a write that changes nothing is told nothing.
func TestContainerEvents_EachServicePublishesEachWrite(t *testing.T) {
	type write func(t *testing.T, r containersRig, uuid string)
	buffer := func(t *testing.T, r containersRig) string { return r.buffer(t, "Draft").UUID() }
	note := func(t *testing.T, r containersRig) string {
		t.Helper()
		filed, err := r.documents.File(r.buffer(t, "Draft").UUID())
		if err != nil {
			t.Fatal(err)
		}
		return filed.UUID()
	}
	chat := func(exchanges ...domain.SieveBlock) func(t *testing.T, r containersRig) string {
		return func(t *testing.T, r containersRig) string {
			t.Helper()
			c := newChat(t, r.chats)
			if len(exchanges) > 0 {
				c.SetExchanges(exchanges)
				if _, err := r.chats.Save(c); err != nil {
					t.Fatal(err)
				}
			}
			return c.UUID()
		}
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
	for _, tc := range []struct {
		name  string
		made  func(t *testing.T, r containersRig) string
		write write
		want  []string
	}{
		{"a document created", nil, func(t *testing.T, r containersRig, _ string) {
			if _, err := r.documents.New(domain.KindBuffer); err != nil {
				t.Fatal(err)
			}
		}, []string{"created"}},
		{"a document's content saved", buffer, func(t *testing.T, r containersRig, uuid string) {
			doc := document(t, r, uuid)
			doc.SetBody([]byte("kitchen units"))
			if _, err := r.documents.Save(doc); err != nil {
				t.Fatal(err)
			}
		}, []string{"content"}},
		{"a document saved unchanged", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Save(document(t, r, uuid)); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a document's intent set", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.SetUserIntent(uuid, "keep"); err != nil {
				t.Fatal(err)
			}
		}, []string{"meta"}},
		{"a buffer renamed", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Rename(uuid, "Plans"); err != nil {
				t.Fatal(err)
			}
		}, []string{"meta"}},
		{"a note renamed", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Rename(uuid, "Plans"); err != nil {
				t.Fatal(err)
			}
		}, []string{"meta"}},
		{"a buffer filed", buffer, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.File(uuid); err != nil {
				t.Fatal(err)
			}
		}, []string{"moved"}},
		{"a note moved", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Move(uuid, "Projects"); err != nil {
				t.Fatal(err)
			}
		}, []string{"moved"}},
		{"a document deleted", buffer, func(t *testing.T, r containersRig, uuid string) {
			if err := r.documents.Delete(uuid); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted buffer"}},
		{"a folder deleted with a note in it", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Move(uuid, "Doomed"); err != nil {
				t.Fatal(err)
			}
			r.heard.take()
			if err := r.documents.DeleteFolder("Doomed"); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted note", "stale folders"}},
		{"a folder made", nil, func(t *testing.T, r containersRig, _ string) {
			if err := r.documents.NewFolder("Work"); err != nil {
				t.Fatal(err)
			}
		}, []string{"stale folders"}},
		{"a folder renamed with a note in it", note, func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.documents.Move(uuid, "Work"); err != nil {
				t.Fatal(err)
			}
			r.heard.take()
			if err := r.documents.RenameFolder("Work", "Later"); err != nil {
				t.Fatal(err)
			}
		}, []string{"stale folders"}},
		{"a chat created", nil, func(t *testing.T, r containersRig, _ string) { chat()(t, r) }, []string{"created"}},
		{"a chat asked first", chat(), asked, []string{"content", "meta"}},
		{"a chat asked again", chat(askedChat("What is a chat?")), asked, []string{"content"}},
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
		}, []string{"meta"}},
		{"a chat described", chat(askedChat("What is a chat?")), func(t *testing.T, r containersRig, uuid string) {
			if _, err := r.chats.Describe(uuid, domain.NoteMetadata{Title: "Chats", Summary: "On chats."}, 1); err != nil {
				t.Fatal(err)
			}
		}, []string{"meta"}},
		{"a chat deleted", chat(), func(t *testing.T, r containersRig, uuid string) {
			if err := r.chats.Delete(uuid); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted chat"}},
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

// What the store read off the disk is handed to the service that owns the container, which
// publishes it as it publishes its own writes: content as its content changed and then saved, .meta or a move as
// its .meta changed, a container the store did not hold as created, one gone as deleted by the
// kind it was. A folder's change, an asset's and one naming no container are told nothing.
func TestContainers_ChangedTellsWhatADiskChangeIs(t *testing.T) {
	r := newContainersRig(t)
	doc := r.buffer(t, "Draft")
	chat, err := r.chats.New(domain.ChatKind)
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
	want := []string{"content", "meta", "created", "deleted chat"}
	if got := r.heard.take(); !slices.Equal(got, want) {
		t.Errorf("heard %q, want %q", got, want)
	}
}
