package editor

import (
	"reflect"
	"testing"
	"time"

	"sieve/sieve/domain"
)

// A chat is listed under the day it last changed, in the reader's zone, and says when as briefly as
// its age allows: the time on the day it is read, the weekday on the six days before, and the day
// and month before those or after the day it is read. One changed at no known time says nothing.
func TestChatList_ListsEachChatUnderTheDayItLastChanged(t *testing.T) {
	now := time.Date(2026, time.November, 27, 9, 30, 0, 0, time.FixedZone("reader", 2*60*60))
	for _, tc := range []struct {
		name, changed string
		day           ChatDay
		when          string
	}{
		{"earlier today", "2026-11-27T07:05:00Z", ChatsToday, "09:05"},
		{"today in the reader's zone though yesterday in UTC", "2026-11-26T22:30:00Z", ChatsToday, "00:30"},
		{"yesterday", "2026-11-26T12:00:00+02:00", ChatsYesterday, "Thu"},
		{"six days before", "2026-11-21T23:59:00+02:00", ChatsEarlier, "Sat"},
		{"a week before", "2026-11-20T10:00:00+02:00", ChatsEarlier, "20 Nov"},
		{"a year before", "2025-08-21T10:00:00+02:00", ChatsEarlier, "21 Aug"},
		{"after the day it is read", "2026-11-28T10:00:00+02:00", ChatsEarlier, "28 Nov"},
		{"unknown", "", ChatsEarlier, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var changed time.Time
			if tc.changed != "" {
				var err error
				if changed, err = time.Parse(time.RFC3339, tc.changed); err != nil {
					t.Fatal(err)
				}
			}
			var l ChatList
			l.add("c", "Parser errors", changed, now)
			want := []ChatGroup{{Day: tc.day, Chats: []ChatRow{{UUID: "c", Name: "Parser errors", When: tc.when}}}}
			if !reflect.DeepEqual(l.Groups, want) {
				t.Errorf("listed %+v, want %+v", l.Groups, want)
			}
		})
	}
}

// The groups stand today, yesterday, earlier whatever order the chats come in, each only when it
// has a chat, and a group's chats keep the order they come in.
func TestChatList_KeepsItsDaysInOrder(t *testing.T) {
	now := time.Date(2026, time.November, 27, 9, 30, 0, 0, time.UTC)
	var l ChatList
	for _, c := range []struct {
		name string
		days int
	}{{"tomorrow", -1}, {"this morning", 0}, {"at dawn", 0}, {"last week", 7}} {
		l.add(c.name, c.name, now.AddDate(0, 0, -c.days), now)
	}
	got := map[ChatDay][]string{}
	var days []ChatDay
	for _, g := range l.Groups {
		days = append(days, g.Day)
		for _, c := range g.Chats {
			got[g.Day] = append(got[g.Day], c.Name)
		}
	}
	if !reflect.DeepEqual(days, []ChatDay{ChatsToday, ChatsEarlier}) ||
		!reflect.DeepEqual(got, map[ChatDay][]string{ChatsToday: {"this morning", "at dawn"}, ChatsEarlier: {"tomorrow", "last week"}}) {
		t.Errorf("listed %v under %v", got, days)
	}
}

// The folder tree is the library's folders and filed notes, a folder holding its children only
// while it is expanded, each child saying which folder holds it; a buffer is not in it.
func TestWorkspaceService_FolderTreeHoldsWhatExpandedFoldersHold(t *testing.T) {
	es, ws, _, _ := newKeptWorkspace(t)
	storedBuffer(t, es.documents)
	if err := es.documents.NewFolder("Work"); err != nil {
		t.Fatal(err)
	}
	tree, err := ws.FolderTree()
	if err != nil || len(tree) != 1 {
		t.Fatalf("FolderTree = %+v, %v; want the folder alone", tree, err)
	}
	work := tree[0].ID
	note := storedBuffer(t, es.documents)
	if _, err := es.documents.File(note); err != nil {
		t.Fatal(err)
	}
	if _, err := es.documents.Move(note, work); err != nil {
		t.Fatal(err)
	}
	if _, err := es.documents.SetUserIntent(note, domain.IntentTrash); err != nil {
		t.Fatal(err)
	}
	doc, err := es.documents.LoadByUUID(note)
	if err != nil {
		t.Fatal(err)
	}
	collapsed := TreeEntry{ID: work, Name: "Work", Folder: true, Children: []TreeEntry{}}
	expanded := TreeEntry{ID: work, Name: "Work", Folder: true, Open: true, Children: []TreeEntry{
		{ID: note, Name: doc.Meta().DisplayName(), Parent: work, Intent: domain.IntentTrash, Children: []TreeEntry{}}}}
	for _, want := range []TreeEntry{collapsed, expanded, collapsed} {
		if _, err := ws.SetFolderOpen(work, want.Open); err != nil {
			t.Fatal(err)
		}
		if tree, err := ws.FolderTree(); err != nil || !reflect.DeepEqual(tree, []TreeEntry{want}) {
			t.Errorf("open %v: FolderTree = %+v, %v; want %+v", want.Open, tree, err, want)
		}
	}
}

// The chats are listed most recently changed first and the buffers oldest made first, expanded or
// not, each item saying which. A buffer's intent is said only while a tab shows it.
func TestWorkspaceService_ListsTheChatsAndTheBuffers(t *testing.T) {
	es, ws, _, _ := newKeptWorkspace(t)
	if chats, err := ws.ChatList(); err != nil || !reflect.DeepEqual(chats, ChatList{ID: domain.TreeChats, Groups: []ChatGroup{}}) {
		t.Errorf("with no chat: %+v, %v", chats, err)
	}
	if buffers, err := ws.BufferList(); err != nil || !reflect.DeepEqual(buffers, BufferList{ID: domain.TreeBuffers, Buffers: []BufferRow{}}) {
		t.Errorf("with no buffer: %+v, %v", buffers, err)
	}

	var chats []string
	for range 2 {
		chats = append(chats, newChat(t, es.forChat.chats).UUID())
	}
	first, second := storedBuffer(t, es.documents), storedBuffer(t, es.documents)
	for _, id := range []string{first, second} {
		if _, err := es.documents.SetUserIntent(id, domain.IntentTrash); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ws.OpenTab(first); err != nil {
		t.Fatal(err)
	}
	for _, item := range []domain.TreeItem{domain.TreeChats, domain.TreeBuffers} {
		if _, err := ws.SetFolderOpen(string(item), true); err != nil {
			t.Fatal(err)
		}
	}

	listed, err := ws.ChatList()
	if err != nil || !listed.Open || len(listed.Groups) != 1 {
		t.Fatalf("ChatList = %+v, %v", listed, err)
	}
	var ids []string
	for _, row := range listed.Groups[0].Chats {
		ids = append(ids, row.UUID)
	}
	if want := []string{chats[1], chats[0]}; !reflect.DeepEqual(ids, want) {
		t.Errorf("chats listed %v, want %v", ids, want)
	}
	buffers, err := ws.BufferList()
	if err != nil || !buffers.Open || len(buffers.Buffers) != 2 {
		t.Fatalf("BufferList = %+v, %v", buffers, err)
	}
	if a, b := buffers.Buffers[0], buffers.Buffers[1]; a.UUID != first || a.Intent != domain.IntentTrash || b.UUID != second || b.Intent != "" {
		t.Errorf("buffers listed %+v, want %s marked trash then %s unmarked", buffers.Buffers, first, second)
	}
}
