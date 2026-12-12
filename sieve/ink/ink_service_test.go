package ink

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// testRadio hands out in-memory links to a scripted companion and records when each Dial was made.
type testRadio struct {
	memory *radio.Memory
	// identity, when not "", is the identity of every link from now on in place of companionID.
	identity string
	// hold makes every Dial wait for its context, as a scan that finds nothing does.
	hold atomic.Bool
	// fail, when set, is every Dial's error.
	fail atomic.Pointer[error]

	mu sync.Mutex
	// at is when each Dial was made, in order.
	at []time.Time
}

func newTestRadio(t *testing.T, companion *link.ScriptedCompanion) *testRadio {
	r := &testRadio{memory: radio.NewMemory(companionID, companion.Serve)}
	t.Cleanup(r.drop)
	return r
}

func (r *testRadio) Dial(ctx context.Context) (radio.Link, error) {
	r.mu.Lock()
	r.at = append(r.at, time.Now())
	r.mu.Unlock()
	if err := r.fail.Load(); err != nil {
		return nil, *err
	}
	if r.hold.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	l, err := r.memory.Dial(ctx)
	if err != nil || r.identity == "" {
		return l, err
	}
	return namedLink{Link: l, identity: r.identity}, nil
}

// dialled is when each Dial was made, in order.
func (r *testRadio) dialled() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.at)
}

// speakAs makes every link from now on the companion's of identity; it must not be called while a
// Dial runs.
func (r *testRadio) speakAs(identity string) { r.identity = identity }

// drop closes the companion's end of every link, as the companion going out of range does.
func (r *testRadio) drop() { r.memory.Drop() }

// inkRig is a Sieve's store and settings, a companion reached through a testRadio, and the
// service over them. It counts the service's invalidations, and hears its notebooks' writes as
// their service tells them. A rig whose service is started is built inside a synctest bubble.
type inkRig struct {
	*replicaRig
	state         *services.StateService
	radio         *testRadio
	invalidations atomic.Int32
	svc           *InkService
	// svcStore is the store the notebooks of the service newService last built are over.
	svcStore *filestore.FileStore
	// jobs is the tracker every service of the rig shows its syncs on.
	jobs *jobRecorder

	mu sync.Mutex
	// deleted, sessionChanges and updated are what the rig was told besides InkChanged and saves.
	deleted        []string
	sessionChanges int
	updated        []string
}

func newInkRig(t *testing.T, records []link.Record) *inkRig {
	t.Helper()
	rig := &inkRig{replicaRig: newReplicaRig(t, records), jobs: newJobRecorder()}
	state, err := services.NewStateService(rig.st, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	rig.state, rig.radio = state, newTestRadio(t, rig.companion)
	rig.svc = rig.newService()
	return rig
}

func (rig *inkRig) InkChanged() { rig.invalidations.Add(1) }

func (rig *inkRig) ContainerDeleted(uuid string, _ domain.ContainerKind) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.deleted = append(rig.deleted, uuid)
}

func (rig *inkRig) SessionChanged() {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.sessionChanges++
}

func (rig *inkRig) ContainerUpdated(uuid string, change domain.ContainerChange, _ bool) {
	if change == domain.ChangeState {
		return
	}
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.updated = append(rig.updated, uuid)
}

// newService is a service over the rig, as a Sieve starting again builds it.
func (rig *inkRig) newService() *InkService {
	rig.svcStore = reopenStore(rig.t, rig.st)
	notebooks := notebooksOver(rig.t, rig.svcStore)
	notebooks.SetEvents(rig)
	svc := NewInkService(rig.state, notebooks, rig.staging, NewPageLogs(notebooks), rig.jobs.tracker, rig.radio, rig)
	rig.t.Cleanup(svc.Stop)
	return svc
}

// enable writes Ink as enabled under key, as a person who paired earlier left it.
func (rig *inkRig) enable(key link.Key) {
	rig.t.Helper()
	if _, err := rig.state.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink = domain.InkSettings{Enabled: true, Key: key.Text()}
	}); err != nil {
		rig.t.Fatal(err)
	}
}

func (rig *inkRig) start() {
	rig.t.Helper()
	if err := rig.svc.Start(); err != nil {
		rig.t.Fatal(err)
	}
}

// settled is the status once every other goroutine of the rig's bubble has done all it can
// without time passing; it fails the test unless ok holds of it.
func (rig *inkRig) settled(what string, ok func(Status) bool) Status {
	rig.t.Helper()
	synctest.Wait()
	st := rig.svc.Status()
	if !ok(st) {
		rig.t.Fatalf("not %s: %+v", what, st)
	}
	return st
}

// metas is every META the companion has received once the rig's bubble has settled; it fails the
// test unless there are n.
func (rig *inkRig) metas(n int) []link.Meta {
	rig.t.Helper()
	synctest.Wait()
	got := rig.companion.ReceivedMetas()
	if len(got) != n {
		rig.t.Fatalf("the companion received %d METAs, want %d: %+v", len(got), n, got)
	}
	return got
}

// stop stops the service and fails unless Stop returned with no time passing and the link off.
func (rig *inkRig) stop() {
	rig.t.Helper()
	started := time.Now()
	rig.svc.Stop()
	if waited := time.Since(started); waited != 0 {
		rig.t.Errorf("Stop returned after %v", waited)
	}
	if phase := rig.svc.Status().Link.Phase; phase != LinkOff {
		rig.t.Errorf("stopped in %s", phase)
	}
}

func connected(st Status) bool { return st.Link.Phase == LinkConnected }

// inkLog is a note of two pages and three strokes.
func inkLog() []link.Record {
	return logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(2), offSheet), strokeAdd(page(1), stroke(3)))
}

// userTitledLog is inkLog for a notebook whose tablet marks its title as one a person typed.
func userTitledLog() []link.Record {
	records := inkLog()
	return logOf(append([]link.Record{records[0], noteProperty("named-by", "user")}, records[1:]...)...)
}

func TestInkService_DisabledNeverDials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkRig(t, inkLog())
		rig.start()
		synctest.Wait()
		if n := len(rig.radio.dialled()); n != 0 {
			t.Errorf("dialled %d times while disabled", n)
		}
		if st := rig.svc.Status(); st.Enabled || st.Key != "" || st.Link.Phase != LinkOff {
			t.Errorf("status %+v", st)
		}
	})
}

func TestInkService_EnablingMintsAKeyOnceAndKeepsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkRig(t, nil)
		rig.radio.hold.Store(true)
		if err := rig.svc.SetEnabled(true); err != nil {
			t.Fatal(err)
		}
		st := rig.settled("looking", func(st Status) bool { return st.Link.Phase == LinkLooking })
		key, err := link.ParseKey(st.Key)
		if err != nil || !st.Enabled || st.Key != key.Text() || st.SieveID != key.SieveID() {
			t.Fatalf("status %+v: %v", st, err)
		}
		if err := rig.svc.SetEnabled(false); err != nil {
			t.Fatal(err)
		}
		if err := rig.svc.SetEnabled(true); err != nil {
			t.Fatal(err)
		}
		rig.svc.Stop()
		fresh, err := filestore.NewFileStore(rig.st.Root(), "testhost")
		if err != nil {
			t.Fatal(err)
		}
		state, err := services.NewStateService(fresh, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		rig.state = state
		rig.svc = rig.newService()
		rig.start()
		if again := rig.settled("looking", func(st Status) bool { return st.Link.Phase == LinkLooking }); again.Key != st.Key {
			t.Errorf("the key changed from %q to %q", st.Key, again.Key)
		}
	})
}

func TestInkService_ASessionLandsNotesAndStatusListsThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records)
		rig.enable(linkKey)
		rig.start()
		st := rig.settled("caught up", func(st Status) bool { return connected(st) && st.Session.Records == len(records) })
		if st.Link.Companion != companionID || st.Session.Companion != companionID || st.Session.Bytes == 0 {
			t.Errorf("session %+v link %+v", st.Session, st.Link)
		}
		expectListed := func(when string, st Status) {
			t.Helper()
			if len(st.Notes) != 1 || st.Notes[0].Title != "Ideas" || st.Notes[0].Pages != 2 ||
				st.Notes[0].Seq != uint32(len(records)) || st.Notes[0].Companion != companionID {
				t.Fatalf("%s: notes %+v", when, st.Notes)
			}
			if want := []Companion{{Identity: companionID, Device: aDevice.Name, Notes: 1}}; fmt.Sprint(st.Companions) != fmt.Sprint(want) {
				t.Errorf("%s: companions %+v, want %+v", when, st.Companions, want)
			}
		}
		expectListed("following", st)
		if c := rig.expectHeld(records); c.Storable().Meta()["note_title"] != "Ideas" || c.Storable().Meta()["note_pages"] != "2" ||
			c.Storable().Meta()["note_device"] != aDevice.Name {
			t.Errorf("face while following %v", c.Storable().Meta())
		}
		rig.stop()
		expectListed("stopped", rig.svc.Status())
		if v := rig.expectHeld(records).Version(); v != 1 {
			t.Errorf("at version %d after a session that only caught up", v)
		}
	})
}

// A held note its companion did not list is absent once that companion has listed, and a
// whiteboard is told apart. Delete removes Sieve's copy, which the next listing brings back.
// A notebook is deleted only where it would not come straight back: its tablet not connected, or
// connected and no longer offering it. A note the tablet offers again after its copy was deleted
// is synced from the start into a new container at the next session. Board's face predates
// note_whiteboard, which is read from its block.
func TestInkService_MarksWhatTheTabletNoLongerOffersAndDeletesSievesCopyOnlyWhereItStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records)
		board := NewNoteReplicas(rig.notebooks, rig.staging, NewPageLogs(rig.notebooks), companionID)
		opened, err := board.Open(testID(0xb0))
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range logOf(header("Board"), pageAdd(page(1), 0, nil, link.BoundsUnbounded)) {
			body, err := rec.Body()
			if err != nil {
				t.Fatal(err)
			}
			if err := opened.Append(rec, body); err != nil {
				t.Fatal(err)
			}
		}
		if err := board.End(); err != nil {
			t.Fatal(err)
		}
		dropWhiteboard(t, rig.st, opened.(*NoteReplica).UUID())
		byTitle := func(st Status) map[string]SyncedNote {
			notes := map[string]SyncedNote{}
			for _, n := range st.Notes {
				notes[n.Title] = n
			}
			return notes
		}
		if n := byTitle(rig.svc.Status())["Board"]; n.Absent || !n.Whiteboard || n.Deletion != DeleteReturns {
			t.Errorf("before any listing: %+v", n)
		}

		rig.enable(linkKey)
		rig.start()
		notes := byTitle(rig.settled("caught up", func(st Status) bool { return connected(st) && st.Session.Records == len(records) }))
		if !notes["Board"].Absent || notes["Ideas"].Absent || notes["Ideas"].Whiteboard {
			t.Errorf("after the listing: %+v", notes)
		}
		if notes["Ideas"].Deletion != DeleteRefused || notes["Board"].Deletion != DeleteLast {
			t.Errorf("deletions while connected: Ideas %v, Board %v", notes["Ideas"].Deletion, notes["Board"].Deletion)
		}
		ideas, boardUUID := notes["Ideas"].UUID, notes["Board"].UUID
		if err := rig.svc.Delete(ideas); !errors.Is(err, ErrStillOffered) {
			t.Errorf("deleting what the tablet offers: %v", err)
		}
		if _, err := reopen(t, rig.st).Load(ideas); err != nil {
			t.Errorf("a refused delete removed the container: %v", err)
		}

		deleted := func(uuid string) {
			t.Helper()
			if err := rig.svc.Delete(uuid); err != nil {
				t.Fatal(err)
			}
			if _, err := reopen(t, rig.st).Load(uuid); err == nil {
				t.Errorf("the deleted container %s is still held", uuid)
			}
			rig.mu.Lock()
			announced := slices.Clone(rig.deleted)
			rig.mu.Unlock()
			if !slices.Contains(announced, uuid) {
				t.Errorf("deletions announced %v, want %s among them", announced, uuid)
			}
			for _, n := range rig.svc.Status().Notes {
				if n.UUID == uuid {
					t.Errorf("listed after its delete: %+v", n)
				}
			}
		}
		deleted(boardUUID)

		rig.stop()
		if n := byTitle(rig.svc.Status())["Ideas"]; n.Deletion != DeleteReturns {
			t.Errorf("deletion with the tablet away: %v", n.Deletion)
		}
		deleted(ideas)
		rig.start()
		back := byTitle(rig.settled("synced at the next session", func(st Status) bool {
			n, ok := byTitle(st)["Ideas"]
			return ok && n.Seq == uint32(len(records))
		}))["Ideas"]
		if back.UUID == ideas {
			t.Errorf("synced again into the deleted container %s", ideas)
		}
		if err := rig.svc.Delete("not-a-note"); !errors.Is(err, ErrNoSuchPage) {
			t.Errorf("deleting what is no Digital Note: %v", err)
		}
	})
}

// A listing arriving while Status reads what the tablets offer is no concurrent map access.
func TestInkService_AListingDuringStatusIsNoRace(t *testing.T) {
	rig := newInkRig(t, inkLog())
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	stop, listed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(listed)
		for i := uint32(0); ; i++ {
			select {
			case <-stop:
				return
			default:
				rig.svc.offer(companionID, map[link.ID]bool{noteID: i%2 == 0})
			}
		}
	}()
	for i := 0; i < 50; i++ {
		rig.svc.Status()
	}
	close(stop)
	<-listed
}

// While a session has a note open, Status shows it as its replica stands, ahead of its face — a
// catch-up's progress before it is published; otherwise as its face says.
func TestInkService_StatusShowsAnOpenNoteAsItsReplicaStands(t *testing.T) {
	rig := newInkRig(t, nil)
	records := strokesLog(3)
	replicas := NewNoteReplicas(rig.notebooks, rig.staging, NewPageLogs(rig.notebooks), companionID)
	opened, err := replicas.Open(noteID)
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.Begin(uint32(len(records))); err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		body, err := rec.Body()
		if err != nil {
			t.Fatal(err)
		}
		if err := opened.Append(rec, body); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		run   *sessionRun
		pages int
		seq   uint32
	}{
		{"from the face", nil, 0, 0},
		{"from the open replica", &sessionRun{replicas: replicas, link: namedLink{identity: "another-companion"}}, 1, uint32(len(records))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig.svc.mu.Lock()
			rig.svc.run = tc.run
			rig.svc.mu.Unlock()
			st := rig.svc.Status()
			if len(st.Notes) != 1 || st.Notes[0].Title != "Strokes" || st.Notes[0].Pages != tc.pages || st.Notes[0].Seq != tc.seq {
				t.Errorf("notes %+v", st.Notes)
			}
			if want := []Companion{{Identity: companionID, Device: aDevice.Name, Notes: 1}}; fmt.Sprint(st.Companions) != fmt.Sprint(want) {
				t.Errorf("companions %+v, want %+v", st.Companions, want)
			}
		})
	}
	if err := replicas.End(); err != nil {
		t.Fatal(err)
	}
}

func TestInkService_ADroppedLinkIsRedialledAndResumesFromTheCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records[:2])
		rig.enable(linkKey)
		rig.start()
		rig.settled("caught up to 2", func(st Status) bool { return connected(st) && st.Session.Records == 2 })
		rig.companion.SetRecords(records)
		rig.radio.drop()
		rig.settled("looking, undialled until the pause has passed", func(st Status) bool {
			return st.Link.Phase == LinkLooking && len(rig.radio.dialled()) == 1
		})
		time.Sleep(rig.svc.redial.base)
		rig.settled("caught up the rest", func(st Status) bool { return connected(st) && st.Session.Records == len(records)-2 })
		if got := rig.opens(); len(got) != 2 || got[0] != 0 || got[1] != 2 {
			t.Errorf("OPENs asked from %v, want 0 then 2", got)
		}
		if n := len(rig.radio.dialled()); n != 2 {
			t.Errorf("%d dials", n)
		}
		rig.stop()
		c := rig.expectHeld(records)
		if !rig.jobs.seenLine("queued Syncing ") || !rig.jobs.seenLine("active Syncing ", "in "+c.UUID(), fmt.Sprintf("/%d", len(records))) {
			t.Errorf("no sync job queued and then active with its progress: %q", rig.jobs.all())
		}
		if open := rig.jobs.open(); len(open) != 0 {
			t.Errorf("jobs open after the sessions: %q", open)
		}
	})
}

// A session that ends mid catch-up finishes the job of every sync it had.
func TestInkService_ALinkEndingMidCatchUpFinishesEveryJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records)
		rig.companion.GapAt = 3
		rig.enable(linkKey)
		rig.start()
		rig.settled("looking again after the link ended", func(st Status) bool {
			return st.Link.Phase == LinkLooking && st.Link.Problem != "" && len(rig.radio.dialled()) == 1
		})
		if !rig.jobs.seenLine("active Syncing ", "in ", fmt.Sprintf("/%d", len(records))) {
			t.Errorf("no sync job active with its progress: %q", rig.jobs.all())
		}
		if open := rig.jobs.open(); len(open) != 0 {
			t.Errorf("jobs open after the link ended: %q", open)
		}
		rig.stop()
	})
}

