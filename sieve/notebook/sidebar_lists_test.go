package notebook

import (
	"reflect"
	"testing"

	"sieve/sieve/domain"
)

// The Notebooks item is not shown while Ink is disabled. Shown, it is expanded as the session
// remembers, and holds, expanded or not, the Live view while it exists and every synced notebook
// that is not a diary chunk, each named, with its state and why it may not be deleted.
func TestStatus_NotebookListIsTheNotebooksHeldAndTheLiveView(t *testing.T) {
	ideas := SyncedNote{UUID: "n-ideas", Name: "Ideas", Title: "Untitled 05/11", Pages: 2, Deletion: DeleteReturns}
	board := SyncedNote{UUID: "n-board", Pages: 1, Whiteboard: true, Absent: true, Deletion: DeleteLast}
	offered := SyncedNote{UUID: "n-offered", Name: "Offered", Unreadable: true, Deletion: DeleteRefused, NamedBy: NamedByTablet}
	chunk := SyncedNote{UUID: "n-diary", Name: "November", Type: diaryType, Period: "2026-11", NameFixed: true}
	live := LiveStatus{Present: true, UUID: "v-live", Device: "Note Air 2", Note: "n-ideas", NoteTitle: "Ideas"}
	open := domain.Session{OpenFolders: []string{"a-folder", "ink"}}
	none := []NotebookRow{}
	for _, tc := range []struct {
		name    string
		status  Status
		session domain.Session
		want    NotebookList
	}{
		{"disabled", Status{Notes: []SyncedNote{ideas}, Live: live}, open, NotebookList{ID: "ink", Notebooks: none}},
		{"nothing synced", Status{Enabled: true}, open, NotebookList{Shown: true, ID: "ink", Open: true, Notebooks: none}},
		{"collapsed while live", Status{Enabled: true, Live: live, Notes: []SyncedNote{ideas}}, domain.Session{OpenFolders: []string{"diary"}},
			NotebookList{Shown: true, ID: "ink", Live: &LiveRow{UUID: "v-live", Device: "Note Air 2", Note: "Ideas"},
				Notebooks: []NotebookRow{{UUID: "n-ideas", Name: "Ideas", Pages: 2}}}},
		{"waiting", Status{Enabled: true, Live: LiveStatus{Present: true, UUID: "v-live", Waiting: true}}, open,
			NotebookList{Shown: true, ID: "ink", Open: true, Live: &LiveRow{UUID: "v-live", Waiting: true}, Notebooks: none}},
		{"each state of a notebook", Status{Enabled: true, Notes: []SyncedNote{offered, chunk, board}}, open,
			NotebookList{Shown: true, ID: "ink", Open: true, Notebooks: []NotebookRow{
				{UUID: "n-offered", Name: "Offered", Unreadable: true, DeleteRefused: ErrStillOffered.Error()},
				{UUID: "n-board", Name: "Untitled notebook", Pages: 1, Whiteboard: true, Absent: true}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.status.NotebookList(tc.session); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("listed %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The Diary item is not shown while Ink is disabled or no chunk is held. Shown, it holds each
// device's chunks newest first, named by their month or, with no period, as a notebook is; its own
// row opens the one device's today, or with several the newest diary's.
func TestStatus_DiaryListIsTheChunksHeldByDevice(t *testing.T) {
	chunk := func(uuid, device, period string) SyncedNote {
		return SyncedNote{UUID: uuid, Name: "Diary " + uuid, Pages: 3, Type: diaryType, Period: period, DeviceID: device,
			Device: "Device " + device, NamedBy: NamedByTablet, NameFixed: true, Deletion: DeleteRefused}
	}
	row := func(uuid, name string) NotebookRow {
		return NotebookRow{UUID: uuid, Name: name, Pages: 3, DeleteRefused: ErrStillOffered.Error(), NameFixed: true, Diary: true}
	}
	nov, oct, noPeriod, sep := chunk("d-nov", "air", "2026-11"), chunk("d-oct", "air", "2026-10"), chunk("d-bad", "air", ""), chunk("d-sep", "tab", "2026-09")
	sep.Device = ""
	ideas := SyncedNote{UUID: "n-ideas", Name: "Ideas"}
	open := domain.Session{OpenFolders: []string{"diary"}}
	hidden := DiaryList{ID: "diary", Devices: []DiaryDevice{}}
	for _, tc := range []struct {
		name    string
		status  Status
		session domain.Session
		want    DiaryList
	}{
		{"disabled", Status{Notes: []SyncedNote{nov}}, open, hidden},
		{"no diary", Status{Enabled: true, Notes: []SyncedNote{ideas}}, open, hidden},
		{"one device, collapsed", Status{Enabled: true, Notes: []SyncedNote{oct, ideas, noPeriod, nov}}, domain.Session{},
			DiaryList{Shown: true, ID: "diary", Today: "air", Devices: []DiaryDevice{{ID: "air", Name: "Device air",
				Chunks: []NotebookRow{row("d-nov", "November 2026"), row("d-oct", "October 2026"), row("d-bad", "Diary d-bad")}}}}},
		{"several devices, one unnamed", Status{Enabled: true, Notes: []SyncedNote{nov, sep}}, open,
			DiaryList{Shown: true, ID: "diary", Open: true, Devices: []DiaryDevice{
				{ID: "tab", Name: "Unnamed device", Chunks: []NotebookRow{row("d-sep", "September 2026")}},
				{ID: "air", Name: "Device air", Chunks: []NotebookRow{row("d-nov", "November 2026")}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.status.DiaryList(tc.session); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("listed %+v, want %+v", got, tc.want)
			}
		})
	}
}
