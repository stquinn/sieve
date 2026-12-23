package notebook

import (
	"slices"
	"time"

	"sieve/sieve/domain"
)

// NotebookList is the sidebar's Notebooks item: the Live view and the synced notebooks.
type NotebookList struct {
	// Shown is whether the sidebar has the item: Ink is enabled. The list is otherwise empty.
	Shown bool            `json:"shown"`
	ID    domain.TreeItem `json:"id"`
	// Open is the item being expanded. The list holds its rows either way.
	Open bool `json:"open"`
	// Live is the Live view while it exists, otherwise nil.
	Live *LiveRow `json:"live"`
	// Notebooks are the synced notebooks that are not diary chunks, in the order Status lists them;
	// never nil.
	Notebooks []NotebookRow `json:"notebooks"`
}

// LiveRow is the Live view as the sidebar lists it.
type LiveRow struct {
	UUID string `json:"uuid"`
	// Device is the name of the device being written on, "" when it is not known.
	Device string `json:"device"`
	// Note is what the mirrored note is called, "" when nothing names it.
	Note string `json:"note"`
	// Waiting is the tablet not live, the view still there for it to come back.
	Waiting bool `json:"waiting"`
}

// NotebookRow is a synced notebook as the sidebar lists it, with the facts its menu needs.
type NotebookRow struct {
	UUID string `json:"uuid"`
	// Name is what the notebook is called, UntitledNotebook when nothing names it. In a DiaryList it
	// is the chunk's month in English (November 2026) when the chunk has a period.
	Name       string `json:"name"`
	Pages      int    `json:"pages"`
	Whiteboard bool   `json:"whiteboard"`
	// Absent is the notebook no longer offered by its tablet: deleted there or no longer shared.
	Absent bool `json:"absent"`
	// Unreadable is the notebook holding records only a newer Sieve understands.
	Unreadable bool `json:"unreadable"`
	// DeleteRefused is why the notebook may not be deleted now, in words; "" when it may.
	DeleteRefused string `json:"deleteRefused"`
	// NameFixed is the notebook a person may not rename.
	NameFixed bool `json:"nameFixed"`
	// Diary is the notebook being a diary chunk.
	Diary bool `json:"diary"`
}

// DiaryList is the sidebar's Diary item: the diary chunks held, by the device they were written on.
type DiaryList struct {
	// Shown is whether the sidebar has the item: Ink is enabled and a chunk is held. The list is
	// otherwise empty.
	Shown bool            `json:"shown"`
	ID    domain.TreeItem `json:"id"`
	// Open is the item being expanded. The list holds its rows either way.
	Open bool `json:"open"`
	// Today is the device the item's own row opens today for (DiaryToday): the one device, or ""
	// when there are several.
	Today string `json:"today"`
	// Devices is each device's diary in the order of Status.Diaries; never nil.
	Devices []DiaryDevice `json:"devices"`
}

// DiaryDevice is one device's diary as the sidebar lists it.
type DiaryDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Chunks are the diary's chunks, newest first.
	Chunks []NotebookRow `json:"chunks"`
}

// unnamedDevice is what a DiaryDevice is called when none of its chunks names its device.
const unnamedDevice = "Unnamed device"

// NotebookList is the Notebooks item of st, expanded as session remembers it.
func (st Status) NotebookList(session domain.Session) NotebookList {
	l := NotebookList{ID: domain.TreeNotebooks, Notebooks: []NotebookRow{}}
	if !st.Enabled {
		return l
	}
	l.Shown, l.Open = true, session.FolderOpen(string(l.ID))
	if live := st.Live; live.Present {
		l.Live = &LiveRow{UUID: live.UUID, Device: live.Device, Note: live.NoteTitle, Waiting: live.Waiting}
	}
	for _, n := range st.Notes {
		if !n.DiaryChunk() {
			l.Notebooks = append(l.Notebooks, n.row())
		}
	}
	return l
}

// DiaryList is the Diary item of st, expanded as session remembers it.
func (st Status) DiaryList(session domain.Session) DiaryList {
	l := DiaryList{ID: domain.TreeDiary, Devices: []DiaryDevice{}}
	diaries := st.Diaries()
	if !st.Enabled || len(diaries) == 0 {
		return l
	}
	l.Shown, l.Open = true, session.FolderOpen(string(l.ID))
	if len(diaries) == 1 {
		l.Today = diaries[0].DeviceID
	}
	for _, d := range diaries {
		device := DiaryDevice{ID: d.DeviceID, Name: d.Device}
		if device.Name == "" {
			device.Name = unnamedDevice
		}
		for _, n := range slices.Backward(d.Chunks) {
			row := n.row()
			if month, err := time.Parse("2006-01", n.Period); err == nil {
				row.Name = month.Format("January 2006")
			}
			device.Chunks = append(device.Chunks, row)
		}
		l.Devices = append(l.Devices, device)
	}
	return l
}

// row is n as the sidebar lists it.
func (n SyncedNote) row() NotebookRow {
	row := NotebookRow{UUID: n.UUID, Name: n.Name, Pages: n.Pages, Whiteboard: n.Whiteboard, Absent: n.Absent,
		Unreadable: n.Unreadable, NameFixed: n.NameFixed, Diary: n.DiaryChunk()}
	if row.Name == "" {
		row.Name = UntitledNotebook
	}
	if n.Deletion == DeleteRefused {
		row.DeleteRefused = ErrStillOffered.Error()
	}
	return row
}

func (s *notebookService) NotebookList() NotebookList {
	return s.Status().NotebookList(s.settings.LoadSession())
}

func (s *notebookService) DiaryList() DiaryList {
	return s.Status().DiaryList(s.settings.LoadSession())
}