// A note holding a record of an op this Sieve does not know stops there: its catch-up stays
// staged and unpublished, its job finishes, Settings shows it as needing a newer Sieve, and the
// link stays up for the diary chunk queued after it, whose properties reach its block and face.
func TestInkService_ANoteHoldingAnUnknownOpIsParkedAndTheNextReplicates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records[:2])
		if err := rig.sync(); err != nil {
			t.Fatal(err)
		}
		ideas := rig.notebook()
		rig.companion.SetRecords(append(append([]link.Record(nil), records[:3]...), link.Record{Seq: 4, Op: 24}))
		chunk := testID(0xb1)
		chunkLog := logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"),
			pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "2026-11-20"), strokeAdd(page(1), stroke(1)))
		rig.companion.SetNote(chunk, chunkLog)
		rig.enable(linkKey)
		rig.start()
		st := rig.settled("the diary chunk synced", func(st Status) bool {
			for _, n := range st.Notes {
				if n.Title == "November" && n.Seq == uint32(len(chunkLog)) {
					return true
				}
			}
			return false
		})
		for _, n := range st.Notes {
			if (n.UUID == ideas.UUID()) != n.Unreadable {
				t.Errorf("listed %+v", n)
			}
		}
		if !connected(st) || len(rig.radio.dialled()) != 1 {
			t.Errorf("the link was dropped: %+v after %d dials", st.Link, len(rig.radio.dialled()))
		}
		if open := rig.jobs.open(); len(open) != 0 {
			t.Errorf("jobs open with the link up: %q", open)
		}
		rig.stop()

		if got := rig.asset(ideas, StrokesKey); !bytes.Equal(got, jsonlOf(t, records[:2])) {
			t.Errorf("the parked note's log is %s", got)
		}
		if staged, err := rig.staging.Resume(ideas.UUID(), chainOf(t, records[:2])); err != nil || len(staged.Records) != 1 || staged.Records[0].Seq != 3 {
			t.Errorf("staged %+v, %v; want the record before the unknown one", staged.Records, err)
		}
		found, err := reopen(t, rig.st).Find(map[string]string{"note_type": "diary", "note_device_id": aDevice.ID})
		if err != nil || len(found) != 1 {
			t.Fatalf("diary chunks %v, %v", found, err)
		}
		for uuid, face := range found {
			c, err := reopen(t, rig.st).Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			pages := c.Pages()
			if face["note_period"] != "2026-11" || pages[0].Attrs["name"] != "2026-11-20" {
				t.Errorf("the chunk's face %v and pages %v", face, pages)
			}
		}
	})
}

// The session's observer reports each note's sync to its job: a HEAD behind makes one active, a
// HEAD not behind none, a REFUSE ends it, a REFUSE ahead keeps it for the rewind that follows,
// which queues it as a repair, and a DONE ends it.
func TestSessionRun_ReportsEachSyncToItsJob(t *testing.T) {
	rig := newInkRig(t, nil)
	run := &sessionRun{svc: rig.svc, replicas: rig.replicas, link: namedLink{identity: companionID}}
	run.jobs = newSyncJobs(rig.jobs.tracker, run.describe)
	t.Cleanup(func() { _ = rig.replicas.End() })
	refused, ahead, current, done := link.ID{1}, link.ID{2}, link.ID{3}, link.ID{4}
	run.Opened(current, 4, 4)
	run.Opened(refused, 9, 0)
	run.Refused(refused, link.RefuseNotOffered)
	run.Opened(ahead, 9, 3)
	run.Refused(ahead, link.RefuseAhead)
	if open := rig.jobs.open(); !slices.Equal(open, []string{"active Syncing a notebook 3/9"}) {
		t.Errorf("after the refusals, jobs %q", open)
	}
	run.Rewound(ahead, 0)
	run.Opened(done, 2, 0)
	run.Done(done, 2, 2)
	if open := rig.jobs.open(); !slices.Equal(open, []string{"queued Repairing a notebook"}) {
		t.Errorf("after the rewind and the DONE, jobs %q", open)
	}
}

// The companion says which note and page are live after every listing it sends, changed or not.
// A listener hears that the live note changed when the note or its page is another, or none is
// live any more, and hears nothing when the companion says again what already holds.
func TestSessionRun_ALiveNoteSaidAgainIsNoChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed))
		run := rig.svc.run
		run.svc = rig.svc
		heard := &recordingListener{}
		rig.svc.Subscribe(heard)

		none := link.ID{}
		for _, said := range []struct{ note, page link.ID }{
			{noteID, page(1)}, {noteID, page(1)}, {noteID, page(2)}, {noteID, page(2)}, {none, none}, {none, none},
		} {
			run.Live(said.note, said.page)
		}
		synctest.Wait()

		want := []string{"live page=true held=true", "live page=false held=true", "live none"}
		if got := heard.heard(); !slices.Equal(got, want) {
			t.Errorf("heard %q, want %q", got, want)
		}
	})
}

// A description is of the note at a seq, and who names the note is read from what its tablet
// wrote. While a catch-up to that seq is held but not stored, that is not known, so there is no
// description to send; once it is stored, a note its tablet's user titled is sent no title of
// Sieve's.
func TestInkService_ADescriptionIsSentOnceTheNoteItIsOfIsStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed))
		head := uint32(len(rig.appended) + 1)
		if err := rig.replica.Begin(head); err != nil {
			t.Fatal(err)
		}
		rig.append(noteProperty("named-by", "user"))
		if stored, err := rig.svc.digitalNote(rig.uuid()); err != nil || stored.NotebookMeta().SyncedSeq() >= head {
			t.Fatalf("the catch-up is already stored: %v", err)
		}

		if err := rig.svc.keepDescription(rig.uuid(), head, kitchen); err != nil {
			t.Fatal(err)
		}
		if m, _, ready := rig.svc.descriptionToSend(rig.uuid()); ready {
			t.Errorf("before the catch-up is stored there is a description to send: %+v", m)
		}

		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		m, _, ready := rig.svc.descriptionToSend(rig.uuid())
		if !ready || m.Summary != kitchen.Summary || m.AsOfSeq != head {
			t.Fatalf("once it is stored, the description to send is %+v, ready %v", m, ready)
		}
		if m.Title != "" || m.NamedBy != "" {
			t.Errorf("a note its tablet names is sent title %q named by %q, want neither", m.Title, m.NamedBy)
		}
	})
}

func TestInkService_StopIsPrompt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hold  bool
		ready func(Status) bool
	}{
		{"while a dial is scanning", true, func(st Status) bool { return st.Link.Phase == LinkLooking }},
		{"while a session follows", false, func(st Status) bool { return connected(st) && st.Session.Records == 6 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, inkLog())
				rig.radio.hold.Store(tc.hold)
				rig.enable(linkKey)
				rig.start()
				rig.settled("ready", tc.ready)
				rig.stop()
			})
		})
	}
}

func TestInkService_ARadioThatCannotDialIsQuietOrUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name        string
		err         error
		supported   bool
		dialAgain   bool
		wantProblem string
	}{
		{"no companion in range", errors.New("no companion found"), true, true, ""},
		{"no Bluetooth ink here", fmt.Errorf("bluetooth: %w", radio.ErrBluetoothUnsupported), false, false, ""},
		{"Bluetooth is off", fmt.Errorf("bluetooth: %w", radio.ErrBluetoothOff), true, true, "bluetooth: Bluetooth is off"},
		{"Sieve may not use Bluetooth", fmt.Errorf("bluetooth: %w", radio.ErrBluetoothNotAuthorised), true, true, "bluetooth: Sieve is not authorised to use Bluetooth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, nil)
				rig.radio.fail.Store(&tc.err)
				rig.enable(linkKey)
				rig.start()
				st := rig.settled("dialled once", func(Status) bool { return len(rig.radio.dialled()) == 1 })
				if st.Supported != tc.supported || st.Link.Problem != tc.wantProblem {
					t.Errorf("status %+v", st)
				}
				time.Sleep(rig.svc.redial.base)
				synctest.Wait()
				want := map[bool]int{true: 2, false: 1}[tc.dialAgain]
				if n := len(rig.radio.dialled()); n != want {
					t.Errorf("dialled %d times by the end of the base pause, want %d", n, want)
				}
				rig.stop()
			})
		})
	}
}

func TestInkService_AWrongKeyIsRejectedAndTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkRig(t, inkLog())
		rig.enable(link.Key{9})
		rig.start()
		st := rig.settled("rejected", func(st Status) bool { return st.Link.Problem == ProblemKeyRejected })
		if st.Link.Phase != LinkLooking || len(st.Notes) != 0 {
			t.Errorf("status %+v", st)
		}
		time.Sleep(rig.svc.redial.base)
		rig.settled("tried again after the base pause", func(Status) bool { return len(rig.radio.dialled()) == 2 })
	})
}

func TestInkService_ANewKeyChangesTheSieveIDAndDropsTheLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkRig(t, inkLog())
		rig.enable(linkKey)
		rig.start()
		before := rig.settled("connected", connected)
		if err := rig.svc.NewKey(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(rig.svc.redial.base)
		after := rig.settled("rejected", func(st Status) bool { return st.Link.Problem == ProblemKeyRejected })
		if after.SieveID == before.SieveID || after.Key == before.Key || before.SieveID != linkKey.SieveID() {
			t.Errorf("SieveID %s then %s", before.SieveID, after.SieveID)
		}
		if n := len(rig.radio.dialled()); n != 2 {
			t.Errorf("%d dials", n)
		}
	})
}

func TestRedialPause_DoublesOverRejectionsAndStartsAgain(t *testing.T) {
	const reject, accept, reset = "reject", "accept", "reset"
	for _, tc := range []struct {
		name  string
		steps []string
		want  []time.Duration
	}{
		{"a refusing companion", []string{reject, reject, reject, reject, reject, reject, reject},
			[]time.Duration{1, 2, 4, 8, 16, 30, 30}},
		{"a session that is not rejected", []string{reject, reject, accept, reject}, []time.Duration{1, 2, 1, 1}},
		{"no companion in range", []string{accept, accept}, []time.Duration{1, 1}},
		{"a reset", []string{reject, reject, reject, reset, reject, reject}, []time.Duration{1, 2, 4, 1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := redialPause{base: time.Second, max: 30 * time.Second}
			var got []time.Duration
			for _, step := range tc.steps {
				if step == reset {
					p.reset()
					continue
				}
				got = append(got, p.next(step == reject)/time.Second)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("pauses %v s, want %v s", got, tc.want)
			}
		})
	}
}

// A companion that keeps refusing the key is dialled ever less often, and nothing is invalidated
// while nothing shown changes; a new key starts the pauses again from the base.
func TestInkService_ARefusingCompanionIsDialledLessOftenAndQuietly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkRig(t, inkLog())
		rig.enable(link.Key{9})
		rig.start()
		rig.settled("rejected", func(st Status) bool { return st.Link.Problem == ProblemKeyRejected })
		shown := rig.invalidations.Load()
		time.Sleep((1 + 2 + 4 + 8 + 16 + 30 + 30) * time.Second)
		synctest.Wait()
		if n := rig.invalidations.Load(); n != shown {
			t.Errorf("%d invalidations after seven more refusals, %d after the first", n, shown)
		}
		if st := rig.svc.Status(); st.Link.Problem != ProblemKeyRejected {
			t.Errorf("status %+v", st.Link)
		}
		pauses := func(from time.Time, dials []time.Time) []time.Duration {
			var out []time.Duration
			for _, at := range dials {
				out = append(out, at.Sub(from)/time.Second)
				from = at
			}
			return out
		}
		dialled := rig.radio.dialled()
		if got, want := pauses(dialled[0], dialled[1:]), []time.Duration{1, 2, 4, 8, 16, 30, 30}; !slices.Equal(got, want) {
			t.Errorf("pauses %v s, want %v s", got, want)
		}

		time.Sleep(10 * time.Second)
		renewed := time.Now()
		if err := rig.svc.NewKey(); err != nil {
			t.Fatal(err)
		}
		time.Sleep((1 + 1 + 2) * time.Second)
		synctest.Wait()
		if got, want := pauses(renewed, rig.radio.dialled()[len(dialled):]), []time.Duration{1, 1, 2}; !slices.Equal(got, want) {
			t.Errorf("pauses from the new key %v s, want %v s", got, want)
		}
		rig.stop()
	})
}

// recordingListener keeps every event it hears as a line. With a gate, each call waits on it.
type recordingListener struct {
	gate chan struct{}

	mu     sync.Mutex
	events []string
}

func (l *recordingListener) add(format string, args ...interface{}) {
	if l.gate != nil {
		<-l.gate
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, fmt.Sprintf(format, args...))
}

func (l *recordingListener) heard() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *recordingListener) LinkChanged(s LinkState) { l.add("link %s", s.Phase) }
func (l *recordingListener) RecordCommitted(container string, note link.ID, rec link.Record) {
	l.add("record %d held=%t", rec.Seq, container != "" && note == noteID)
}
func (l *recordingListener) LiveInk(records []link.LiveRecord) { l.add("ink %d", len(records)) }
func (l *recordingListener) LogRestarted(container string, note link.ID) {
	l.add("restarted held=%t", container != "" && note == noteID)
}
func (l *recordingListener) LiveChanged(live LiveNote) {
	if live == (LiveNote{}) {
		l.add("live none")
		return
	}
	l.add("live page=%t held=%t", live.Note == noteID && live.Page == page(1), live.Container != "")
}

func TestInkService_ListenersHearEventsInOrderAndASlowOneStallsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records[:2])
		if err := rig.sync(); err != nil {
			t.Fatal(err)
		}
		rig.svc = rig.newService()
		rig.companion.SetRecords(records)
		rig.companion.Live = true
		rig.companion.Ink = []byte{byte(link.LiveClock), 1, 0, 0, 0, 0x10, 0x27}
		ours, slow := &recordingListener{}, &recordingListener{gate: make(chan struct{})}
		t.Cleanup(func() { close(slow.gate) })
		rig.svc.Subscribe(ours)
		rig.svc.Subscribe(slow)
		rig.enable(linkKey)
		rig.start()
		rig.settled("caught up", func(st Status) bool { return connected(st) && st.Session.Records == len(records)-2 })
		if live := rig.svc.Live(); live.Note != noteID || live.Page != page(1) || live.Container == "" {
			t.Errorf("live while the companion shows the note: %+v", live)
		}
		if err := rig.svc.Delete(rig.svc.Live().Container); !errors.Is(err, ErrStillOffered) {
			t.Errorf("deleting the live note: %v", err)
		}
		late := &recordingListener{}
		rig.svc.Subscribe(late)
		rig.stop()
		if live := rig.svc.Live(); live != (LiveNote{}) {
			t.Errorf("live after the session ended: %+v", live)
		}
		lateWant := []string{"live page=true held=true", "live none", "link off"}
		synctest.Wait()
		if got := late.heard(); strings.Join(got, "\n") != strings.Join(lateWant, "\n") {
			t.Errorf("a listener subscribed while live heard %v, want %v", got, lateWant)
		}

		want := []string{"link looking", "link connected", "live page=true held=true", "ink 1"}
		for _, r := range records[2:] {
			want = append(want, fmt.Sprintf("record %d held=true", r.Seq))
		}
		want = append(want, "live none", "link off")
		if got := ours.heard(); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("heard\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		rig.svc.Unsubscribe(ours)
		if err := rig.svc.Start(); err != nil {
			t.Fatal(err)
		}
		rig.settled("connected again", connected)
		rig.stop()
		synctest.Wait()
		if got := len(ours.heard()); got != len(want) {
			t.Errorf("an unsubscribed listener heard %d more events", got-len(want))
		}
	})
}

// A replica the companion disowns is heard as the note's log restarting, and the log synced again
// in its place, a first log published, as a restart again with no record of it heard one by one.
func TestInkService_ARewoundReplicaIsHeardAsARestartedLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records[:2])
		if err := rig.sync(); err != nil {
			t.Fatal(err)
		}
		rig.svc = rig.newService()
		rig.companion.SetRecords(records)
		rig.companion.CorruptHead = true
		heard := &recordingListener{}
		rig.svc.Subscribe(heard)
		rig.enable(linkKey)
		rig.start()
		count := func() (restarts, committed int) {
			for _, e := range heard.heard() {
				restarts += strings.Count(e, "restarted held=true")
				committed += strings.Count(e, "record ")
			}
			return restarts, committed
		}
		rig.settled("set aside and caught up again", func(st Status) bool {
			return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
		})
		rig.stop()
		if restarts, committed := count(); restarts != 2 || committed != 0 {
			t.Errorf("heard %v, want the set-aside and the new log each heard as a restart", heard.heard())
		}
		if !rig.jobs.seenLine("active Repairing ") || len(rig.jobs.open()) != 0 {
			t.Errorf("the refill was not a repair job that ended: %q", rig.jobs.all())
		}
	})
}

