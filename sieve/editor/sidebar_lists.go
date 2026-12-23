package editor

import (
	"math"
	"slices"
	"time"

	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// TreeEntry is a folder of the library or a note filed in it, as the sidebar's
// tree lists it.
type TreeEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Folder is the entry being a folder; Open its being expanded.
	Folder bool `json:"folder"`
	Open   bool `json:"open"`
	// Parent is the id of the folder holding the entry; "" at the library's root.
	Parent string `json:"parent"`
	// Intent is the intent the person declared for a note.
	Intent domain.UserIntent `json:"intent"`
	// Children is what an expanded folder holds, in the library's order; empty,
	// never nil, for a collapsed one and for a note.
	Children []TreeEntry `json:"children"`
}

// ChatList is the sidebar's Chats item: every chat, most recently changed
// first, grouped by the day it last changed.
type ChatList struct {
	ID domain.TreeItem `json:"id"`
	// Open is the item being expanded. The list holds its rows either way.
	Open bool `json:"open"`
	// Groups are ChatsToday, ChatsYesterday and ChatsEarlier in that order, each
	// only when it has a chat; never nil.
	Groups []ChatGroup `json:"groups"`
}

// ChatDay is when a chat last changed, as a ChatList groups it.
type ChatDay string

const (
	ChatsToday     ChatDay = "today"
	ChatsYesterday ChatDay = "yesterday"
	// ChatsEarlier is before yesterday, after today, or not known.
	ChatsEarlier ChatDay = "earlier"
)

// ChatGroup is the chats of a ChatList that last changed on one ChatDay.
type ChatGroup struct {
	Day   ChatDay   `json:"day"`
	Chats []ChatRow `json:"chats"`
}

// ChatRow is a chat as the sidebar lists it.
type ChatRow struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	// When says when the chat last changed, as briefly as its age allows: the
	// time ("14:02") on the day it is read, the weekday ("Mon") on the six days
	// before, otherwise the day and month ("21 Aug"). "" when that is not known.
	When string `json:"when"`
}

// BufferList is the sidebar's Buffers item: every buffer, oldest made first, so
// a row stays where it is when its buffer is edited.
type BufferList struct {
	ID domain.TreeItem `json:"id"`
	// Open is the item being expanded. The list holds its rows either way.
	Open bool `json:"open"`
	// Buffers is never nil.
	Buffers []BufferRow `json:"buffers"`
}

// BufferRow is a buffer as the sidebar lists it.
type BufferRow struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	// Intent is the intent declared for the buffer while a tab shows it; "" for
	// one no tab shows.
	Intent domain.UserIntent `json:"intent"`
}

// chatDays is every ChatDay, in the order a ChatList groups them.
var chatDays = []ChatDay{ChatsToday, ChatsYesterday, ChatsEarlier}

// fill makes e the entry of note in the folder parent, expanded as session
// remembers it.
func (e *TreeEntry) fill(note services.NoteEntry, parent string, session domain.Session) {
	*e = TreeEntry{ID: note.ID, Name: note.Name, Folder: note.IsDir, Parent: parent,
		Intent: domain.UserIntent(note.UserIntent), Children: []TreeEntry{}}
	if !note.IsDir || !session.FolderOpen(note.ID) {
		return
	}
	e.Open, e.Children = true, make([]TreeEntry, len(note.Children))
	for i, child := range note.Children {
		e.Children[i].fill(child, note.ID, session)
	}
}

// add lists the chat uuid, called name and last changed at changed (zero when
// not known), last in the group of its ChatDay as it stands at now, in now's
// zone.
func (l *ChatList) add(uuid, name string, changed, now time.Time) {
	row, day := ChatRow{UUID: uuid, Name: name}, ChatsEarlier
	if !changed.IsZero() {
		at := changed.In(now.Location())
		switch days := l.daysBefore(at, now); {
		case days == 0:
			day, row.When = ChatsToday, at.Format("15:04")
		case days == 1:
			day, row.When = ChatsYesterday, at.Format("Mon")
		case days > 1 && days < 7:
			row.When = at.Format("Mon")
		default:
			row.When = at.Format("2 Jan")
		}
	}
	at, rank := 0, slices.Index(chatDays, day)
	for at < len(l.Groups) && slices.Index(chatDays, l.Groups[at].Day) < rank {
		at++
	}
	if at == len(l.Groups) || l.Groups[at].Day != day {
		l.Groups = slices.Insert(l.Groups, at, ChatGroup{Day: day})
	}
	l.Groups[at].Chats = append(l.Groups[at].Chats, row)
}

// daysBefore is how many calendar days at falls before now's day, both in
// now's zone; below 0 after it.
func (l *ChatList) daysBefore(at, now time.Time) int {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()) }
	return int(math.Round(day(now).Sub(day(at)).Hours() / 24))
}

func (ws *workspaceService) FolderTree() ([]TreeEntry, error) {
	notes, err := ws.documents.List()
	if err != nil {
		return nil, err
	}
	session, tree := ws.loadSession(), make([]TreeEntry, len(notes))
	for i, note := range notes {
		tree[i].fill(note, "", session)
	}
	return tree, nil
}

func (ws *workspaceService) ChatList() (ChatList, error) {
	l := ChatList{ID: domain.TreeChats, Open: ws.loadSession().FolderOpen(string(domain.TreeChats)), Groups: []ChatGroup{}}
	if ws.chats == nil {
		return l, nil
	}
	chats, err := ws.chats.Recent()
	if err != nil {
		return l, err
	}
	now := time.Now()
	for _, chat := range chats {
		l.add(chat.UUID(), chat.Name(), chat.Modified(), now)
	}
	return l, nil
}

func (ws *workspaceService) BufferList() (BufferList, error) {
	session := ws.loadSession()
	l := BufferList{ID: domain.TreeBuffers, Open: session.FolderOpen(string(domain.TreeBuffers)), Buffers: []BufferRow{}}
	buffers, err := ws.documents.Buffers()
	if err != nil {
		return l, err
	}
	for _, buffer := range buffers {
		row := BufferRow{UUID: buffer.UUID(), Name: buffer.Meta().DisplayName()}
		if _, shown := session.Tab(row.UUID); shown {
			if intent := buffer.Meta().UserIntent(); intent != nil {
				row.Intent = domain.UserIntent(*intent)
			}
		}
		l.Buffers = append(l.Buffers, row)
	}
	return l, nil
}