// A view whose replay of a note's published log ends short of the seq the note's face states,
// with the tablet connected, has the log rewound to its last good record and the rest synced
// again: the damaged file is kept aside, the tablet is asked from that record, the note is heard
// as restarted and then each record refilled, and the log ends as the tablet's, byte for byte.
func TestInkService_AnOpenNoteFindingItsLogShortHasItRewoundAndRefilled(t *testing.T) {
	records := strokesLog(4)
	for _, d := range logDamages {
		t.Run(d.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, records)
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				rig.opens()
				c := rig.notebook()
				damaged := d.damage(t, records)
				rig.writeLog(c, damaged)
				rig.svc = rig.newService()
				heard := &recordingListener{}
				rig.enable(linkKey)
				rig.start()
				rig.settled("connected", connected)
				rig.svc.Subscribe(heard)
				note, err := NewOpenNotes(rig.svc).Open(c.UUID(), "socket")
				if err != nil {
					t.Fatal(err)
				}
				var answered uint32
				if err := note.AnswerPage(page(1), nil, func(a PageAnswer) error { answered = a.Seq; return nil }, nil); err != nil {
					t.Fatal(err)
				}
				if answered != d.good {
					t.Errorf("answered at %d, want the short replay's %d", answered, d.good)
				}
				synctest.Wait()
				if got := rig.assetOrNil(c, StrokesKey); !bytes.Equal(got, jsonlOf(t, records)) {
					t.Errorf("the log is %q, not the companion's", got)
				}
				want := []string{"restarted held=true"}
				for _, r := range records[d.good:] {
					want = append(want, fmt.Sprintf("record %d held=true", r.Seq))
				}
				if got := heard.heard(); !slices.Equal(got, want) {
					t.Errorf("heard %v, want %v", got, want)
				}
				rig.stop()
				if got := rig.opens(); len(got) != 1 || got[0] != d.good {
					t.Errorf("OPENs asked from %v, want %d", got, d.good)
				}
				rig.expectAside(rig.expectHeld(records), damaged)
				if !rig.jobs.seenLine("active Repairing ", fmt.Sprintf("%d/%d", d.good, len(records))) {
					t.Errorf("the refill was no repair job from %d: %q", d.good, rig.jobs.all())
				}
			})
		})
	}
}

// Resync sets a note's log aside and syncs it again from its first record while its tablet is
// connected and lists it: the old log is kept aside, the tablet is asked from 0, the note is heard
// as restarted twice — at the rewind and at the new log's publish — and the log ends as the
// tablet's. A note whose tablet is not connected, or does not list it, is ErrNotOffered.
func TestInkService_ResyncSyncsANoteAgainFromItsFirstRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records)
		if err := rig.sync(); err != nil {
			t.Fatal(err)
		}
		rig.opens()
		c := rig.notebook()
		rig.svc = rig.newService()
		if err := rig.svc.Resync(c.UUID()); !errors.Is(err, ErrNotOffered) {
			t.Errorf("Resync with no tablet: %v", err)
		}
		unlisted, err := rig.notebooks.Create(NewLoggedNotebook(NewHeaderFold(""),
			Provenance{Companion: companionID, SourceID: link.ID{0xfe, 15: 1}}).Born)
		if err != nil {
			t.Fatal(err)
		}
		heard := &recordingListener{}
		rig.enable(linkKey)
		rig.start()
		rig.settled("connected", connected)
		rig.svc.Subscribe(heard)
		if err := rig.svc.Resync(unlisted.UUID()); !errors.Is(err, ErrNotOffered) {
			t.Errorf("Resync of a note the tablet does not list: %v", err)
		}
		if err := rig.svc.Resync(c.UUID()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := rig.assetOrNil(c, StrokesKey); !bytes.Equal(got, jsonlOf(t, records)) {
			t.Errorf("the log is %q, not the companion's", got)
		}
		if got, want := heard.heard(), []string{"restarted held=true", "restarted held=true"}; !slices.Equal(got, want) {
			t.Errorf("heard %v, want %v", got, want)
		}
		rig.stop()
		if got := rig.opens(); len(got) != 1 || got[0] != 0 {
			t.Errorf("OPENs asked from %v, want 0", got)
		}
		rig.expectAside(rig.expectHeld(records), jsonlOf(t, records))
		if !rig.jobs.seenLine("queued Resyncing ") || !rig.jobs.seenLine("active Resyncing ", "in "+c.UUID()) || len(rig.jobs.open()) != 0 {
			t.Errorf("the Resync was not a job that ended: %q", rig.jobs.all())
		}
		if rig.jobs.seenLine("Resyncing a notebook") {
			t.Errorf("the note lost its name while it was synced again: %q", rig.jobs.all())
		}
	})
}

// A catch-up's records are heard when it is published, not as they arrive: after everything
// heard before the DONE, a first log as the log restarting and records onto a published log as
// committed, in order.
func TestInkService_ACatchUpIsHeardWhenItIsPublished(t *testing.T) {
	records := inkLog()
	for _, tc := range []struct {
		name   string
		synced int
		want   []string
	}{
		{"a note's first log", 0, []string{"restarted held=true"}},
		{"records onto a published log", 2, []string{"record 3 held=true", "record 4 held=true", "record 5 held=true", "record 6 held=true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, records[:tc.synced])
				if tc.synced > 0 {
					if err := rig.sync(); err != nil {
						t.Fatal(err)
					}
				}
				heard := &recordingListener{}
				rig.svc.Subscribe(heard)
				run := &sessionRun{svc: rig.svc, replicas: rig.replicas, link: namedLink{identity: companionID}}
				opened, err := rig.replicas.Open(noteID)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = rig.replicas.End() })
				if err := opened.Begin(uint32(len(records))); err != nil {
					t.Fatal(err)
				}
				for _, rec := range records[tc.synced:] {
					body, _ := rec.Body()
					if err := opened.Append(rec, body); err != nil {
						t.Fatal(err)
					}
					run.Committed(noteID, rec)
				}
				rig.svc.publish(func(l Listener) { l.LinkChanged(LinkState{Phase: LinkConnected}) })
				if err := opened.Settle(); err != nil {
					t.Fatal(err)
				}
				run.Done(noteID, uint32(len(records)), len(records)-tc.synced)
				want := append([]string{"link connected"}, tc.want...)
				synctest.Wait()
				if got := heard.heard(); !slices.Equal(got, want) {
					t.Errorf("heard %v, want %v", got, want)
				}
			})
		})
	}
}

// The views of ink are told when the link is looking, when it connects and when the catch-up is
// over; within the catch-up a record is told only once the throttle since the last telling has
// passed, so with the service's own throttle, and no time passing, none is; with none, each is,
// and the first log published.
func TestInkService_InvalidatesOnChangesAndThrottlesTheCatchUp(t *testing.T) {
	records := strokesLog(50)
	for _, tc := range []struct {
		name      string
		throttled bool
		want      int32
	}{
		{"throttled", true, 3},
		{"unthrottled", false, 3 + int32(len(records)) + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, records)
				if !tc.throttled {
					rig.svc.throttle = 0
				}
				rig.enable(linkKey)
				rig.start()
				rig.settled("caught up", func(st Status) bool { return connected(st) && st.Session.Records == len(records) })
				if n := rig.invalidations.Load(); n != tc.want {
					t.Errorf("%d invalidations, want %d", n, tc.want)
				}
				before := rig.invalidations.Load()
				rig.stop()
				if rig.invalidations.Load() == before {
					t.Error("stopping did not invalidate")
				}
			})
		})
	}
}

func TestInkService_ExportsAHeldPageInTheExportShape(t *testing.T) {
	records := inkLog()
	rig := newInkRig(t, records)
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	rig.svc = rig.newService()
	c := rig.notebook()
	exported, err := rig.svc.ExportPage(c.UUID(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ReadStrokeBasedNote(c.UUID(), rig.asset(c, StrokesKey)).ExportPage(1)
	if err != nil || !bytes.Equal(exported, want) {
		t.Errorf("exported %s, want %s (%v)", exported, want, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(exported))
	decoder.DisallowUnknownFields()
	var shape protocol.InkPageExport
	if err := decoder.Decode(&shape); err != nil {
		t.Fatalf("not the published shape: %v", err)
	}
	if shape.Note.ID != noteID.String() || len(shape.Strokes) != 1 || shape.Strokes[0].Points[0].X != offSheet.X {
		t.Errorf("exported %+v", shape)
	}
	for _, tc := range []struct {
		name string
		uuid string
		page int
	}{
		{"an unknown container", "0199aaaa-0000-7000-8000-000000000000", 0},
		{"a page out of range", c.UUID(), 2},
		{"a negative page", c.UUID(), -1},
	} {
		if _, err := rig.svc.ExportPage(tc.uuid, tc.page); !errors.Is(err, ErrNoSuchPage) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// logsFunc is a noteLogs that answers with a function, which it also calls to find that a
// container is a note, keeps no page's log, knows no seq a log stands at, and rewinds nothing.
type logsFunc func(uuid string) ([]byte, error)

func (f logsFunc) noteLog(uuid string) ([]byte, error)         { return f(uuid) }
func (f logsFunc) pageLog(string, link.ID) (pageLogRead, bool) { return pageLogRead{}, false }
func (f logsFunc) stands(string) (uint32, bool)                { return 0, false }
func (f logsFunc) rewind(string) error                         { return nil }
func (f logsFunc) exists(uuid string) error                    { _, err := f(uuid); return err }

// wholeLogs is the noteLogs of an InkService that keeps no page's log, so every page is answered
// from the whole log.
type wholeLogs struct{ *InkService }

func (wholeLogs) pageLog(string, link.ID) (pageLogRead, bool) { return pageLogRead{}, false }

// logReadsStore is a store that counts the reads of every notebook's log.
type logReadsStore struct {
	store.Store
	reads atomic.Int32
}

func (s *logReadsStore) LoadAsset(category store.Category, uuid, key string) (store.AssetStorable, error) {
	asset, err := s.Store.LoadAsset(category, uuid, key)
	if err != nil || key != StrokesKey {
		return asset, err
	}
	return logReadsAsset{AssetStorable: asset, reads: &s.reads}, nil
}

// logReadsAsset is a notebook's log whose every read is counted.
type logReadsAsset struct {
	store.AssetStorable
	reads *atomic.Int32
}

func (a logReadsAsset) Body() []byte {
	a.reads.Add(1)
	return a.AssetStorable.Body()
}

// pageLogRig is a note synced from records, as a Sieve started again over its disk holds it: a
// service over a store counting the reads of the note's log, with its page logs brought to that
// log when brought, and replicas of the companion's notes that keep every append in their queue
// until they end.
type pageLogRig struct {
	*inkRig
	reads   *logReadsStore
	counted *InkService
	session *NoteReplicas
	uuid    string
}

func newPageLogRig(t *testing.T, records []link.Record, brought bool) *pageLogRig {
	t.Helper()
	rig := &pageLogRig{inkRig: newInkRig(t, records)}
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	rig.uuid = rig.notebook().UUID()
	rig.reads = &logReadsStore{Store: reopenStore(t, rig.st)}
	notebooks, err := services.NewNotebookService(rig.reads, block.NewNotebookCodec())
	if err != nil {
		t.Fatal(err)
	}
	logs := NewPageLogs(notebooks)
	if brought {
		logs.Reconcile()
	}
	rig.counted = NewInkService(rig.state, notebooks, rig.staging, logs, nil, nil, nil)
	rig.session = NewNoteReplicas(notebooks, rig.staging, logs, companionID)
	rig.session.flushBytes, rig.session.flushAfter = 1<<30, time.Hour
	t.Cleanup(func() { _ = rig.session.End() })
	return rig
}

// replica is the note's replica, open in a session of the counted service.
func (rig *pageLogRig) replica() *NoteReplica {
	rig.t.Helper()
	opened, err := rig.session.Open(noteID)
	if err != nil {
		rig.t.Fatal(err)
	}
	rig.counted.mu.Lock()
	rig.counted.run = &sessionRun{replicas: rig.session, link: namedLink{identity: companionID}}
	rig.counted.mu.Unlock()
	return opened.(*NoteReplica)
}

// follow appends records to the note's replica, numbered on from its cursor.
func (rig *pageLogRig) follow(records ...link.Record) {
	rig.t.Helper()
	r := rig.replica()
	for _, rec := range records {
		rec.Seq = r.Cursor().Seq + 1
		body, err := rec.Body()
		if err == nil {
			err = r.Append(rec, body)
		}
		if err != nil {
			rig.t.Fatalf("Append seq %d: %v", rec.Seq, err)
		}
	}
}

// standingLogs is a noteLogs over one log known to stand at at, counting the rewinds asked of it.
type standingLogs struct {
	mu      sync.Mutex
	log     []byte
	at      uint32
	rewinds int
}

func (l *standingLogs) noteLog(string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.log, nil
}

func (l *standingLogs) pageLog(string, link.ID) (pageLogRead, bool) { return pageLogRead{}, false }
func (l *standingLogs) exists(string) error                         { return nil }

func (l *standingLogs) stands(string) (uint32, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.at, true
}

func (l *standingLogs) rewind(string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rewinds++
	return nil
}

// set makes the log log, standing at at.
func (l *standingLogs) set(log []byte, at uint32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.log, l.at = log, at
}

// openNotesOver holds notes open over a log source that answers every container with log.
func openNotesOver(t *testing.T, log []link.Record) *OpenNotes {
	jsonl := jsonlOf(t, log)
	return &OpenNotes{logs: logsFunc(func(string) ([]byte, error) { return jsonl, nil }), notes: map[string]*OpenNote{}}
}

// pageView is a page as a lens holds it: changes heard before the answer are held, then the
// answer's strokes and every change above the answer's seq, changes at or below it dropped.
type pageView struct {
	answered bool
	held     []StrokeChange
	seq      uint32
	strokes  []string
}

func (v *pageView) answer(t *testing.T, export []byte, seq uint32) {
	t.Helper()
	var page protocol.InkPageExport
	if err := json.Unmarshal(export, &page); err != nil {
		t.Fatal(err)
	}
	v.answered, v.seq, v.strokes = true, seq, nil
	for _, s := range page.Strokes {
		v.strokes = append(v.strokes, s.ID)
	}
	held := v.held
	v.held = nil
	for _, c := range held {
		v.take(c)
	}
}

func (v *pageView) take(c StrokeChange) {
	if !v.answered {
		v.held = append(v.held, c)
		return
	}
	if c.Seq <= v.seq {
		return
	}
	if c.Added != nil {
		v.strokes = append(v.strokes, c.Added.Stroke.String())
		return
	}
	v.strokes = slices.DeleteFunc(v.strokes, func(id string) bool { return id == c.Removed.String() })
}

// strokeIDs are the ids of a replay's strokes on its page at index i.
func strokeIDs(n *StrokeBasedNote, i int) []string {
	var ids []string
	for _, s := range n.Strokes(i) {
		ids = append(ids, s.Stroke.String())
	}
	return ids
}

// A page is answered with the strokes the published log puts on it and the seq that log reaches:
// the asset when no session holds the note, the open replica's asset and queue while it follows,
// and the asset alone while it catches up, whose records are not yet published.
func TestOpenNotes_AnswerAPageAtTheSeqItsPublishedLogReaches(t *testing.T) {
	records := inkLog()
	for _, tc := range []struct {
		name string
		// synced is how many records a finished session published; the rest are appended to the
		// note's replica, open in a session, and written to neither the asset nor staging.
		synced int
		// catchUp appends the rest as a catch-up to the companion's head.
		catchUp bool
		// seen is how many records the answers stand on.
		seen int
	}{
		{"from the asset", len(records), false, len(records)},
		{"from a following replica's unwritten queue", 4, false, len(records)},
		{"from the published log while the replica catches up", 4, true, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newInkRig(t, records[:tc.synced])
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			uuid := rig.notebook().UUID()
			if tc.synced < len(records) {
				rig.replicas.flushBytes, rig.replicas.flushAfter = 1<<30, time.Hour
				opened, err := rig.replicas.Open(noteID)
				if err != nil {
					t.Fatal(err)
				}
				if tc.catchUp {
					if err := opened.Begin(uint32(len(records))); err != nil {
						t.Fatal(err)
					}
				}
				for _, rec := range records[tc.synced:] {
					body, _ := rec.Body()
					if err := opened.Append(rec, body); err != nil {
						t.Fatal(err)
					}
				}
				t.Cleanup(func() { _ = rig.replicas.End() })
				if got := rig.asset(rig.notebook(), StrokesKey); !bytes.Equal(got, jsonlOf(t, records[:tc.synced])) {
					t.Fatalf("the asset holds %q", got)
				}
				rig.svc.mu.Lock()
				rig.svc.run = &sessionRun{replicas: rig.replicas, link: namedLink{identity: companionID}}
				rig.svc.mu.Unlock()
			}
			if got := rig.svc.notebookNow(uuid).NotebookMeta().SyncedSeq(); got != uint32(tc.seen) {
				t.Errorf("the notebook's facts stand at %v", got)
			}
			notes := NewOpenNotes(rig.svc)
			note, err := notes.Open(uuid, "socket")
			if err != nil {
				t.Fatal(err)
			}
			replay := ReadStrokeBasedNote(uuid, jsonlOf(t, records[:tc.seen]))
			for i, p := range replay.Pages() {
				var view pageView
				if err := note.AnswerPage(p.ID, nil, func(a PageAnswer) error { view.answer(t, a.Export, a.Seq); return nil }, nil); err != nil {
					t.Fatal(err)
				}
				if view.seq != uint32(tc.seen) || fmt.Sprint(view.strokes) != fmt.Sprint(strokeIDs(replay, i)) {
					t.Errorf("page %d answered at seq %d with %v, want seq %d with %v", i, view.seq, view.strokes, tc.seen, strokeIDs(replay, i))
				}
			}
			if !notes.Holds(uuid) {
				t.Error("the note is not held")
			}
		})
	}
}

// A container that is no Digital Note, and a page the note does not have, are ErrNoSuchPage; any
// page of a note with no published log is ErrSyncing, and the note stays held.
func TestOpenNotes_RefuseWhatIsNoDigitalNotePage(t *testing.T) {
	rig := newInkRig(t, inkLog())
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	notes := NewOpenNotes(rig.svc)
	unknown := "0199aaaa-0000-7000-8000-000000000000"
	if _, err := notes.Open(unknown, "socket"); !errors.Is(err, ErrNoSuchPage) || notes.Holds(unknown) {
		t.Errorf("an unknown container: %v, held %t", err, notes.Holds(unknown))
	}
	note, err := notes.Open(rig.notebook().UUID(), "socket")
	if err != nil {
		t.Fatal(err)
	}
	called := false
	if err := note.AnswerPage(page(9), nil, func(PageAnswer) error { called = true; return nil }, nil); !errors.Is(err, ErrNoSuchPage) || called {
		t.Errorf("an absent page: %v, answered %t", err, called)
	}
	empty, err := rig.notebooks.Create(NewLoggedNotebook(NewHeaderFold(""), Provenance{Companion: companionID}).Born)
	if err != nil {
		t.Fatal(err)
	}
	syncing, err := notes.Open(empty.UUID(), "socket")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []link.ID{page(1), {}} {
		if err := syncing.AnswerPage(p, nil, func(PageAnswer) error { called = true; return nil }, nil); !errors.Is(err, ErrSyncing) || called {
			t.Errorf("page %s of a note with no published log: %v, answered %t", p, err, called)
		}
	}
	if !notes.HeldBy(empty.UUID(), "socket") {
		t.Error("a note refused as syncing is not held")
	}
}

// Each committed record hands out the stroke change the replay says it made, once.
func TestOpenNote_CommitHandsOutEachStrokeChangeOnce(t *testing.T) {
	base := logOf(header("n"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
		pageAdd(page(2), 1, nil, link.BoundsFixed), pageRemove(page(2)))
	at := func(seq int, r link.Record) link.Record { r.Seq = uint32(seq); return r }
	next := func(r link.Record) link.Record { return at(len(base)+1, r) }
	for _, tc := range []struct {
		name string
		rec  link.Record
		want string
	}{
		{"a new stroke", next(strokeAdd(page(1), stroke(2))), "6 add p1 s2"},
		{"a present stroke added again", next(strokeAdd(page(1), stroke(1))), ""},
		{"a stroke removed", next(strokeRemove(page(1), stroke(1))), "6 remove p1 s1"},
		{"an absent stroke removed", next(strokeRemove(page(1), stroke(9))), ""},
		{"a stroke on a removed page", next(strokeAdd(page(2), stroke(2))), ""},
		{"a page added", next(pageAdd(page(3), 2, nil, link.BoundsFixed)), ""},
		{"a note-header", next(header("again")), ""},
		{"a record already held", at(len(base), strokeAdd(page(1), stroke(2))), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			note, err := openNotesOver(t, base).Open("c", "socket")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			record := func(c StrokeChange) {
				if c.Added != nil {
					got = append(got, fmt.Sprintf("%d add p%x s%x", c.Seq, c.Page[15]-0x10, c.Added.Stroke[15]-0x40))
				} else {
					got = append(got, fmt.Sprintf("%d remove p%x s%x", c.Seq, c.Page[15]-0x10, c.Removed[15]-0x40))
				}
			}
			note.Commit(tc.rec, record)
			note.Commit(tc.rec, record)
			if strings.Join(got, ",") != tc.want {
				t.Errorf("changes %q, want %q", got, tc.want)
			}
		})
	}
}

// A note whose replay ends short of where its log is known to stand — found by a page answered,
// by a record committed past a gap, or by a kept drawing made of that log — asks for one rewind
// and takes no record until it is restarted; restarted, it stands where the rewound log does and
// takes the records that follow it.
func TestOpenNote_AShortLogIsRewoundOnceAndTakesNothingUntilRestarted(t *testing.T) {
	records := strokesLog(5)
	published := records[:6]
	for _, d := range logDamages {
		for _, tc := range []struct {
			name string
			// find brings the note to replay its log.
			find func(t *testing.T, note *OpenNote, logs *standingLogs)
		}{
			{"by a page answered", func(t *testing.T, note *OpenNote, _ *standingLogs) {
				if err := note.AnswerPage(page(1), nil, func(PageAnswer) error { return nil }, nil); err != nil {
					t.Fatal(err)
				}
			}},
			{"by a record past a gap", func(t *testing.T, note *OpenNote, _ *standingLogs) {
				note.Commit(records[6], func(StrokeChange) { t.Error("a record was taken by a short note") })
			}},
			{"by a kept drawing made of the short log", func(t *testing.T, note *OpenNote, logs *standingLogs) {
				log, _ := logs.noteLog("c")
				cursor, _ := NewStrokeBasedNote("c").Read(log)
				key := logKey{sum: sha256.Sum256(log), length: len(log), seq: cursor.Seq}
				var got PageAnswer
				kept := func() ([]byte, string) { return []byte("<svg/>"), key.String() }
				if err := note.AnswerPage(page(1), kept, func(a PageAnswer) error { got = a; return nil }, nil); err != nil {
					t.Fatal(err)
				}
				if got.Drawing != nil {
					t.Error("a kept drawing short of the log's seq was the answer")
				}
			}},
		} {
			t.Run(d.name+" "+tc.name, func(t *testing.T) {
				logs := &standingLogs{log: d.damage(t, published), at: uint32(len(published))}
				notes := &OpenNotes{logs: logs, notes: map[string]*OpenNote{}}
				note, err := notes.Open("c", "socket")
				if err != nil {
					t.Fatal(err)
				}
				tc.find(t, note, logs)
				var changes int
				count := func(StrokeChange) { changes++ }
				note.Commit(records[6], count)
				note.Commit(records[d.good], count)
				if err := note.AnswerPage(page(1), nil, func(PageAnswer) error { return nil }, nil); err != nil {
					t.Fatal(err)
				}
				if logs.rewinds != 1 || changes != 0 {
					t.Fatalf("%d rewinds and %d changes while short, want 1 and 0", logs.rewinds, changes)
				}
				logs.set(jsonlOf(t, records[:d.good]), d.good)
				notes.Restart("c", func([]string) {})
				var view pageView
				if err := note.AnswerPage(page(1), nil, func(a PageAnswer) error { view.answer(t, a.Export, a.Seq); return nil }, nil); err != nil {
					t.Fatal(err)
				}
				note.Commit(records[d.good], view.take)
				if view.seq != d.good || len(view.strokes) != int(d.good)-1 || logs.rewinds != 1 {
					t.Errorf("restarted: answered at %d holding %d strokes, %d rewinds", view.seq, len(view.strokes), logs.rewinds)
				}
			})
		}
	}
}

// A consumer holding an answer and taking every change above its seq holds the replay of the
// whole log, whichever side of the answer each record is committed on: before the log is read but
// heard after, while the answer is being sent, or after.
func TestOpenNote_AStrokeCommittedAroundAnAnswerIsNeitherLostNorDoubled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := strokesLog(3)
		inLog := records[:4]
		notes := &OpenNotes{logs: logsFunc(func(string) ([]byte, error) { return jsonlOf(t, inLog), nil }), notes: map[string]*OpenNote{}}
		note, err := notes.Open("c", "socket")
		if err != nil {
			t.Fatal(err)
		}
		var view pageView
		var mu sync.Mutex
		take := func(_ []string, c StrokeChange) {
			mu.Lock()
			defer mu.Unlock()
			view.take(c)
		}
		sent := make(chan struct{})
		err = note.AnswerPage(page(1), nil, func(a PageAnswer) error {
			mu.Lock()
			view.answer(t, a.Export, a.Seq)
			mu.Unlock()
			// The record before the answer is heard only now; the next is committed while it is sent.
			go func() {
				notes.Commit("c", records[3], take)
				notes.Commit("c", records[4], take)
				close(sent)
			}()
			return nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-sent:
		case <-time.After(5 * time.Second):
			t.Fatal("the commits never ran")
		}
		notes.Commit("c", records[4], take)
		want := strokeIDs(ReadStrokeBasedNote("c", jsonlOf(t, records)), 0)
		if fmt.Sprint(view.strokes) != fmt.Sprint(want) {
			t.Errorf("the consumer holds %v, want %v", view.strokes, want)
		}
	})
}

// A restarted note replays its log as it now stands, answers from it, and takes the new log's
// records from the seq it reaches; send runs once, and a note not held is not restarted.
func TestOpenNote_ARestartedNoteAnswersFromTheNewLog(t *testing.T) {
	old := strokesLog(4)
	fresh := logOf(header("Again"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(7)), strokeAdd(page(1), stroke(8)))
	served := old
	notes := &OpenNotes{logs: logsFunc(func(string) ([]byte, error) { return jsonlOf(t, served), nil }), notes: map[string]*OpenNote{}}
	note, err := notes.Open("c", "socket")
	if err != nil {
		t.Fatal(err)
	}
	served = fresh[:3]
	var sent int
	notes.Restart("c", func([]string) { sent++ })
	notes.Restart("other", func([]string) { sent++ })
	var view pageView
	if err := note.AnswerPage(page(1), nil, func(a PageAnswer) error { view.answer(t, a.Export, a.Seq); return nil }, nil); err != nil {
		t.Fatal(err)
	}
	note.Commit(fresh[3], view.take)
	if want := strokeIDs(ReadStrokeBasedNote("c", jsonlOf(t, fresh)), 0); sent != 1 || view.seq != 3 || fmt.Sprint(view.strokes) != fmt.Sprint(want) {
		t.Errorf("sent %d; answered at seq %d holding %v, want seq 3 then %v", sent, view.seq, view.strokes, want)
	}
}

// A note is registered before its log is read, so a record committed during the read reaches it.
func TestOpenNotes_ARecordCommittedWhileTheLogIsReadReachesTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := strokesLog(3)
		changes := make(chan StrokeChange, 1)
		var notes *OpenNotes
		notes = &OpenNotes{logs: logsFunc(func(uuid string) ([]byte, error) {
			go notes.Commit(uuid, records[4], func(_ []string, c StrokeChange) { changes <- c })
			return jsonlOf(t, records[:4]), nil
		}), notes: map[string]*OpenNote{}}
		if _, err := notes.Open("c", "socket"); err != nil {
			t.Fatal(err)
		}
		select {
		case c := <-changes:
			if c.Seq != 5 || c.Added == nil {
				t.Errorf("change %+v", c)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the record committed during the read was lost")
		}
	})
}

// Records for a container whose note is not held, or no longer is, reach nothing.
func TestOpenNotes_HoldNothingUnaskedAndReleaseWhatWasAsked(t *testing.T) {
	records := strokesLog(2)
	notes := openNotesOver(t, records[:3])
	var changes int
	count := func([]string, StrokeChange) { changes++ }
	notes.Commit("c", records[3], count)
	if notes.Holds("c") || changes != 0 {
		t.Fatalf("an unasked note: held %t, %d changes", notes.Holds("c"), changes)
	}
	if _, err := notes.Open("c", "socket"); err != nil {
		t.Fatal(err)
	}
	notes.Release("c", "socket")
	notes.Commit("c", records[3], count)
	if notes.Holds("c") || changes != 0 {
		t.Errorf("a released note: held %t, %d changes", notes.Holds("c"), changes)
	}
}

// Each change reaches every holder of the note once, and a holder that is answered after a change
// it heard while waiting takes the page at that change's seq and drops the change, so both hold the
// replay of the whole log. A note stops being held when its last holder releases it.
func TestOpenNotes_EveryHolderTakesEachChangeOnceAtItsOwnSeq(t *testing.T) {
	records := strokesLog(3)
	served := records[:3]
	notes := &OpenNotes{logs: logsFunc(func(string) ([]byte, error) { return jsonlOf(t, served), nil }), notes: map[string]*OpenNote{}}
	views := map[string]*pageView{"note": {}, "live": {}}
	heard := map[string]int{}
	take := func(holders []string, c StrokeChange) {
		for _, h := range holders {
			heard[h]++
			views[h].take(c)
		}
	}
	answer := func(holder string) {
		t.Helper()
		note, err := notes.Open("c", holder)
		if err != nil {
			t.Fatal(err)
		}
		if err := note.AnswerPage(page(1), nil, func(a PageAnswer) error { views[holder].answer(t, a.Export, a.Seq); return nil }, nil); err != nil {
			t.Fatal(err)
		}
	}
	answer("note")
	notes.Commit("c", records[3], take)
	if _, err := notes.Open("c", "live"); err != nil {
		t.Fatal(err)
	}
	notes.Commit("c", records[4], take)
	answer("live")
	if views["note"].seq != 3 || views["live"].seq != 5 || heard["note"] != 2 || heard["live"] != 1 {
		t.Errorf("answered at seqs %d and %d; heard %v", views["note"].seq, views["live"].seq, heard)
	}
	want := fmt.Sprint(strokeIDs(ReadStrokeBasedNote("c", jsonlOf(t, records)), 0))
	for holder, view := range views {
		if fmt.Sprint(view.strokes) != want {
			t.Errorf("%s holds %v, want %v", holder, view.strokes, want)
		}
	}
	var restarted []string
	notes.Restart("c", func(holders []string) { restarted = holders })
	if fmt.Sprint(restarted) != "[note live]" {
		t.Errorf("restart told %v", restarted)
	}
	notes.Release("c", "note")
	if !notes.Holds("c") || notes.HeldBy("c", "note") || !notes.HeldBy("c", "live") {
		t.Errorf("after the note's socket let go: held %t, by note %t, by live %t", notes.Holds("c"), notes.HeldBy("c", "note"), notes.HeldBy("c", "live"))
	}
	notes.ReleaseAll("live")
	if notes.Holds("c") {
		t.Error("a note nobody holds is still held")
	}
}

// A page answered from its own log is answered exactly as the whole log answers it — the same seq,
// key, export or drawing, and error — after which the note keeps a drawing of any page it holds and
// takes the next record as a replayed one does; and it reads nothing of the notebook's log. Where
// the page's log cannot be shown to stand where the whole log does, the page is answered from the
// whole log.
func TestOpenNotes_AnswerAPageFromItsOwnLogAsTheWholeLogDoes(t *testing.T) {
	stored := logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(2), offSheet), noteProperty("x.later", "a"),
		pageRemove(page(2)), strokeAdd(page(1), stroke(3)), pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(4)))
	rewind := func(seq uint32, follow bool) func(*testing.T, *pageLogRig) {
		return func(t *testing.T, rig *pageLogRig) {
			r := rig.replica()
			if err := r.Rewind(seq); err != nil {
				t.Fatal(err)
			}
			if follow {
				if err := r.Begin(seq); err != nil {
					t.Fatal(err)
				}
				rig.follow(strokeAdd(page(1), stroke(5)))
			}
		}
	}
	for _, tc := range []struct {
		name      string
		unbrought bool
		setup     func(*testing.T, *pageLogRig)
		// drawn is how many records of the log a drawing of page(1) was kept at; 0 keeps none.
		drawn       int
		fromPageLog bool
	}{
		{name: "from the stored log", fromPageLog: true},
		{name: "with a stroke on the page unwritten", fromPageLog: true,
			setup: func(_ *testing.T, rig *pageLogRig) { rig.follow(strokeAdd(page(1), stroke(5))) }},
		{name: "with a stroke on another page unwritten", fromPageLog: true,
			setup: func(_ *testing.T, rig *pageLogRig) { rig.follow(strokeAdd(page(2), stroke(5))) }},
		{name: "with strokes unwritten after a note-level record", fromPageLog: true, setup: func(_ *testing.T, rig *pageLogRig) {
			rig.follow(noteProperty("x.later", "b"), strokeAdd(page(1), stroke(5)), strokeRemove(page(2), stroke(4)))
		}},
		{name: "with the page removed and added back", fromPageLog: true, setup: func(_ *testing.T, rig *pageLogRig) {
			rig.follow(pageRemove(page(1)), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(5)))
		}},
		{name: "after a rewind", fromPageLog: true, setup: rewind(8, true)},
		{name: "with a drawing kept at the key the log stands at", drawn: len(stored), fromPageLog: true},
		{name: "before the page logs are brought", unbrought: true},
		{name: "with the page's log missing", setup: func(t *testing.T, rig *pageLogRig) {
			nb, err := rig.counted.notebooks.Load(rig.uuid)
			if err == nil {
				err = rig.counted.notebooks.DeleteAsset(nb, pageLogName(page(1)))
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
		{name: "with the stored log written past the page logs", setup: func(t *testing.T, rig *pageLogRig) {
			nb, err := rig.counted.notebooks.Load(rig.uuid)
			if err == nil {
				added := strokeAdd(page(1), stroke(5))
				added.Seq = uint32(len(stored) + 1)
				_, err = rig.counted.notebooks.AppendAsset(nb, StrokesKey, jsonlOf(t, []link.Record{added}))
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
		{name: "while a rewind is in progress", setup: rewind(8, false)},
		{name: "while the note catches up", setup: func(t *testing.T, rig *pageLogRig) {
			if err := rig.replica().Begin(uint32(len(stored) + 2)); err != nil {
				t.Fatal(err)
			}
			rig.follow(strokeAdd(page(1), stroke(5)))
		}},
		{name: "with a drawing kept before the strokes that follow", drawn: len(stored),
			setup: func(_ *testing.T, rig *pageLogRig) { rig.follow(strokeAdd(page(1), stroke(5))) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newPageLogRig(t, stored, !tc.unbrought)
			if tc.setup != nil {
				tc.setup(t, rig)
			}
			log, err := rig.counted.noteLog(rig.uuid)
			if err != nil {
				t.Fatal(err)
			}
			var kept func() ([]byte, string)
			if tc.drawn > 0 {
				drawnAt := bytes.SplitAfterN(log, []byte("\n"), tc.drawn+1)
				length := len(log) - len(drawnAt[tc.drawn])
				key := logKey{sum: sha256.Sum256(log[:length]), length: length, seq: uint32(tc.drawn)}.String()
				kept = func() ([]byte, string) { return []byte("<svg/>"), key }
			}
			type answered struct {
				Answer  PageAnswer
				Changes []string
				Err     string
			}
			ask := func(notes *OpenNotes, p link.ID, kept func() ([]byte, string)) answered {
				var got answered
				note, err := notes.Open(rig.uuid, "socket")
				if err == nil {
					err = note.AnswerPage(p, kept, func(a PageAnswer) error { got.Answer = a; return nil }, func(c StrokeChange) {
						got.Changes = append(got.Changes, fmt.Sprint(c.Seq, c.Page))
					})
				}
				if err != nil {
					got.Err = err.Error()
				}
				return got
			}
			byPage, whole := NewOpenNotes(rig.counted), &OpenNotes{logs: wholeLogs{rig.counted}, notes: map[string]*OpenNote{}}
			var present []link.ID
			for _, p := range ReadStrokeBasedNote(rig.uuid, log).Pages() {
				present = append(present, p.ID)
			}
			var at PageAnswer
			for i, p := range append(slices.Clone(present), page(9)) {
				drawing := kept
				if p != page(1) {
					drawing = nil
				}
				rig.reads.reads.Store(0)
				got := ask(byPage, p, drawing)
				reads := rig.reads.reads.Load()
				want := ask(whole, p, drawing)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("page %s answered %+v, the whole log answers %+v", p, got, want)
				}
				if tc.fromPageLog && p != page(9) && reads != 0 {
					t.Errorf("page %s read the notebook's log %d times", p, reads)
				}
				if i == 0 && !tc.fromPageLog && reads == 0 {
					t.Errorf("page %s was answered without the notebook's log", p)
				}
				if want.Err == "" {
					at = want.Answer
				}
			}
			for _, p := range present {
				rig.reads.reads.Store(0)
				if got, want := byPage.WhileAt(rig.uuid, at.Key, p, func() {}), whole.WhileAt(rig.uuid, at.Key, p, func() {}); got != want {
					t.Errorf("a drawing of page %s at %s: kept %t, the whole log keeps %t", p, at.Key, got, want)
				}
			}
			next := strokeAdd(page(1), stroke(9))
			next.Seq = at.Seq + 1
			var changes [2][]string
			for i, notes := range []*OpenNotes{byPage, whole} {
				notes.Commit(rig.uuid, next, func(_ []string, c StrokeChange) { changes[i] = append(changes[i], fmt.Sprint(c.Seq, c.Page)) })
			}
			if !slices.Equal(changes[0], changes[1]) || len(changes[0]) != 1 {
				t.Errorf("the next record handed out %v, the whole log hands out %v", changes[0], changes[1])
			}
		})
	}
}

// graceTimer is the Live view's clock, moved by the test: every grace asked for waits until the
// test lets the time pass, and passing calls even a grace stopped since, as a timer whose stop
// raced its firing does.
type graceTimer struct {
	mu      sync.Mutex
	pending []func()
	stopped int
}

func (g *graceTimer) afterFunc(_ time.Duration, f func()) func() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pending = append(g.pending, f)
	return func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.stopped++
		return true
	}
}

// pass lets every grace asked for so far run out.
func (g *graceTimer) pass() {
	g.mu.Lock()
	due := g.pending
	g.pending = nil
	g.mu.Unlock()
	for _, f := range due {
		f()
	}
}

// liveRecorder is the Live view's change listener: it resolves the view at each change and keeps
// what it found as a line.
type liveRecorder struct {
	view *LiveView

	mu    sync.Mutex
	lines []string
}

func (r *liveRecorder) Refresh(uuid string) error {
	node, err := r.view.Resolve(domain.NewContainerAddress(uuid))
	line := "gone"
	if err == nil {
		live := node.Attrs["live"].(map[string]interface{})
		line = fmt.Sprintf("%s page=%s waiting=%t", live["container"], live["page"], live["waiting"])
	} else if !errors.Is(err, domain.ErrNodeNotFound) {
		line = err.Error()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, line)
	return nil
}

func (r *liveRecorder) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) == 0 {
		return ""
	}
	return r.lines[len(r.lines)-1]
}

// The Live view resolves from the first live note, mirroring the note, its page and its header as
// the digital-note block holds them; through the grace after the tablet stops it still resolves,
// waiting on the last page written; a note live again within the grace closes nothing, and a grace run out ends the view:
// its tab is closed, its container is told deleted, the session and the views of ink are told, and
// it resolves no more.
func TestInkService_TheLiveViewLastsFromTheFirstLiveNoteToTheGraceAfterTheLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := logOf(append(inkLog(), pageProperty(page(1), "name", "2026-11-20"))...)
		rig := newInkRig(t, records)
		timer := &graceTimer{}
		rig.svc.view.afterFunc = timer.afterFunc
		view := rig.svc.LiveView()
		heard := &liveRecorder{view: view}
		rig.svc.SetChangeListener(heard)
		addr := domain.NewContainerAddress(view.UUID())
		if _, err := view.Resolve(addr); !errors.Is(err, domain.ErrNodeNotFound) {
			t.Fatalf("before anything is live: %v", err)
		}
		if _, err := rig.state.UpdateSession(func(session *domain.Session) {
			session.Tabs, session.ActiveIdx = []domain.Tab{{ID: "a-note", Kind: "note"}, {ID: view.UUID(), Kind: string(KindLive)}}, 1
		}); err != nil {
			t.Fatal(err)
		}

		rig.companion.Live = true
		rig.enable(linkKey)
		rig.start()
		st := rig.settled("live", func(st Status) bool {
			return st.Live.Present && st.Live.Note != "" && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
		})
		uuid := rig.notebook().UUID()
		if want := (LiveStatus{Present: true, UUID: view.UUID(), Device: aDevice.Name, Note: uuid, NoteTitle: "Ideas"}); st.Live != want {
			t.Errorf("status %+v, want %+v", st.Live, want)
		}
		node, err := view.Resolve(addr)
		if err != nil {
			t.Fatal(err)
		}
		note, _ := node.Attrs["note"].(map[string]interface{})
		pages, _ := note["pages"].([]interface{})
		device, _ := node.Attrs["note_device"].(map[string]interface{})
		if node.Kind != string(KindLive) || node.ID != view.UUID() || node.Title != "Live · "+aDevice.Name || node.Attrs["id"] != view.UUID() ||
			len(pages) != 2 || pages[0].(map[string]interface{})["name"] != "2026-11-20" || device["name"] != aDevice.Name {
			t.Errorf("node %+v", node)
		}
		if want := uuid + " page=" + page(1).String() + " waiting=false"; heard.last() != want {
			t.Errorf("last change %q, want %q", heard.last(), want)
		}
		for _, other := range []domain.Address{domain.NewContainerAddress(uuid), domain.NewLeafAddress(view.UUID(), "x")} {
			if _, err := view.Resolve(other); !errors.Is(err, domain.ErrNodeNotFound) {
				t.Errorf("%s resolved: %v", other.String(), err)
			}
		}
		if !view.Claims(addr) || view.Claims(domain.NewContainerAddress(uuid)) {
			t.Error("the view claims an address other than its own uuid's, or not its own")
		}

		rig.stop()
		if want := uuid + " page=" + page(1).String() + " waiting=true"; heard.last() != want || !rig.svc.Status().Live.Waiting {
			t.Errorf("after the tablet stopped: %q, %+v", heard.last(), rig.svc.Status().Live)
		}
		rig.start()
		rig.settled("live again", func(st Status) bool { return st.Live.Present && !st.Live.Waiting })
		timer.pass()
		if _, err := view.Resolve(addr); err != nil || timer.stopped == 0 {
			t.Errorf("a note live again within the grace: %v, %d graces stopped", err, timer.stopped)
		}

		rig.stop()
		timer.pass()
		if _, err := view.Resolve(addr); !errors.Is(err, domain.ErrNodeNotFound) || heard.last() != "gone" || rig.svc.Status().Live.Present || !view.Claims(addr) {
			t.Errorf("after the grace: %v, last change %q, claimed %t", err, heard.last(), view.Claims(addr))
		}
		rig.mu.Lock()
		deleted, sessionChanges := rig.deleted, rig.sessionChanges
		rig.mu.Unlock()
		if fmt.Sprint(deleted) != fmt.Sprint([]string{view.UUID()}) || sessionChanges != 1 {
			t.Errorf("deleted %v, session told %d times", deleted, sessionChanges)
		}
		if tabs := rig.state.LoadSession().Tabs; len(tabs) != 1 || tabs[0].ID != "a-note" {
			t.Errorf("tabs %+v, want the Live tab closed", tabs)
		}
	})
}

// The Live view follows the live note from page to page and from note to note, telling the change
// listener of each move and the views of ink of each note it starts to mirror.
func TestLiveView_FollowsTheLiveNoteFromPageToPageAndNoteToNote(t *testing.T) {
	rig := newInkRig(t, nil)
	view := rig.svc.LiveView()
	heard := &liveRecorder{view: view}
	rig.svc.SetChangeListener(heard)
	other := testID(0xb0)
	x1, x2 := LiveNote{Container: "x", Note: noteID, Page: page(1)}, LiveNote{Container: "x", Note: noteID, Page: page(2)}
	y := LiveNote{Container: "y", Note: other, Page: page(3)}
	for _, live := range []LiveNote{x1, x1, x2, y} {
		view.follow(live)
	}
	want := []string{"x page=" + page(1).String() + " waiting=false", "x page=" + page(2).String() + " waiting=false",
		"y page=" + page(3).String() + " waiting=false"}
	if strings.Join(heard.lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes\n%s\nwant\n%s", strings.Join(heard.lines, "\n"), strings.Join(want, "\n"))
	}
	if container, present := view.Mirrors(); container != "y" || !present {
		t.Errorf("mirrors %q, %t", container, present)
	}
	if n := rig.invalidations.Load(); n != 2 {
		t.Errorf("%d invalidations, want one as each note began to be mirrored", n)
	}
}

// The Live view is offered, while it exists, to a search on names that admits what is not durable
// and its kind, and whose terms its title holds; never to a durable-only search, one on other
// fields, one for other kinds or one in a folder, and never once it has ended.
func TestLiveView_IsFoundByNameWhileItExists(t *testing.T) {
	rig := newInkRig(t, nil)
	view := rig.svc.LiveView()
	name := domain.SearchFields{domain.SearchName}
	if hits := view.Search(domain.SearchCriteria{Fields: name}); len(hits) != 0 {
		t.Fatalf("before anything is live: %+v", hits)
	}
	view.follow(LiveNote{Container: "x", Note: noteID, Page: page(1)})
	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		found    bool
	}{
		{"everything by name", domain.SearchCriteria{Fields: name}, true},
		{"its name", domain.SearchCriteria{Terms: "LIV", Fields: name}, true},
		{"its kind", domain.SearchCriteria{Terms: "live", Fields: name, Kinds: []string{string(KindLive)}}, true},
		{"another name", domain.SearchCriteria{Terms: "kitchen", Fields: name}, false},
		{"other fields", domain.SearchCriteria{Terms: "live", Fields: domain.SearchFields{domain.SearchSummary, domain.SearchContent}}, false},
		{"durable only", domain.SearchCriteria{Terms: "live", Fields: name, DurableOnly: true}, false},
		{"other kinds", domain.SearchCriteria{Terms: "live", Fields: name, Kinds: []string{"note", string(KindDigitalNote)}}, false},
		{"a folder", domain.SearchCriteria{Terms: "live", Fields: name, Folder: "design"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := view.Search(tc.criteria)
			if !tc.found {
				if len(hits) != 0 {
					t.Errorf("found %+v", hits)
				}
				return
			}
			if len(hits) != 1 || hits[0].URI != domain.NewContainerAddress(view.UUID()).String() || hits[0].Title != "Live" || hits[0].Kind != string(KindLive) {
				t.Errorf("found %+v", hits)
			}
		})
	}
	timer := &graceTimer{}
	view.afterFunc = timer.afterFunc
	view.follow(LiveNote{})
	timer.pass()
	if hits := view.Search(domain.SearchCriteria{Fields: name}); len(hits) != 0 {
		t.Errorf("after the view ended: %+v", hits)
	}
}

// newNotebook is a Digital Note held by svc whose tablet titled it title, described as d when d is
// not nil.
func newNotebook(t *testing.T, svc *InkService, title string, d *domain.NoteMetadata) string {
	t.Helper()
	c := createNotebook(t, svc.notebooks, "", func(f *domain.NotebookFacts) { f.Title, f.Device.Name = title, "Note Air" })
	if d != nil {
		if _, err := svc.notebooks.Describe(c.UUID(), *d, 4); err != nil {
			t.Fatal(err)
		}
	}
	return c.UUID()
}

// The notebooks source offers the Digital Notes a search asks for, in order of name, matched from
// their .meta on the name they are called by, their summary, and their keywords and categories as
// their tags; on content only by a transcript, never for a folder, and never to a search for other kinds. Each is
// durable, and says its type only when it is a diary chunk. It resolves a Digital Note from the
// notebook, with its name and summary at container grain, and nothing that is not a notebook; a
// notebook keeps no history, so an address pinned to a version of one is not found. An address of one of its pages
// opens the note with the page as the leaf to reveal.
func TestNotebooks_AreFoundByTheirFaceAndResolveAsTheirOwn(t *testing.T) {
	rig := newInkRig(t, nil)
	svc := rig.svc
	named := newNotebook(t, svc, "Untitled 05/11", &kitchen)
	titled := newNotebook(t, svc, "Garden", nil)
	untitled := newNotebook(t, svc, "", nil)
	documents, err := services.NewDocumentService(rig.st, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	buffer, err := documents.New()
	if err != nil {
		t.Fatal(err)
	}
	if buffer, err = documents.Save(buffer); err != nil {
		t.Fatal(err)
	}
	source := NewNotebooks(svc)
	all := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent}
	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		want     []string
		matched  domain.SearchFields
	}{
		{"everything", domain.SearchCriteria{Fields: all}, []string{titled, named, untitled}, nil},
		{"the name it was given", domain.SearchCriteria{Terms: "kitchen ext", Fields: all}, []string{named}, domain.SearchFields{domain.SearchName}},
		{"not the tablet's title it was named over", domain.SearchCriteria{Terms: "05/11", Fields: all}, nil, nil},
		{"the tablet's title", domain.SearchCriteria{Terms: "garden", Fields: all}, []string{titled}, domain.SearchFields{domain.SearchName}},
		{"untitled", domain.SearchCriteria{Terms: "untitled notebook", Fields: all}, []string{untitled}, domain.SearchFields{domain.SearchName}},
		{"a summary word", domain.SearchCriteria{Terms: "rough budget", Fields: all}, []string{named}, domain.SearchFields{domain.SearchSummary}},
		{"a keyword", domain.SearchCriteria{Terms: "budget, rough", Fields: all}, []string{named}, domain.SearchFields{domain.SearchTags}},
		{"a category", domain.SearchCriteria{Terms: "home", Fields: all}, []string{named}, domain.SearchFields{domain.SearchTags}},
		{"content alone", domain.SearchCriteria{Terms: "kitchen", Fields: domain.SearchFields{domain.SearchContent}}, nil, nil},
		{"durable only", domain.SearchCriteria{Terms: "kitchen", Fields: all, DurableOnly: true}, []string{named}, domain.SearchFields{domain.SearchName, domain.SearchSummary}},
		{"its kind", domain.SearchCriteria{Terms: "kitchen", Fields: all, Kinds: []string{"note", string(KindDigitalNote)}}, []string{named}, domain.SearchFields{domain.SearchName, domain.SearchSummary}},
		{"other kinds", domain.SearchCriteria{Terms: "kitchen", Fields: all, Kinds: []string{"note", "buffer"}}, nil, nil},
		{"a folder", domain.SearchCriteria{Terms: "kitchen", Fields: all, Folder: "home"}, nil, nil},
		{"a limit", domain.SearchCriteria{Fields: all, Limit: 2}, []string{titled, named}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := source.Search(tc.criteria)
			var got []string
			for _, hit := range hits {
				got = append(got, hit.Container())
				if hit.Kind != string(KindDigitalNote) || hit.Type != "" || fmt.Sprint(hit.Matched) != fmt.Sprint(tc.matched) || hit.Detail != "Note Air" || hit.At != "" {
					t.Errorf("hit %+v", hit)
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("found %v, want %v", got, tc.want)
			}
		})
	}
	hit := source.Search(domain.SearchCriteria{Terms: "kitchen", Fields: all})[0]
	if hit.URI != "sieve://"+named || hit.Title != kitchen.Title || hit.Summary != kitchen.Summary ||
		fmt.Sprint(hit.Tags) != fmt.Sprint([]string{"extension", "budget, rough", "Home"}) || hit.Modified == "" {
		t.Errorf("the named notebook's hit %+v", hit)
	}
	chunk := newDiaryChunk(t, svc, "air", "2026-11", [2]string{"p1", "2026-11-20"})
	if hits := source.Search(domain.SearchCriteria{Terms: "2026-11", Fields: all}); len(hits) != 1 || hits[0].Container() != chunk || hits[0].Type != diaryType {
		t.Errorf("the diary chunk's hits %+v", hits)
	}
	page := domain.NewLeafAddress(chunk, "p1").String()
	if target, err := editor.NewRouter(source).Target(page); err != nil || target.UUID != chunk || target.BlockID != "p1" || target.Kind != string(KindDigitalNote) {
		t.Errorf("Target(%s) = %+v, %v", page, target, err)
	}

	c, err := svc.notebooks.Load(named)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.notebooks.SaveAsset(c, StrokesKey, []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.notebooks.Save(c); err != nil {
		t.Fatal(err)
	}
	pinned, err := domain.ParseAddress("sieve://" + named + "?version=1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		addr                     domain.Address
		id, kind, title, summary string
	}{
		{domain.NewContainerAddress(named), named, string(KindDigitalNote), kitchen.Title, kitchen.Summary},
		{domain.NewContainerAddress(untitled), untitled, string(KindDigitalNote), UntitledNotebook, ""},
		{domain.NewLeafAddress(named, StrokesKey), StrokesKey, "asset", StrokesKey, "A file."},
	} {
		node, err := source.Resolve(tc.addr)
		if err != nil || node.ID != tc.id || node.Kind != tc.kind || node.Title != tc.title || node.Summary != tc.summary {
			t.Errorf("Resolve(%s) = %+v, %v", tc.addr.String(), node, err)
		}
	}
	for _, addr := range []domain.Address{
		domain.NewContainerAddress(buffer.UUID()), domain.NewContainerAddress(ident.New()), domain.NewLeafAddress(named, "no-such-leaf"), pinned,
	} {
		if node, err := source.Resolve(addr); !errors.Is(err, domain.ErrNodeNotFound) {
			t.Errorf("Resolve(%s) = %+v, %v", addr.String(), node, err)
		}
	}
}

// A page's address resolves through the Router to the page, its Body its transcript's markdown, empty
// without one, and the note's to its pages' transcripts in order; a transcript block resolves to itself,
// naming the page that holds it. A search that asks for content finds a notebook by a word in a page's transcript, ready or
// stale, its Detail the page and the text around the match; not when content is not asked for, and
// never by an attr name or a block id the stored transcript holds. A notebook holds its log, and each
// page its image and its transcript's SVGs.
func TestNotebooks_AreFoundByTheirTranscripts(t *testing.T) {
	rig := newInkRig(t, nil)
	svc := rig.svc
	uuid := newNotebook(t, svc, "Kitchen", nil)
	measured := domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "The worktop is 2400 by 600"})
	old := domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "an older reading"})
	setPages(t, svc.notebooks, uuid,
		pageEntry(page(1).String(), nil),
		pageEntry(page(2).String(), map[string]interface{}{"name": "Measurements", AttrTranscript: domain.Elements{measured},
			AttrTranscriptKey: "k", "status": block.BlockStatusComplete}),
		pageEntry(page(3).String(), map[string]interface{}{AttrTranscript: domain.Elements{old}, AttrTranscriptKey: "k", "status": block.BlockStatusPending}),
	)
	router := editor.NewRouter(NewNotebooks(svc))
	content := domain.SearchFields{domain.SearchName, domain.SearchContent}

	for _, tc := range []struct {
		addr       domain.Address
		kind, body string
	}{
		{domain.NewLeafAddress(uuid, page(2).String()), KindInkPage, "The worktop is 2400 by 600"},
		{domain.NewLeafAddress(uuid, page(1).String()), KindInkPage, ""},
		{domain.NewContainerAddress(uuid), string(KindDigitalNote), "The worktop is 2400 by 600\n\nan older reading"},
	} {
		node, err := router.Resolve(tc.addr)
		if err != nil || node.Kind != tc.kind || node.Body != tc.body {
			t.Errorf("Resolve(%s) = %s %q, %v", tc.addr.String(), node.Kind, node.Body, err)
		}
	}
	if node, err := router.Resolve(domain.NewLeafAddress(uuid, measured.ID)); err != nil || node.ID != measured.ID ||
		node.Body != "The worktop is 2400 by 600" || node.HeldBy != domain.NewLeafAddress(uuid, page(2).String()).String() {
		t.Errorf("a transcript block resolved as %+v, %v; want itself, held by page 2", node, err)
	}
	c, err := svc.notebooks.Load(uuid)
	if err != nil {
		t.Fatal(err)
	}
	held := heldBy(c)
	if !slices.Contains(held, StrokesKey) {
		t.Errorf("the notebook holds %v, not its log", held)
	}
	drawn := newNotebook(t, svc, "Drawn", nil)
	image, svg := "page-"+page(1).String()+"-k.png", "transcript-diagram.svg"
	diagram := domain.NewSieveBlock("diagram", "", map[string]interface{}{"svgAsset": domain.NewLeafAddress(drawn, svg).String()})
	setPages(t, svc.notebooks, drawn, pageEntry(page(1).String(), map[string]interface{}{AttrPageImage: domain.NewLeafAddress(drawn, image).String(),
		AttrTranscript: domain.Elements{diagram}, AttrTranscriptKey: "k", "status": block.BlockStatusComplete}))
	if c, err = svc.notebooks.Load(drawn); err != nil {
		t.Fatal(err)
	}
	held = heldBy(c)
	if !slices.Contains(held, image) || !slices.Contains(held, svg) {
		t.Errorf("a notebook whose page has an image and a diagram holds %v", held)
	}
	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		detail   string
		at       byte
	}{
		{"a word in page 2", domain.SearchCriteria{Terms: "2400", Fields: content}, "Page 2 - Measurements · The worktop is 2400 by 600", 2},
		{"a stale transcript", domain.SearchCriteria{Terms: "older reading", Fields: content}, "Page 3 · an older reading", 3},
		{"content not asked for", domain.SearchCriteria{Terms: "2400", Fields: domain.SearchFields{domain.SearchName}}, "", 0},
		{"an attr name", domain.SearchCriteria{Terms: AttrTranscriptKey, Fields: content}, "", 0},
		{"a block id", domain.SearchCriteria{Terms: measured.ID, Fields: content}, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := router.Search(tc.criteria)
			if tc.detail == "" {
				if len(hits) != 0 {
					t.Errorf("found %+v", hits)
				}
				return
			}
			if len(hits) != 1 || hits[0].Container() != uuid || hits[0].Detail != tc.detail || !hits[0].Matched.Has(domain.SearchContent) {
				t.Fatalf("hits %+v", hits)
			}
			if want := domain.NewLeafAddress(uuid, page(tc.at).String()).String(); hits[0].At != want || hits[0].URI != domain.NewContainerAddress(uuid).String() {
				t.Errorf("a content hit is at %q with URI %q, want at %q in the notebook", hits[0].At, hits[0].URI, want)
			}
		})
	}
}

// heldBy are the keys of the assets of nb that it holds: those it holds itself, then those each of
// its pages holds, in page order.
func heldBy(nb *domain.Notebook) []string {
	self := domain.NewContainerAddress(nb.UUID())
	held := nb.HeldAssets()
	for _, pg := range nb.Pages() {
		held = append(held, block.GlobalRegistry().HeldAssets(pg, self)...)
	}
	return held
}

// notebookRouter is a Router over the sources a notebook resolves through, in the order the
// composition root registers them, over the notebook held by rig: two pages, the first named Plans
// and drawn.
func notebookRouter(t *testing.T) (*editor.Router, *imagesRig) {
	t.Helper()
	rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "Plans"),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	rig.image(0)
	return editor.NewRouter(NewNotebooks(rig.svc)), rig
}

// notebookRouterPages are the attrs of each page of the notebookRouter rig's notebook uuid, the
// first naming its image by the asset key image.
func notebookRouterPages(uuid, image string) []map[string]interface{} {
	placed := func(p link.ID, attrs map[string]interface{}) map[string]interface{} {
		attrs[AttrPageOrigin] = domain.NewLeafAddress(uuid, p.String()).String()
		attrs[AttrPageStrokes] = domain.NewLeafAddress(uuid, pageLogName(p)).String()
		return attrs
	}
	return []map[string]interface{}{
		placed(page(1), map[string]interface{}{"bounds": "fixed", "id": page(1).String(), "image": domain.NewLeafAddress(uuid, image).String(), "name": "Plans", "template": nil}),
		placed(page(2), map[string]interface{}{"bounds": "fixed", "id": page(2).String(), "template": nil}),
	}
}

// Through the Router a whole notebook is the notebook: of its kind, called by its tablet's title,
// with no Attrs, as a chat has none, its Assets every asset it owns in key order. A page
// is its block, titled what its notebook calls it, summarised by its place in the notebook and the
// notebook's name and then by the state of its transcript, its Attrs the page's own and its Assets
// its image, its own log and, once one is kept, its drawing, but never its origin, which names the
// page itself; the strokes log is an asset, its Path and Bytes its file's. A leaf it holds nothing by, a leaf naming the notebook itself, which has no root block,
// and any pinned version, is domain.ErrNodeNotFound.
func TestNotebooks_ResolveThroughTheRouter(t *testing.T) {
	router, rig := notebookRouter(t)
	uuid, c := rig.uuid(), rig.notebook()
	image := imageName(page(1), rig.image(0).Key)
	pages := notebookRouterPages(uuid, image)
	root := "digitalink/" + uuid
	asset := func(key string) domain.NodeAsset {
		return domain.NodeAsset{URI: domain.NewLeafAddress(uuid, key).String(), Key: key, Path: root + "/" + key, Bytes: len(rig.asset(c, key))}
	}
	for _, tc := range []struct {
		name string
		addr domain.Address
		want domain.NodeDescriptor
	}{
		{"the notebook", domain.NewContainerAddress(uuid), domain.NodeDescriptor{ID: uuid, Kind: string(KindDigitalNote), Title: "Ideas", Root: root,
			Assets: []domain.NodeAsset{asset(image), asset(pageLogName(page(1))), asset(pageLogName(page(2))), asset(StrokesKey)}}},
		{"a named page not transcribed", domain.NewLeafAddress(uuid, page(1).String()), domain.NodeDescriptor{ID: page(1).String(), Kind: KindInkPage, Title: "Page 1 - Plans",
			Summary: `Handwritten page 1 of the notebook "Ideas". Not transcribed yet: the page as written is the image in its assets.`, Root: root,
			Attrs: pages[0], Assets: []domain.NodeAsset{asset(image), asset(pageLogName(page(1)))}}},
		{"a page with nothing on it", domain.NewLeafAddress(uuid, page(2).String()), domain.NodeDescriptor{ID: page(2).String(), Kind: KindInkPage, Title: "Page 2",
			Summary: `Handwritten page 2 of the notebook "Ideas". Not transcribed yet.`, Root: root, Attrs: pages[1], Assets: []domain.NodeAsset{asset(pageLogName(page(2)))}}},
		{"the strokes log", domain.NewLeafAddress(uuid, StrokesKey), domain.NodeDescriptor{ID: StrokesKey, Kind: "asset", Title: StrokesKey,
			Summary: "A file.", Path: root + "/" + StrokesKey, Root: root, Bytes: len(rig.asset(c, StrokesKey))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.URI = tc.addr.String()
			if got, err := router.Resolve(tc.addr); err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Resolve(%s) = %+v, %v\nwant %+v", tc.addr.String(), got, err, tc.want)
			}
		})
	}
	drawing := drawingName(page(1), "00ff-1-1")
	if err := NewPageDrawings(rig.svc).Keep(uuid, page(1), "00ff-1-1", drawingSVG("00ff-1-1", "2")); err != nil {
		t.Fatal(err)
	}
	if err := rig.svc.updatePage(uuid, page(1), func(p *domain.SieveBlock) {
		p.SetElements(AttrTranscript, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "Plans"})})
		p.Attrs[AttrTranscriptKey], p.Attrs["status"] = "1111111111111111", block.BlockStatusPending
	}); err != nil {
		t.Fatal(err)
	}
	outOfDate := `Handwritten page 1 of the notebook "Ideas". Its transcript is out of date: the page as written is the image in its assets.`
	if got, err := router.Resolve(domain.NewLeafAddress(uuid, page(1).String())); err != nil || got.Summary != outOfDate ||
		!reflect.DeepEqual(got.Assets, []domain.NodeAsset{asset(drawing), asset(image), asset(pageLogName(page(1)))}) {
		t.Errorf("a page written on since its transcript resolves to %+v, %v; want summary %q, its drawing, its image and its log", got, err, outOfDate)
	}
	for _, addr := range []string{
		"sieve://" + uuid + "/no-such-leaf",
		"sieve://" + uuid + "/" + uuid,
		"sieve://" + uuid + "/" + imageName(page(1), "0000000000000000"),
		"sieve://" + uuid + "?version=1",
		"sieve://" + uuid + "/" + page(1).String() + "?version=1",
	} {
		parsed, err := domain.ParseAddress(addr)
		if err != nil {
			t.Fatal(err)
		}
		if node, err := router.Resolve(parsed); !errors.Is(err, domain.ErrNodeNotFound) {
			t.Errorf("Resolve(%s) = %+v, %v", addr, node, err)
		}
	}
}

// newDiaryChunk is a diary chunk for period held by svc, written on the device deviceID and titled
// by its period, its pages each {id, name} named by the date given, "" for none.
func newDiaryChunk(t *testing.T, svc *InkService, deviceID, period string, pages ...[2]string) string {
	t.Helper()
	entries := make([]domain.SieveBlock, len(pages))
	for i, p := range pages {
		entries[i] = pageEntry(p[0], nil)
		if p[1] != "" {
			entries[i].Attrs["name"] = p[1]
		}
	}
	c := createNotebook(t, svc.notebooks, "", func(f *domain.NotebookFacts) {
		f.Title, f.Device = period, domain.NotebookDevice{ID: deviceID, Name: "Note Air"}
		f.Properties = map[string][]string{"type": {diaryType}, "period": {period}}
	})
	setPages(t, svc.notebooks, c.UUID(), entries...)
	return c.UUID()
}

// The diaries are the diary chunks held, one per device, ordered by the device's name, each its
// chunks by period and then by their headers' created time, and named by its newest chunk that names
// its device; a note that is not a diary chunk is in none. A device's diary is found by its id, and
// without one the diary newest written in. A diary opens at its newest chunk for the day's month,
// else at its newest chunk.
func TestStatus_DiariesAreTheChunksHeldByDevice(t *testing.T) {
	first, later := time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local), time.Date(2026, 11, 2, 9, 0, 0, 0, time.Local)
	octAir := SyncedNote{UUID: "a0", Type: diaryType, DeviceID: "air", Device: "Old name", Period: "2026-10", Created: later}
	novAir := SyncedNote{UUID: "a2", Type: diaryType, DeviceID: "air", Device: "Note Air", Period: "2026-11", Created: first}
	novAirAgain := SyncedNote{UUID: "a1", Type: diaryType, DeviceID: "air", Period: "2026-11", Created: later}
	sepTab := SyncedNote{UUID: "b1", Type: diaryType, DeviceID: "tab", Device: "Tab Ultra", Period: "2026-09"}
	st := Status{Notes: []SyncedNote{novAirAgain, {UUID: "n", DeviceID: "air", Period: "2026-12"}, sepTab, octAir, novAir}}

	want := []Diary{{DeviceID: "air", Device: "Note Air", Chunks: []SyncedNote{octAir, novAir, novAirAgain}},
		{DeviceID: "tab", Device: "Tab Ultra", Chunks: []SyncedNote{sepTab}}}
	if got := st.Diaries(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("diaries %+v, want %+v", got, want)
	}
	if (Status{Notes: []SyncedNote{{UUID: "n"}}}).Diaries() != nil {
		t.Error("a notebook makes a diary")
	}
	for _, tc := range []struct {
		device string
		want   string
	}{{"tab", "tab"}, {"", "air"}, {"elsewhere", ""}} {
		if d, ok := st.Diary(tc.device); d.DeviceID != tc.want || ok != (tc.want != "") {
			t.Errorf("Diary(%q) = %q, %v; want %q", tc.device, d.DeviceID, ok, tc.want)
		}
	}
	air := want[0]
	for _, tc := range []struct {
		name string
		day  time.Time
		want string
	}{
		{"a month held twice", time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local), "a1"},
		{"an older month", time.Date(2026, 10, 3, 12, 0, 0, 0, time.Local), "a0"},
		{"a month not held", time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local), "a1"},
	} {
		if chunk, ok := air.Chunk(tc.day); !ok || chunk.UUID != tc.want {
			t.Errorf("%s: Chunk = %q, %v; want %q", tc.name, chunk.UUID, ok, tc.want)
		}
	}
	if _, ok := (Diary{}).Chunk(first); ok {
		t.Error("a diary with no chunks opens at one")
	}
}

// A diary opens on a day, in the day's own zone, at its chunk for the day's month on the last page
// named the day's date, else on that chunk's last page; at its newest chunk's last page when no
// chunk holds the day's month; at a chunk with no pages as that chunk; and nowhere when it holds
// none.
func TestInkService_ADiaryOpensOnADay(t *testing.T) {
	svc := newInkRig(t, nil).svc
	nov := newDiaryChunk(t, svc, "air", "2026-11", [2]string{"p1", "2026-11-19"}, [2]string{"p2", "2026-11-20"},
		[2]string{"p3", "2026-11-20"}, [2]string{"p4", ""}, [2]string{"p5", "2026-11-21"})
	oct := newDiaryChunk(t, svc, "air", "2026-10", [2]string{"o1", "2026-10-01"}, [2]string{"o2", ""})
	sep := newDiaryChunk(t, svc, "air", "2026-09")
	newNotebook(t, svc, "Ideas", nil)
	east := time.FixedZone("east", 13*3600)
	for _, tc := range []struct {
		name string
		day  time.Time
		want domain.Address
	}{
		{"a day of two pages", time.Date(2026, 11, 20, 8, 0, 0, 0, time.Local), domain.NewLeafAddress(nov, "p3")},
		{"the day's own zone", time.Date(2026, 11, 21, 0, 30, 0, 0, east), domain.NewLeafAddress(nov, "p5")},
		{"a day with no page", time.Date(2026, 11, 25, 8, 0, 0, 0, time.Local), domain.NewLeafAddress(nov, "p5")},
		{"an older month", time.Date(2026, 10, 1, 8, 0, 0, 0, time.Local), domain.NewLeafAddress(oct, "o1")},
		{"a month not held", time.Date(2027, 1, 1, 8, 0, 0, 0, time.Local), domain.NewLeafAddress(nov, "p5")},
		{"a chunk with no pages", time.Date(2026, 9, 9, 8, 0, 0, 0, time.Local), domain.NewContainerAddress(sep)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := svc.Status().Diary("air")
			if !ok || len(d.Chunks) != 3 {
				t.Fatalf("the diary %+v, %v", d, ok)
			}
			if got, err := svc.DiaryOn(d, tc.day); err != nil || got != tc.want {
				t.Errorf("DiaryOn = %s, %v; want %s", got.String(), err, tc.want.String())
			}
		})
	}
	if _, err := svc.DiaryOn(Diary{DeviceID: "air"}, time.Date(2026, 11, 20, 8, 0, 0, 0, time.Local)); !errors.Is(err, ErrNoSuchPage) {
		t.Errorf("a diary with no chunks: %v", err)
	}
}

// OpenOnTablet sends the note's id and the page's to the tablet it came from and words the
// tablet's answer: live on the note, or refused with its reason. With no tablet connected, or another tablet than the
// note's, nothing is sent; a container that is no Digital Note is ErrNoSuchNote.
func TestInkService_OpenOnTabletAnswersWithTheTabletsOutcome(t *testing.T) {
	for _, c := range []struct {
		name    string
		answer  link.OpenNoteAnswer
		connect bool
		as      string
		want    OpenResult
	}{
		{"live", link.OpenNoteAnswer{}, true, "", OpenResult{Outcome: OpenOpened}},
		{"not in front", link.OpenNoteAnswer{Refuse: link.RefuseNotForeground}, true, "", OpenResult{Outcome: OpenRefused, Reason: link.RefuseNotForeground}},
		{"not offered", link.OpenNoteAnswer{Refuse: link.RefuseNotOffered}, true, "", OpenResult{Outcome: OpenRefused, Reason: link.RefuseNotOffered}},
		{"another tablet", link.OpenNoteAnswer{}, true, "another-companion", OpenResult{Outcome: OpenOtherTablet}},
		{"no tablet", link.OpenNoteAnswer{}, false, "", OpenResult{Outcome: OpenNoTablet}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := inkLog()
				rig := newInkRig(t, records)
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				uuid := rig.notebook().UUID()
				rig.companion.SetOpenNoteAnswer(c.answer)
				if c.as != "" {
					rig.radio.speakAs(c.as)
				}
				if c.connect {
					rig.enable(linkKey)
					rig.start()
					rig.settled("connected", connected)
				}
				got, err := rig.svc.OpenOnTablet(uuid, page(2).String())
				if err != nil || got != c.want {
					t.Fatalf("%+v, %v; want %+v", got, err, c.want)
				}
				synctest.Wait()
				sent := 0
				for len(rig.companion.OpenNotes) > 0 {
					if asked := <-rig.companion.OpenNotes; asked != (link.OpenNoteRequest{Note: noteID, Page: page(2)}) {
						t.Errorf("OPEN-NOTE of %+v", asked)
					}
					sent++
				}
				if wantSent := map[bool]int{true: 1, false: 0}[c.want.Outcome == OpenOpened || c.want.Outcome == OpenRefused]; sent != wantSent {
					t.Errorf("%d OPEN-NOTEs sent, want %d", sent, wantSent)
				}
				if c.want.Outcome == OpenOpened {
					rig.settled("the note live", func(st Status) bool { return rig.svc.Live().Container == uuid })
				}
			})
		})
	}

	rig := newInkRig(t, nil)
	if _, err := rig.svc.OpenOnTablet("no-such-container", ""); !errors.Is(err, ErrNoSuchNote) {
		t.Errorf("a container that is no Digital Note: %v", err)
	}
}

// OpenOnTablet sends the page asked for when the note has it and the nil page id otherwise, and the
// LIVE that answers completes the request whether or not it moves anything: the note already live
// on the page asked for stays as it is, and the Live view follows a LIVE naming another page.
func TestInkService_OpenOnTabletAsksForThePageWhenTheNoteHasIt(t *testing.T) {
	for _, c := range []struct {
		name        string
		pageID      string
		live        bool
		sent, shown link.ID
	}{
		{"a page of the note", page(2).String(), false, page(2), page(2)},
		{"no page", "", false, link.ID{}, page(1)},
		{"a page id that does not parse", "page-2", false, link.ID{}, page(1)},
		{"a page the note does not have", page(9).String(), false, link.ID{}, page(1)},
		{"the page already live", page(1).String(), true, page(1), page(1)},
		{"another page of the note already live", page(2).String(), true, page(2), page(2)},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, inkLog())
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				uuid := rig.notebook().UUID()
				heard := &liveRecorder{view: rig.svc.LiveView()}
				rig.svc.SetChangeListener(heard)
				rig.companion.Live = c.live
				rig.enable(linkKey)
				rig.start()
				rig.settled("connected", func(st Status) bool {
					return connected(st) && (!c.live || rig.svc.Live() == LiveNote{Container: uuid, Note: noteID, Page: page(1)})
				})
				got, err := rig.svc.OpenOnTablet(uuid, c.pageID)
				if err != nil || got != (OpenResult{Outcome: OpenOpened}) {
					t.Fatalf("%+v, %v", got, err)
				}
				if asked := <-rig.companion.OpenNotes; asked != (link.OpenNoteRequest{Note: noteID, Page: c.sent}) {
					t.Errorf("OPEN-NOTE of %+v, want page %s", asked, c.sent)
				}
				want := uuid + " page=" + c.shown.String() + " waiting=false"
				rig.settled("the page shown live", func(Status) bool {
					return rig.svc.Live() == LiveNote{Container: uuid, Note: noteID, Page: c.shown} && heard.last() == want
				})
			})
		})
	}
}

// OpenOnTablet waits for the tablet's answer on its own goroutine, never the session's: while it
// waits the link stays usable and stops promptly, and the wait ends with the session, or when its
// few seconds are up.
func TestInkService_OpenOnTabletWaitsABoundedTimeAndHoldsNothingUp(t *testing.T) {
	for _, c := range []struct {
		name string
		// stops ends the session at once; otherwise the wait is left to run out.
		stops bool
		want  OpenOutcome
		// after is how long OpenOnTablet waited.
		after time.Duration
	}{
		{"the wait runs out", false, OpenNoAnswer, openAnswerWait},
		{"the session ends", true, OpenNoTablet, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := inkLog()
				rig := newInkRig(t, records)
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				uuid := rig.notebook().UUID()
				rig.companion.SetOpenNoteAnswer(link.OpenNoteAnswer{Silent: true})
				rig.enable(linkKey)
				rig.start()
				rig.settled("connected", connected)
				type answered struct {
					result OpenResult
					after  time.Duration
				}
				answers := make(chan answered, 1)
				asked := time.Now()
				go func() {
					r, err := rig.svc.OpenOnTablet(uuid, "")
					if err != nil {
						t.Error(err)
					}
					answers <- answered{r, time.Since(asked)}
				}()
				if st := rig.settled("connected while it waits", func(st Status) bool { return connected(st) && len(st.Notes) == 1 }); len(rig.companion.OpenNotes) != 1 || len(answers) != 0 {
					t.Errorf("while waiting: %d OPEN-NOTEs sent, %d answers, link %+v", len(rig.companion.OpenNotes), len(answers), st.Link)
				}
				if c.stops {
					rig.stop()
				} else {
					time.Sleep(openAnswerWait)
				}
				synctest.Wait()
				select {
				case a := <-answers:
					if a.result.Outcome != c.want || a.after != c.after {
						t.Errorf("%+v after %v, want %s after %v", a.result, a.after, c.want, c.after)
					}
				default:
					t.Fatal("the wait did not end")
				}
			})
		})
	}
}

// A description kept for a note goes to the tablet it came from while that tablet is connected
// and listed the note, as META of the description's fields and seq, and the seq sent is recorded:
// never for another tablet's note or one this tablet did not list, and not again for the same seq.
// A description kept while no tablet is connected goes once the tablet next lists the note. A name
// given by hand goes at once at the seq already sent, its tab and listing take it and the workspace
// is told the note; one too long for META is refused; cleared, the note is called by its tablet's title and nothing is sent until
// it is described again.
func TestInkService_ADescriptionGoesToTheTabletItsNoteCameFrom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records)
		rig.enable(linkKey)
		rig.start()
		st := rig.settled("caught up", func(st Status) bool {
			return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
		})
		uuid := st.Notes[0].UUID
		elsewhere := func(companion string, note link.ID) string {
			t.Helper()
			return createNotebook(t, rig.svc.notebooks, "", func(f *domain.NotebookFacts) {
				f.Title, f.Companion, f.SourceID, f.SyncedSeq = "Elsewhere", companion, note.String(), 3
			}).UUID()
		}
		others := []string{elsewhere("another-companion", noteID), elsewhere(companionID, testID(0xb0))}
		for _, other := range others {
			if err := rig.svc.keepDescription(other, 3, kitchen); err != nil {
				t.Fatal(err)
			}
		}
		if err := rig.svc.keepDescription(uuid, uint32(len(records)), kitchen); err != nil {
			t.Fatal(err)
		}
		if err := rig.svc.keepDescription(uuid, uint32(len(records)), kitchen); err != nil {
			t.Fatal(err)
		}
		got := rig.metas(1)[0]
		want := link.Meta{Note: noteID, Title: kitchen.Title, Keywords: kitchen.Keywords, Categories: kitchen.Categories,
			Summary: kitchen.Summary, AsOfSeq: uint32(len(records)), NamedBy: link.NamedByAI}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("META %+v, want %+v", got, want)
		}
		sent := func(uuid string) string {
			c, err := reopen(t, rig.st).Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			return c.Storable().Meta()["note_meta_sent_seq"]
		}
		if s := sent(uuid); s != "6" {
			t.Errorf("recorded as sent at %q", s)
		}
		for _, other := range others {
			if s := sent(other); s != "" {
				t.Errorf("a note not this tablet's to hear of is recorded as sent at %q", s)
			}
		}

		rig.stop()
		next := append(append([]link.Record(nil), records...), strokeAdd(page(1), stroke(9)))
		next[len(next)-1].Seq = uint32(len(next))
		rig.companion.SetRecords(next)
		renamed := domain.NoteMetadata{Title: "Kitchen, second pass", Keywords: []string{"extension"}, Summary: "Revised."}
		if err := rig.svc.keepDescription(uuid, uint32(len(next)), renamed); err != nil {
			t.Fatal(err)
		}
		rig.metas(1)
		rig.start()
		got = rig.metas(2)[1]
		if got.Note != noteID || got.Title != renamed.Title || got.AsOfSeq != uint32(len(next)) || len(got.Categories) != 0 {
			t.Errorf("META on the next session %+v", got)
		}
		if s := sent(uuid); s != "7" {
			t.Errorf("recorded as sent at %q after the next session", s)
		}

		if _, err := rig.state.UpdateSession(func(session *domain.Session) {
			session.Tabs = []domain.Tab{{ID: uuid, Kind: string(KindDigitalNote), DisplayName: renamed.Title}}
		}); err != nil {
			t.Fatal(err)
		}
		rig.mu.Lock()
		toldBefore := len(rig.updated)
		rig.mu.Unlock()
		if err := rig.svc.Rename(uuid, strings.Repeat("é", MaxNameBytes/2+1)); !errors.Is(err, ErrNameTooLong) {
			t.Errorf("a name too long for META: %v", err)
		}
		if err := rig.svc.Rename(others[0]+"-not-held", "Mine"); !errors.Is(err, ErrNoSuchPage) {
			t.Errorf("renaming what is no Digital Note: %v", err)
		}
		if err := rig.svc.Rename(uuid, "Mine"); err != nil {
			t.Fatal(err)
		}
		got = rig.metas(3)[2]
		if got.Title != "Mine" || got.Summary != renamed.Summary || got.AsOfSeq != uint32(len(next)) || got.NamedBy != link.NamedByUser {
			t.Errorf("META of a name given by hand %+v", got)
		}
		listed := ""
		for _, n := range rig.svc.Status().Notes {
			if n.UUID == uuid {
				listed = n.Name
			}
		}
		if tab := rig.state.LoadSession().Tabs[0]; tab.DisplayName != "Mine" || listed != "Mine" {
			t.Errorf("the tab reads %q, the note is listed as %q", tab.DisplayName, listed)
		}
		if err := rig.svc.Rename(uuid, ""); err != nil {
			t.Fatal(err)
		}
		rig.metas(3)
		if tab := rig.state.LoadSession().Tabs[0]; tab.DisplayName != "Ideas" {
			t.Errorf("cleared, the tab reads %q", tab.DisplayName)
		}
		rig.mu.Lock()
		told := rig.updated[toldBefore:]
		rig.mu.Unlock()
		if len(told) < 2 || slices.ContainsFunc(told, func(of string) bool { return of != uuid }) {
			t.Errorf("the workspace was told %v of the two renames, want the note each time", told)
		}
	})
}

// META names who gave its title: a person for a name given in Sieve, and for as long as it stands
// there, the describer for the namer's, and nobody, with an empty title, for a notebook its tablet
// names, a diary included, and for one the namer has given no title yet.
func TestInkService_MetaSaysWhoNamedItsTitle(t *testing.T) {
	diary := logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"),
		pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	untitled := domain.NoteMetadata{Keywords: kitchen.Keywords, Summary: kitchen.Summary}
	for _, tc := range []struct {
		name        string
		records     []link.Record
		described   domain.NoteMetadata
		renameTo    string
		wantTitle   string
		wantNamedBy link.Namer
	}{
		{"the namer's title", inkLog(), kitchen, "", kitchen.Title, link.NamedByAI},
		{"a name given by hand", inkLog(), kitchen, "Mine", "Mine", link.NamedByUser},
		{"a notebook its tablet names", userTitledLog(), kitchen, "", "", ""},
		{"a diary", diary, kitchen, "", "", ""},
		{"a notebook the namer has not titled", inkLog(), untitled, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, tc.records)
				rig.enable(linkKey)
				rig.start()
				st := rig.settled("caught up", func(st Status) bool {
					return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(tc.records))
				})
				uuid, seq := st.Notes[0].UUID, uint32(len(tc.records))
				if err := rig.svc.keepDescription(uuid, seq, tc.described); err != nil {
					t.Fatal(err)
				}
				sent := 1
				if tc.renameTo != "" {
					rig.metas(sent)
					if err := rig.svc.Rename(uuid, tc.renameTo); err != nil {
						t.Fatal(err)
					}
					sent++
				}
				got := rig.metas(sent)[sent-1]
				if got.Title != tc.wantTitle || got.NamedBy != tc.wantNamedBy {
					t.Errorf("META title %q namedBy %q, want %q %q", got.Title, got.NamedBy, tc.wantTitle, tc.wantNamedBy)
				}
				if tc.renameTo == "" {
					return
				}
				rig.stop()
				next := append(append([]link.Record(nil), tc.records...), strokeAdd(page(1), stroke(9)))
				next[len(next)-1].Seq = uint32(len(next))
				rig.companion.SetRecords(next)
				again := domain.NoteMetadata{Title: "The namer, again", Keywords: kitchen.Keywords, Summary: "Revised."}
				if err := rig.svc.keepDescription(uuid, uint32(len(next)), again); err != nil {
					t.Fatal(err)
				}
				rig.start()
				if got := rig.metas(sent + 1)[sent]; got.Title != tc.renameTo || got.NamedBy != link.NamedByUser || got.Summary != again.Summary {
					t.Errorf("META after the namer described again: %+v, want the name %q kept as a person's", got, tc.renameTo)
				}
			})
		})
	}
}

// A notebook whose tablet marks its title as a person's is called by that title: its description
// goes as META with an empty title and the summary and keywords beside it, a person may name it,
// and handing naming back returns it to the title.
func TestInkService_ATitledNoteIsNamedByItsTabletUntilAPersonNamesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := userTitledLog()
		rig := newInkRig(t, records)
		rig.enable(linkKey)
		rig.start()
		st := rig.settled("caught up", func(st Status) bool {
			return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
		})
		uuid := st.Notes[0].UUID
		listed := func() SyncedNote { return rig.svc.Status().Notes[0] }
		if err := rig.svc.keepDescription(uuid, uint32(len(records)), kitchen); err != nil {
			t.Fatal(err)
		}
		got := rig.metas(1)[0]
		want := link.Meta{Note: noteID, Keywords: kitchen.Keywords, Categories: kitchen.Categories, Summary: kitchen.Summary, AsOfSeq: uint32(len(records))}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("META %+v, want %+v", got, want)
		}
		if n := listed(); n.Name != "Ideas" || n.NamedBy != NamedByTablet || n.NameFixed {
			t.Errorf("listed as %q, named by %q, name fixed %t", n.Name, n.NamedBy, n.NameFixed)
		}
		if err := rig.svc.Rename(uuid, "Mine"); err != nil {
			t.Fatalf("renaming a titled note: %v", err)
		}
		if got := rig.metas(2)[1]; got.Title != "Mine" {
			t.Errorf("META of a name given by hand %+v", got)
		}
		if n := listed(); n.Name != "Mine" || n.NamedBy != NamedByHand {
			t.Errorf("listed as %q, named by %q", n.Name, n.NamedBy)
		}
		if err := rig.svc.Rename(uuid, ""); err != nil {
			t.Fatal(err)
		}
		if n := listed(); n.Name != "Ideas" || n.NamedBy != NamedByTablet {
			t.Errorf("naming handed back: listed as %q, named by %q", n.Name, n.NamedBy)
		}
	})
}

// A title the tablet sends in a later header names the note when the tablet marks it a person's
// and it is not blank and differs from the one held, whoever named the note, and shows at once
// wherever the name shows: its open tab and its listing. An unmarked title leaves the namer's name
// and a name by hand; the same title sent again, a template change, leaves a name by hand as it
// is. Naming handed back on the tablet, its offered title then its mark removed, takes the name
// from a person too, and the namer names the note.
func TestInkService_ATitleSyncedFromTheTabletNamesTheNote(t *testing.T) {
	hand := []string{"user"}
	for _, tc := range []struct {
		name string
		// first and later are the tablet's titles in its first header and in the header it sends next;
		// firstMarked marks the first as a person's, and laterMark, when not nil, is the titled property sent after the later header.
		first, later string
		firstMarked  bool
		laterMark    []string
		// given is the name a person gives before the later header; "" gives none and has the namer describe the note.
		given    string
		wantName string
		wantBy   NamedBy
	}{
		{"over the namer's name", "", "Garden", false, hand, "", "Garden", NamedByTablet},
		{"over a name by hand", "Ideas", "Garden", true, hand, "Mine", "Garden", NamedByTablet},
		{"an unmarked title over the namer's name", "Ideas", "Garden", false, nil, "", kitchen.Title, NamedByNamer},
		{"an unmarked title over a name by hand", "Ideas", "Garden", false, nil, "Mine", "Mine", NamedByHand},
		{"the same title again", "Ideas", "Ideas", true, hand, "Mine", "Mine", NamedByHand},
		{"naming handed back", "Ideas", "Untitled 06/12", true, []string{}, "Mine", "Untitled 06/12", NamedByNamer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := inkLog()
				if tc.firstMarked {
					records = userTitledLog()
				}
				records[0].Title = tc.first
				rig := newInkRig(t, records)
				rig.enable(linkKey)
				rig.start()
				st := rig.settled("caught up", func(st Status) bool {
					return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
				})
				uuid := st.Notes[0].UUID
				if tc.given != "" {
					if err := rig.svc.Rename(uuid, tc.given); err != nil {
						t.Fatal(err)
					}
				}
				if err := rig.svc.keepDescription(uuid, uint32(len(records)), kitchen); err != nil {
					t.Fatal(err)
				}
				name := rig.svc.noteName(uuid)
				if _, err := rig.state.UpdateSession(func(session *domain.Session) {
					session.Tabs = []domain.Tab{{ID: uuid, Kind: string(KindDigitalNote), DisplayName: name}}
				}); err != nil {
					t.Fatal(err)
				}

				rig.stop()
				later := header(tc.later)
				later.Template = nil
				later.Seq = uint32(len(records) + 1)
				sent := append(append([]link.Record(nil), records...), later)
				if tc.laterMark != nil {
					mark := noteProperty("named-by", tc.laterMark...)
					mark.Seq = later.Seq + 1
					sent = append(sent, mark)
				}
				rig.companion.SetRecords(sent)
				rig.start()
				rig.settled("caught up", func(st Status) bool {
					return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == sent[len(sent)-1].Seq
				})
				if tab := rig.state.LoadSession().Tabs[0]; tab.DisplayName != tc.wantName {
					t.Errorf("the tab reads %q, want %q", tab.DisplayName, tc.wantName)
				}
				if n := rig.svc.Status().Notes[0]; n.Name != tc.wantName || n.NamedBy != tc.wantBy {
					t.Errorf("listed as %q, named by %q; want %q, %q", n.Name, n.NamedBy, tc.wantName, tc.wantBy)
				}
			})
		})
	}
}

// A diary chunk is named by its tablet, listed as NamedByTablet and NameFixed, and Rename refuses
// it. Clearing a description that had been sent to the tablet sends one empty META and then none;
// clearing one never sent sends nothing. It is listed as a chunk of its device's diary for its
// month with its header's created time, alike while its replica is open and from its face once the
// session has ended.
func TestInkService_ADiaryKeepsItsTabletsTitle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wasSent bool
	}{
		{"previously sent", true},
		{"never sent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"),
					pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				rig := newInkRig(t, records)
				rig.enable(linkKey)
				rig.start()
				st := rig.settled("caught up", func(st Status) bool {
					return connected(st) && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
				})
				uuid := st.Notes[0].UUID
				seq := uint32(len(records))
				if err := rig.svc.writeNoteMeta(uuid, func(nbs *services.NotebookService) (*domain.Notebook, error) {
					return nbs.Describe(uuid, kitchen, seq)
				}); err != nil {
					t.Fatal(err)
				}
				if tc.wasSent {
					if err := rig.svc.writeNoteMeta(uuid, func(nbs *services.NotebookService) (*domain.Notebook, error) {
						return nbs.MarkSent(uuid, seq)
					}); err != nil {
						t.Fatal(err)
					}
				}
				if err := rig.svc.clearDescription(uuid); err != nil {
					t.Fatal(err)
				}
				if tc.wasSent {
					got := rig.metas(1)[0]
					want := link.Meta{Note: noteID, AsOfSeq: seq}
					if fmt.Sprint(got) != fmt.Sprint(want) {
						t.Errorf("META %+v, want %+v", got, want)
					}
				}
				// Calling sendDescription again sends nothing further in either case.
				rig.svc.sendDescription(uuid)
				wantCount := 0
				if tc.wasSent {
					wantCount = 1
				}
				rig.metas(wantCount)
				if n := rig.svc.Status().Notes[0]; n.Name != "November" || n.NamedBy != NamedByTablet || !n.NameFixed {
					t.Errorf("listed as %q, named by %q, name fixed %t", n.Name, n.NamedBy, n.NameFixed)
				}
				if err := rig.svc.Rename(uuid, "Mine"); !errors.Is(err, ErrNamedByTablet) {
					t.Errorf("renaming a diary: %v", err)
				}
				open := rig.svc.Status().Notes[0]
				if !open.DiaryChunk() || open.Period != "2026-11" || open.DeviceID != aDevice.ID || !open.Created.Equal(time.UnixMilli(1_700_000_000_000)) {
					t.Errorf("listed from its replica as %+v", open)
				}
				rig.stop()
				if faced := rig.svc.Status().Notes[0]; faced.Type != open.Type || faced.Period != open.Period ||
					faced.DeviceID != open.DeviceID || !faced.Created.Equal(open.Created) {
					t.Errorf("listed from its face as %+v, from its replica as %+v", faced, open)
				}
				if nb, err := rig.svc.Notebook(uuid); err != nil || !nb.DiaryChunk() {
					t.Errorf("Notebook(%q) after stop: err=%v diary=%t", uuid, err, nb.DiaryChunk())
				}
			})
		})
	}
}

// namedLink is a link that is only ever asked whose it is.
type namedLink struct {
	radio.Link
	identity string
}

func (l namedLink) Identity() string { return l.identity }

// A note LIVE names that NOTES did not list is offered: its copy may not be deleted and it is not
// marked as gone from the tablet.
func TestInkService_ANoteNamedOnlyByLiveIsOffered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog()
		rig := newInkRig(t, records)
		written := testID(0xa7)
		rig.companion.Live = true
		rig.companion.LiveOf = written
		rig.enable(linkKey)
		rig.start()
		st := rig.settled("following the live note", func(st Status) bool {
			return connected(st) && rig.svc.Live().Note == written && rig.svc.Live().Container != ""
		})
		uuid := rig.svc.Live().Container
		for _, n := range st.Notes {
			if n.UUID == uuid && (n.Absent || n.Deletion != DeleteRefused) {
				t.Errorf("the note being written: %+v", n)
			}
		}
		if err := rig.svc.Delete(uuid); !errors.Is(err, ErrStillOffered) {
			t.Errorf("deleting the note being written: %v", err)
		}
		rig.stop()
	})
}

// BenchmarkNotebooks_SearchContent is one content search over 50 notebooks of 50 transcribed pages of
// about 2 KB each, the cost every keystroke in the sidebar search and the @ picker now pays.
func BenchmarkNotebooks_SearchContent(b *testing.B) {
	notebooks, _ := newTestNotebooks(b)
	svc := NewInkService(nil, notebooks, NewNoteStaging(b.TempDir()), NewPageLogs(notebooks), nil, nil, nil)
	paragraph := strings.Repeat("The worktop runs the length of the east wall and the sink sits under the window. ", 25)
	for n := range 50 {
		pages := make([]domain.SieveBlock, 50)
		for p := range pages {
			pages[p] = pageEntry(ident.New(), map[string]interface{}{AttrTranscriptKey: "k", "status": block.BlockStatusComplete,
				AttrTranscript: domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": paragraph})}})
		}
		nb, err := notebooks.Create(NewLoggedNotebook(NewHeaderFold(""), Provenance{Companion: companionID, SourceID: testID(byte(n))}).Born)
		if err != nil {
			b.Fatal(err)
		}
		setPages(b, notebooks, nb.UUID(), pages...)
	}
	criteria := domain.SearchCriteria{Terms: "nowhere in any page", Fields: domain.SearchFields{domain.SearchName, domain.SearchContent}}
	b.ResetTimer()
	for b.Loop() {
		svc.searchNotebooks(criteria)
	}
}

// A notebook opens read-only: a patch, a retry and a replace aimed at one of its pages or at a block of a
// page's transcript are refused and change nothing, and find is offered in it while replace is not. A page's
// retry is its kind's to answer, which refuses it here, with nothing to transcribe with; a transcript block
// runs no job of its own.
func TestNotebooks_RefuseEditsAtAPageOrATranscriptBlock(t *testing.T) {
	rig := newInkRig(t, nil)
	svc := rig.svc
	uuid := newNotebook(t, svc, "Kitchen", nil)
	measured := domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "The worktop is 2400 by 600"})
	setPages(t, svc.notebooks, uuid, pageEntry(page(1).String(), map[string]interface{}{AttrTranscript: domain.Elements{measured},
		AttrTranscriptKey: "k", "status": block.BlockStatusComplete}))
	es, _ := openInEditor(t, rig.svcStore, svc.notebooks, uuid)
	engine := editor.NewInspectionEngine(es)
	engine.Register(editor.NewFindInspector(es), editor.ScopeDocument)
	stored := func() int64 {
		t.Helper()
		c, err := svc.notebooks.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		return int64(c.Version())
	}
	version := stored()

	for _, target := range []struct{ name, id string }{{"a page", page(1).String()}, {"a transcript block", measured.ID}} {
		for _, verb := range []struct {
			name string
			do   func(id string) error
		}{
			{"patch", func(id string) error {
				return es.HandleBlockOp(uuid, block.BlockOp{Type: "update-block", BlockID: id, Kind: KindInkPage, Attrs: map[string]interface{}{"content": "x"}})
			}},
			{"retry", func(id string) error { return es.RetryBlockJob(uuid, id) }},
			{"replace", func(id string) error {
				return es.ReplaceText(uuid, domain.TextEdit{BlockID: id, Quote: "2400", Replacement: "2500", Grain: domain.GrainLiteral})
			}},
		} {
			want := editor.ErrNotDocument
			if verb.name == "retry" {
				want = ErrNoTranscriber
			}
			err := verb.do(target.id)
			if verb.name == "retry" && target.name == "a transcript block" {
				if err == nil || errors.Is(err, ErrNoTranscriber) {
					t.Errorf("retry at a transcript block: %v, want it refused as no page", err)
				}
			} else if !errors.Is(err, want) {
				t.Errorf("%s at %s: %v, want %v", verb.name, target.name, err, want)
			}
		}
	}
	if v := stored(); v != version {
		t.Errorf("a refused edit wrote the notebook: version %d → %d", version, v)
	}
	if abilities := engine.AbilitiesOf(uuid); !abilities[domain.FeatureFind] || abilities[domain.AbilityReplace] {
		t.Errorf("abilities in a notebook = %v, want find and not replace", abilities)
	}
}

// The package sits below the editor and the AI subsystem: EditorService and the
// composition root call it, never the reverse.
func TestInk_ImportsNothingAboveIt(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("ImportDir: %v", err)
	}
	for _, path := range pkg.Imports {
		switch path {
		case "sieve/sieve/editor", "sieve/sieve/ai", "sieve/requesthandlers":
			t.Errorf("imports %s", path)
		}
	}
}

// A session knows how far its tablet holds a note it offered on this connection from whichever
// said most: the head it listed, the head it answered an OPEN with, the last record it sent. A
// note LIVE named is offered though nothing of it is known yet, and one the tablet has said
// nothing of is not offered.
func TestSessionRun_KnowsTheHeadOfEachNoteItsTabletOffered(t *testing.T) {
	listed, live, sent, both, unheard := testID(0xa1), testID(0xa2), testID(0xa3), testID(0xa4), testID(0xa5)
	r := &sessionRun{listed: map[link.ID]uint32{listed: 4, both: 4}}
	r.named = map[link.ID]bool{live: true}
	r.hear(sent, 3)
	r.hear(sent, 7)
	r.hear(sent, 5)
	r.hear(both, 9)
	for _, tc := range []struct {
		name    string
		note    link.ID
		head    uint32
		offered bool
	}{
		{"listed", listed, 4, true},
		{"named by LIVE and nothing sent", live, 0, true},
		{"sent, never listed", sent, 7, true},
		{"listed, then sent past its listing", both, 9, true},
		{"nothing said of it", unheard, 0, false},
	} {
		if head, offered := r.knownHead(tc.note); head != tc.head || offered != tc.offered {
			t.Errorf("%s: head %d offered %v, want %d %v", tc.name, head, offered, tc.head, tc.offered)
		}
	}
}

// heldPasses is the pass of a descriptionSender under test: each waits for release, and it counts
// the passes begun and the most that ran at once.
type heldPasses struct {
	release chan struct{}

	mu                   sync.Mutex
	running, begun, most int
}

func (h *heldPasses) pass() {
	h.mu.Lock()
	h.begun++
	h.running++
	h.most = max(h.most, h.running)
	h.mu.Unlock()
	<-h.release
	h.mu.Lock()
	h.running--
	h.mu.Unlock()
}

// counts is the passes begun and the most that ran at once.
func (h *heldPasses) counts() (begun, most int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.begun, h.most
}

// The listings a session hears while a pass over its descriptions runs are served by one more pass,
// after it and never beside it, however many there are.
func TestDescriptionSender_ListingsDuringAPassMakeOneMoreAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldPasses{release: make(chan struct{})}
		sender := newDescriptionSender(held.pass)
		sender.ask()
		synctest.Wait()
		sender.ask()
		sender.ask()
		sender.ask()
		synctest.Wait()
		close(held.release)
		synctest.Wait()
		sender.end()
		if begun, most := held.counts(); begun != 2 || most != 1 {
			t.Errorf("%d passes, at most %d at once; want 2, one at a time", begun, most)
		}
	})
}

// A session's end waits for the pass over its descriptions under way, and no pass begins after it.
func TestDescriptionSender_EndWaitsForThePassUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldPasses{release: make(chan struct{})}
		sender := newDescriptionSender(held.pass)
		sender.ask()
		synctest.Wait()
		ended := make(chan struct{})
		go func() { sender.end(); close(ended) }()
		synctest.Wait()
		select {
		case <-ended:
			t.Fatal("the end returned while a pass was under way")
		default:
		}
		close(held.release)
		<-ended
		sender.ask()
		synctest.Wait()
		if begun, _ := held.counts(); begun != 1 {
			t.Errorf("%d passes, want the one under way at the end and none after", begun)
		}
	})
}
