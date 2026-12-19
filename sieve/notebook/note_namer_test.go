package notebook

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"sieve/sieve/clocktest"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
	"sieve/store"
)

// fakeDescriber answers every description with answer, or err, at tier, and keeps the pages it
// was shown. While hold is set each description waits for it to close.
type fakeDescriber struct {
	mu     sync.Mutex
	tier   domain.Tier
	answer domain.NoteMetadata
	err    error
	hold   chan struct{}
	shown  [][]domain.Address
}

func (d *fakeDescriber) Tier() domain.Tier {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tier
}

func (d *fakeDescriber) DescribeNote(_ string, pages []domain.Address) (domain.NoteMetadata, error) {
	d.mu.Lock()
	d.shown = append(d.shown, pages)
	hold, answer, err := d.hold, d.answer, d.err
	d.mu.Unlock()
	if hold != nil {
		<-hold
	}
	return answer, err
}

func (d *fakeDescriber) calls() [][]domain.Address {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.shown)
}

func (d *fakeDescriber) set(change func(*fakeDescriber)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(d)
}

// kitchen is what the fake describer says of a note.
var kitchen = domain.NoteMetadata{Title: "Kitchen extension planning", Keywords: []string{"extension", "budget, rough"},
	Categories: []string{"Home"}, Summary: "Plans for the kitchen. A rough budget."}

// namerRig is an imagesRig whose note is named by a namer on a fake clock, with a settle time of
// ten seconds, a fake describer and the real job engine. The note's log last changed at the
// clock's start.
type namerRig struct {
	*imagesRig
	state     services.StateService
	clock     *clocktest.Clock
	describer *fakeDescriber
	tracker   *services.JobTracker
	engine    services.JobEngine
	namer     *NoteNamer
}

const testSettle = 10 * time.Second

func newNamerRig(t *testing.T, records ...link.Record) *namerRig {
	t.Helper()
	rig := &namerRig{imagesRig: newImagesRig(t, records...), clock: clocktest.New(),
		describer: &fakeDescriber{tier: domain.TierSmart, answer: kitchen}, tracker: services.NewJobTracker(nil)}
	state, err := services.NewStateService(rig.st, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.SettleSeconds = int(testSettle / time.Second)
	}); err != nil {
		t.Fatal(err)
	}
	rig.state, rig.svc.settings = state, state
	rig.engine = newTestEngine(t, rig.tracker)
	rig.changedAt(rig.clock.Now())
	rig.namer = rig.newNamer()
	return rig
}

// changedAt makes the note's face say its block was last saved at at, writing
// the store-stamped modified time into its stored .meta through the store, then
// reading it back so the store's index holds it whole.
func (rig *namerRig) changedAt(at time.Time) {
	rig.t.Helper()
	stored, err := rig.store.Load(domain.DigitalInk, rig.uuid())
	if err != nil {
		rig.t.Fatal(err)
	}
	ms := stored.(store.MetaStorable)
	meta := maps.Clone(ms.Meta())
	meta["modified"] = at.Local().Format("2006-01-02T15:04:05")
	ms.SetMeta(meta)
	if _, err := rig.store.SaveMeta(ms); err != nil {
		rig.t.Fatal(err)
	}
	if _, err := rig.store.Load(ms.Category(), ms.Key()); err != nil {
		rig.t.Fatal(err)
	}
}

// nameNow asks the namer to name the note now and waits until no naming job is queued or running.
func (rig *namerRig) nameNow() error {
	rig.t.Helper()
	err := rig.namer.NameNow(context.Background(), rig.uuid())
	rig.settled(0)
	return err
}

// newNamer is a namer over the rig, started, as a Sieve starting again builds it.
func (rig *namerRig) newNamer() *NoteNamer {
	n := newNoteNamer(rig.svc, rig.images, rig.describer, rig.engine)
	n.now, n.afterFunc = rig.clock.Now, rig.clock.AfterFunc
	n.start()
	rig.t.Cleanup(n.stop)
	return n
}

// commit appends records to the replica and tells the namer of each, as a session does.
func (rig *namerRig) commit(records ...link.Record) {
	rig.t.Helper()
	for _, r := range records {
		rig.append(r)
		rig.namer.RecordCommitted(rig.uuid(), noteID, rig.appended[len(rig.appended)-1])
	}
}

// settled advances the clock by d, waits for what that sets going, and fails the test if a naming
// job is then still queued or running.
func (rig *namerRig) settled(d time.Duration) {
	rig.t.Helper()
	rig.clock.Advance(d)
	synctest.Wait()
	rig.namer.mu.Lock()
	naming := 0
	for _, note := range rig.namer.held {
		if note.job {
			naming++
		}
	}
	rig.namer.mu.Unlock()
	if jobs := len(rig.tracker.Active()) + len(rig.tracker.Queued()); naming+jobs != 0 {
		rig.t.Fatalf("settled with %d notes naming and %d jobs queued or running", naming, jobs)
	}
}

// meta is the notebook's .meta as a fresh store reads it.
func (rig *namerRig) meta() domain.NotebookMeta {
	rig.t.Helper()
	c, err := reopen(rig.t, rig.st).Load(rig.uuid())
	if err != nil {
		rig.t.Fatal(err)
	}
	return c.NotebookMeta()
}

// A note is named once it has gone the settle time without a record, counted from its face's last
// save for one found there: one job, shown its pages in order, whose description is kept in
// .meta, keywords whole and tags unbroken by a comma, the tablet's title left in the block, the
// version unmoved, and every tab of the note renamed. A named, unchanged note is not named again,
// by this namer or the next.
func TestNoteNamer_NamesANoteOnceItHasSettled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		if _, err := rig.state.UpdateSession(func(session *domain.Session) {
			session.Tabs = []domain.Tab{{ID: rig.uuid(), Kind: KindDigitalNote, DisplayName: "Ideas"}, {ID: "other", DisplayName: "Other"}}
		}); err != nil {
			t.Fatal(err)
		}
		version := rig.notebook().Version()

		rig.settled(0)
		rig.settled(9 * time.Second)
		rig.commit(strokeAdd(page(2), stroke(7)))
		rig.settled(5 * time.Second)
		if calls := rig.describer.calls(); len(calls) != 0 {
			t.Fatalf("described %d times before the note settled", len(calls))
		}
		rig.settled(5 * time.Second)
		calls := rig.describer.calls()
		if len(calls) != 1 {
			t.Fatalf("described %d times once the note settled, want 1", len(calls))
		}
		want := []domain.Address{rig.image(0).Address, rig.image(1).Address}
		if !slices.EqualFunc(calls[0], want, domain.Address.Equal) {
			t.Errorf("shown %v, want the page images in page order %v", calls[0], want)
		}

		meta := rig.meta()
		for key, want := range map[string]string{
			"display_name": kitchen.Title, "summary": kitchen.Summary, "tags": "[extension, budget; rough]",
			"note_keywords": `["extension","budget, rough"]`, "note_categories": `["Home"]`, "note_meta_seq": "7",
			"note_title": "Ideas", "note_synced_seq": "6",
		} {
			if meta[key] != want {
				t.Errorf(".meta %s = %q, want %q", key, meta[key], want)
			}
		}
		if got := domain.NewDocumentMeta(meta, nil).Tags(); !slices.Equal(got, []string{"extension", "budget; rough"}) {
			t.Errorf("tags read back as %q", got)
		}
		if c := rig.notebook(); c.Title() != "Ideas" {
			t.Errorf("the notebook's title is %q at version %d, want the tablet's at %d", c.Title(), c.Version(), version)
		}
		tabs := rig.state.LoadSession().Tabs
		if tabs[0].DisplayName != kitchen.Title || tabs[1].DisplayName != "Other" {
			t.Errorf("tabs are named %q and %q", tabs[0].DisplayName, tabs[1].DisplayName)
		}
		if notes := rig.svc.Status().Notes; len(notes) != 1 || notes[0].Name != kitchen.Title || notes[0].Title != "Ideas" {
			t.Errorf("Status lists %+v", notes)
		}

		rig.settled(time.Minute)
		rig.namer.stop()
		rig.namer = rig.newNamer()
		rig.settled(0)
		rig.settled(time.Minute)
		if calls := rig.describer.calls(); len(calls) != 1 {
			t.Errorf("a named, unchanged note was described %d times", len(calls))
		}
	})
}

// A note is named whether or not the tablet shows it live.
func TestNoteNamer_TheLiveNoteIsNamedToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		rig.namer.LiveChanged(LiveNote{Container: rig.uuid(), Note: noteID, Page: page(1)})
		rig.settled(0)
		rig.settled(testSettle)
		if calls := rig.describer.calls(); len(calls) != 1 {
			t.Errorf("the live note, settled, was described %d times", len(calls))
		}
	})
}

// A note found on its face when the namer starts settles the settle time after its block was last
// saved, so one quiet for longer is named at once and one saved just before waits only the rest.
func TestNoteNamer_SettlesFromTheFacesLastSaveAcrossARestart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		saved time.Duration
		// wait is how long after the new namer starts the note is named.
		wait time.Duration
	}{
		{"quiet for an hour", -time.Hour, 0},
		{"saved four seconds before", -4 * time.Second, testSettle - 4*time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newNamerRig(t, inkLog()...)
				rig.namer.stop()
				rig.changedAt(rig.clock.Now().Add(tc.saved))
				rig.namer = rig.newNamer()
				if tc.wait > 0 {
					rig.settled(tc.wait - time.Second)
					if calls := rig.describer.calls(); len(calls) != 0 {
						t.Fatalf("described %d times before the note settled", len(calls))
					}
					rig.settled(time.Second)
				} else {
					rig.settled(0)
				}
				if calls := rig.describer.calls(); len(calls) != 1 {
					t.Errorf("described %d times once settled, want 1", len(calls))
				}
			})
		})
	}
}

// NameNow names a note at once, unsettled and already described alike, and does nothing while its
// job runs, nor does the note settling meanwhile.
func TestNoteNamer_NameNowNamesANoteAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		if err := rig.nameNow(); err != nil {
			t.Fatal(err)
		}
		if calls := rig.describer.calls(); len(calls) != 1 || rig.meta()["note_meta_seq"] != "6" {
			t.Fatalf("an unsettled note asked for: %d descriptions, of seq %s", len(calls), rig.meta()["note_meta_seq"])
		}
		if err := rig.nameNow(); err != nil {
			t.Fatal(err)
		}
		if calls := rig.describer.calls(); len(calls) != 2 {
			t.Fatalf("a described note asked for again: %d descriptions, want 2", len(calls))
		}

		rig.commit(strokeAdd(page(1), stroke(9)))
		hold := make(chan struct{})
		rig.describer.set(func(d *fakeDescriber) { d.hold = hold })
		if err := rig.namer.NameNow(context.Background(), rig.uuid()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if calls := rig.describer.calls(); len(calls) != 3 {
			t.Fatalf("%d descriptions, want the held job's third", len(calls))
		}
		if err := rig.namer.NameNow(context.Background(), rig.uuid()); err != nil {
			t.Fatal(err)
		}
		rig.clock.Advance(testSettle)
		synctest.Wait()
		if calls := rig.describer.calls(); len(calls) != 3 {
			t.Fatalf("asked again while its job ran: %d descriptions, want 3", len(calls))
		}
		close(hold)
		rig.settled(0)
		if calls := rig.describer.calls(); len(calls) != 3 || rig.meta()["note_meta_seq"] != "7" {
			t.Errorf("%d descriptions, of seq %s, want 3 of the record committed before the job", len(calls), rig.meta()["note_meta_seq"])
		}
	})
}

// A name given by hand is kept, by the namer and by NameNow alike, while they keep the summary and
// keywords current; cleared, the note is called by its tablet's title, which the namer then keeps
// when the tablet marks it a person's, and otherwise the namer, finding it undescribed, names it
// again once it has settled.
func TestNoteNamer_KeepsANameGivenByHandUntilItIsCleared(t *testing.T) {
	for _, tc := range []struct {
		name      string
		log       []link.Record
		cleared   string
		renamed   string
		clearedBy NamedBy
		// seq is the seq of the log's last record, the one a description is of.
		seq string
	}{
		{"a title with no mark", inkLog(), "Ideas", "Kitchen, again", NamedByNamer, "6"},
		{"a title marked as a person's", userTitledLog(), "Ideas", "Ideas", NamedByTablet, "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newNamerRig(t, tc.log...)
				if _, err := rig.svc.Rename(rig.uuid(), "  My kitchen  "); err != nil {
					t.Fatal(err)
				}
				named := func(name, summary, seq string) {
					t.Helper()
					meta := rig.meta()
					d, _, _ := meta.Description()
					if meta.Name() != name || d.Summary != summary || meta["note_meta_seq"] != seq {
						t.Errorf("named %q, summary %q, of seq %q; want %q, %q, %q", meta.Name(), d.Summary, meta["note_meta_seq"], name, summary, seq)
					}
				}
				named("My kitchen", "", "")
				rig.settled(testSettle)
				named("My kitchen", kitchen.Summary, tc.seq)

				rig.describer.set(func(d *fakeDescriber) { d.answer = domain.NoteMetadata{Title: "Kitchen, again", Summary: "Revised."} })
				if err := rig.nameNow(); err != nil {
					t.Fatal(err)
				}
				named("My kitchen", "Revised.", tc.seq)

				if _, err := rig.svc.Rename(rig.uuid(), ""); err != nil {
					t.Fatal(err)
				}
				if by := rig.meta().NamedBy(); by != tc.clearedBy {
					t.Errorf("cleared, named by %q, want %q", by, tc.clearedBy)
				}
				named(tc.cleared, "Revised.", "")
				rig.settled(0)
				if calls := rig.describer.calls(); len(calls) != 3 {
					t.Errorf("described %d times, want 3", len(calls))
				}
				named(tc.renamed, "Revised.", tc.seq)
			})
		})
	}
}

// A diary chunk is never described on settle (though it is still handed off to the settled
// listener), and a chunk carrying a month's description from before loses it on the namer's first
// wake while keeping its tablet's name.
func TestNoteNamer_DiaryIsNotDescribed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, logOf(header("November"), noteProperty("type", "diary"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))...)
		ears := rig.listen(true)
		rig.settled(testSettle)
		if calls := rig.describer.calls(); len(calls) != 0 {
			t.Errorf("described a diary %d times, want 0", len(calls))
		}
		if got := ears.seqs(); len(got) != 1 {
			t.Errorf("handed settled diary %d times, want 1", len(got))
		}
		meta := rig.meta()
		d, _, _ := meta.Description()
		if meta.Titled("November").Name() != "November" || !d.Empty() || meta.NamedBy() != NamedByTablet {
			t.Errorf("diary after settle: name %q, by %q, desc %+v", meta.Titled("November").Name(), meta.NamedBy(), d)
		}

		// A diary chunk already holding a description loses it when a namer meets it.
		if _, err := rig.svc.writeDescription(rig.uuid(), kitchen, 4); err != nil {
			t.Fatal(err)
		}
		rig.namer.stop()
		rig.namer = rig.newNamer()
		rig.settled(0)
		if calls := rig.describer.calls(); len(calls) != 0 {
			t.Errorf("described a diary %d times after restart, want 0", len(calls))
		}
		meta = rig.meta()
		d, _, _ = meta.Description()
		if meta.Titled("November").Name() != "November" || (meta["display_name"] != "" && meta["display_name"] != "null") || !d.Empty() || meta.NamedBy() != NamedByTablet {
			t.Errorf("diary after clearing: name %q (display_name %q, by %q), desc %+v", meta.Titled("November").Name(), meta["display_name"], meta.NamedBy(), d)
		}
	})
}

// NameNow refuses a note it cannot name now, submitting nothing, and Refusal says why in words.
func TestNoteNamer_NameNowRefusesWhatItCannotName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		log   []link.Record
		block func(*namerRig)
		uuid  func(*namerRig) string
		want  error
		says  string
	}{
		{"a dumb tier", inkLog(), func(rig *namerRig) { rig.describer.set(func(d *fakeDescriber) { d.tier = domain.TierDumb }) },
			nil, ErrNamingUnavailable, "No AI is configured"},
		{"a diary", logOf(header("November"), noteProperty("type", "diary"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1))), func(*namerRig) {},
			nil, ErrDiaryNotDescribed, "diary"},
		{"no ink", logOf(header("Blank"), pageAdd(page(1), 0, nil, link.BoundsFixed)), func(*namerRig) {},
			nil, ErrNoInk, "no ink"},
		{"no drawer", inkLog(), func(rig *namerRig) { rig.drawer.err = fmt.Errorf("%w: no window", ErrNoDrawer) },
			nil, ErrNoDrawer, "Open Sieve's window"},
		{"not a note", inkLog(), func(*namerRig) {}, func(*namerRig) string { return "no-such-container" },
			ErrNoSuchPage, "not a notebook"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newNamerRig(t, tc.log...)
				tc.block(rig)
				uuid := rig.uuid()
				if tc.uuid != nil {
					uuid = tc.uuid(rig)
				}
				err := rig.namer.NameNow(context.Background(), uuid)
				if !errors.Is(err, tc.want) {
					t.Fatalf("NameNow = %v, want %v", err, tc.want)
				}
				if says := rig.namer.Refusal(err); !strings.Contains(says, tc.says) {
					t.Errorf("Refusal = %q, want it to say %q", says, tc.says)
				}
				rig.settled(0)
				if calls := rig.describer.calls(); len(calls) != 0 {
					t.Errorf("described %d times", len(calls))
				}
			})
		})
	}
}

// A note has one job at a time. A record committed while it runs leaves the job to keep what it
// found, of the seq it began at, and the note due for the newer seq: it is named again once it
// settles again.
func TestNoteNamer_ARecordDuringTheJobLeavesTheNoteDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		hold := make(chan struct{})
		rig.describer.set(func(d *fakeDescriber) { d.hold = hold })
		rig.settled(0)
		rig.clock.Advance(testSettle)
		synctest.Wait()
		if calls := rig.describer.calls(); len(calls) != 1 {
			t.Fatalf("%d descriptions, want the held job's one", len(calls))
		}
		rig.commit(strokeAdd(page(1), stroke(8)))
		rig.clock.Advance(time.Minute)
		if calls := rig.describer.calls(); len(calls) != 1 {
			t.Fatalf("a second job began while the first ran: %d", len(calls))
		}
		rig.describer.set(func(d *fakeDescriber) { d.hold = nil })
		close(hold)
		rig.settled(0)
		rig.settled(0)
		calls := rig.describer.calls()
		if len(calls) != 2 {
			t.Fatalf("described %d times, want again for the newer seq", len(calls))
		}
		if got := rig.meta()["note_meta_seq"]; got != "7" {
			t.Errorf("the last description is of seq %s, want 7", got)
		}
	})
}

// At most the first eight pages are shown, in page order.
func TestNoteNamer_ShowsAtMostTheFirstEightPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ops := []link.Record{header("Long")}
		for i := byte(0); i < 10; i++ {
			ops = append(ops, pageAdd(page(i), uint32(i), nil, link.BoundsFixed), strokeAdd(page(i), stroke(i)))
		}
		rig := newNamerRig(t, ops...)
		rig.settled(0)
		rig.settled(testSettle)
		calls := rig.describer.calls()
		if len(calls) != 1 || len(calls[0]) != maxNamedPages {
			t.Fatalf("shown %v", calls)
		}
		for i, addr := range calls[0] {
			if want := rig.image(i).Address; !addr.Equal(want) {
				t.Errorf("image %d is %v, want %v", i, addr, want)
			}
		}
	})
}

// A note is not described while its pages cannot be drawn or the AI's tier is dumb, nor ever while
// it holds no ink: it stays due, and is tried again after a pause that doubles, until it can be.
func TestNoteNamer_ANoteThatCannotBeDescribedNowStaysDue(t *testing.T) {
	for _, tc := range []struct {
		name string
		log  []link.Record
		// block makes describing fail now, and unblock lets it succeed.
		block, unblock func(*namerRig)
		// attempts counts the tries made so far.
		attempts func(*namerRig) int
	}{
		{"no drawer", inkLog(),
			func(rig *namerRig) { rig.drawer.err = fmt.Errorf("%w: no window", ErrNoDrawer) },
			func(rig *namerRig) { rig.drawer.mu.Lock(); rig.drawer.err = nil; rig.drawer.mu.Unlock() },
			func(rig *namerRig) int { return len(rig.drawer.drawings()) }},
		{"a dumb tier", inkLog(),
			func(rig *namerRig) { rig.describer.set(func(d *fakeDescriber) { d.tier = domain.TierDumb }) },
			func(rig *namerRig) { rig.describer.set(func(d *fakeDescriber) { d.tier = domain.TierSmart }) },
			nil},
		{"no ink", logOf(header("Blank"), pageAdd(page(1), 0, nil, link.BoundsFixed)),
			func(*namerRig) {},
			func(rig *namerRig) { rig.commit(strokeAdd(page(1), stroke(1))); rig.clock.Advance(testSettle) },
			nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newNamerRig(t, tc.log...)
				tc.block(rig)
				rig.settled(0)
				rig.settled(testSettle)
				if tc.attempts != nil && tc.attempts(rig) == 0 {
					t.Fatal("no attempt was made once the note settled")
				}
				tried := 0
				if tc.attempts != nil {
					tried = tc.attempts(rig)
					rig.settled(retryBase - time.Second)
					if got := tc.attempts(rig); got != tried {
						t.Errorf("tried again within the pause: %d → %d", tried, got)
					}
					rig.settled(time.Second)
					if got := tc.attempts(rig); got <= tried {
						t.Errorf("not tried again after the pause")
					}
				}
				if calls := rig.describer.calls(); len(calls) != 0 || len(rig.drawer.drawings()) > 0 && tc.attempts == nil {
					t.Fatalf("described %d times, drew %d pages", len(calls), len(rig.drawer.drawings()))
				}
				tc.unblock(rig)
				rig.settled(retryMax)
				if calls := rig.describer.calls(); len(calls) != 1 {
					t.Errorf("described %d times once it could be, want 1", len(calls))
				}
			})
		})
	}
}

// A describer that fails leaves the note undescribed and is not asked again until the note's log
// moves.
func TestNoteNamer_AFailedDescriptionWaitsForTheNoteToChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		rig.describer.set(func(d *fakeDescriber) { d.err = errors.New("the model said nothing") })
		rig.settled(0)
		rig.settled(testSettle)
		rig.settled(time.Hour)
		if calls := rig.describer.calls(); len(calls) != 1 {
			t.Fatalf("a failed description was asked for %d times", len(calls))
		}
		if _, ok := rig.meta()["note_meta_seq"]; ok {
			t.Error("a failed description was kept")
		}
		rig.describer.set(func(d *fakeDescriber) { d.err = nil })
		rig.commit(strokeAdd(page(1), stroke(9)))
		rig.settled(testSettle)
		if calls := rig.describer.calls(); len(calls) != 2 || rig.meta()["note_meta_seq"] != "7" {
			t.Errorf("after the note changed: %d descriptions, of seq %s", len(calls), rig.meta()["note_meta_seq"])
		}
	})
}

// A job the namer began by itself answers for every seq known when it began, so a log that reads
// short of the seq the namer was told is described once, until a later record is committed.
func TestNoteNamer_ALogThatReadsShortIsDescribedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		rig.settled(0)
		rig.namer.RecordCommitted(rig.uuid(), noteID, link.Record{Seq: 8})
		rig.settled(testSettle)
		for i := 0; i < 5; i++ {
			rig.settled(time.Hour)
		}
		if calls := rig.describer.calls(); len(calls) != 1 || rig.meta()["note_meta_seq"] != "6" {
			t.Fatalf("described %d times, of seq %s; want once, of the seq read", len(calls), rig.meta()["note_meta_seq"])
		}
		rig.namer.RecordCommitted(rig.uuid(), noteID, link.Record{Seq: 9})
		rig.settled(testSettle)
		if calls := rig.describer.calls(); len(calls) != 2 {
			t.Errorf("described %d times after a later record, want 2", len(calls))
		}
	})
}

// A note whose log is published or restarted is not settled until a settle time after the namer
// hears it, and is then due at the seq its attrs stand at.
func TestNoteNamer_ARestartedLogSettlesFromWhenItIsHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		rig.settled(0)
		rig.settled(testSettle)
		rig.append(strokeAdd(page(1), stroke(9)))
		rig.namer.LogRestarted(rig.uuid(), noteID)
		rig.settled(testSettle / 2)
		if calls := rig.describer.calls(); len(calls) != 1 {
			t.Fatalf("described %d times before the restarted log settled", len(calls))
		}
		rig.settled(testSettle)
		if calls := rig.describer.calls(); len(calls) != 2 || rig.meta()["note_meta_seq"] != "7" {
			t.Errorf("after the restarted log settled: %d descriptions, of seq %s", len(calls), rig.meta()["note_meta_seq"])
		}
	})
}

// A note due again is not due sooner than a settle time after the namer last asked the describer
// of it, and the namer records that asking for a job it began by itself and not for NameNow.
func TestNoteNamer_AsksOfANoteAtMostOnceInASettleTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		if err := rig.nameNow(); err != nil {
			t.Fatal(err)
		}
		held := func() namedNote {
			rig.namer.mu.Lock()
			defer rig.namer.mu.Unlock()
			return *rig.namer.held[rig.uuid()]
		}
		if asked := held().asked; !asked.IsZero() {
			t.Fatalf("NameNow counted as the namer asking, at %v", asked)
		}
		rig.commit(strokeAdd(page(1), stroke(8)))
		rig.settled(testSettle)
		asked := rig.clock.Now()
		if got := held().asked; !got.Equal(asked) {
			t.Fatalf("the namer's own job asked at %v, want %v", got, asked)
		}
		due := namedNote{seq: 9, described: 7, last: asked.Add(-time.Hour), asked: asked}
		if at, ok := rig.namer.dueAt(&due, testSettle); !ok || !at.Equal(asked.Add(testSettle)) {
			t.Errorf("due at %v (%v), want a settle time after the describer was asked, %v", at, ok, asked.Add(testSettle))
		}
	})
}

// The job is named for the note and shown where jobs are while it runs.
func TestNoteNamer_TheJobIsLabelledWithTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		hold := make(chan struct{})
		rig.describer.set(func(d *fakeDescriber) { d.hold = hold })
		rig.settled(0)
		rig.clock.Advance(testSettle)
		synctest.Wait()
		active := rig.tracker.Active()
		if len(active) != 1 {
			t.Fatalf("%d jobs running, want the held one", len(active))
		}
		job := active[0]
		if job.JobID != "name-note:"+rig.uuid() || job.Label != "Naming Ideas" || job.DocID != rig.uuid() || job.Category != "ai" {
			t.Errorf("the job is %+v", job)
		}
		close(hold)
		rig.settled(0)
	})
}

// settledEars is a SettledNoteListener that keeps the seq each hand-off is since and answers answer.
type settledEars struct {
	mu     sync.Mutex
	answer bool
	heard  []uint32
}

func (e *settledEars) NoteSettled(_ string, since uint32) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.heard = append(e.heard, since)
	return e.answer
}

func (e *settledEars) seqs() []uint32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.heard)
}

// listen makes a listener answering answer the namer's, and answers it.
func (rig *namerRig) listen(answer bool) *settledEars {
	ears := &settledEars{answer: answer}
	rig.namer.OnSettled(ears)
	return ears
}

// The namer hands a settled note on once for each seq, with the seq it was last handed on at: at the start, a note with records past its
// stored description is handed on and, once described, one without is not; a record is handed on
// once the note settles again, and not before, one that came before the namer had read the faces
// included; and a note named by hand before it settles is still handed on.
func TestNoteNamer_HandsASettledNoteOnOncePerSeq(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		ears := rig.listen(true)
		rig.settled(testSettle)
		if got := ears.seqs(); !slices.Equal(got, []uint32{0}) {
			t.Fatalf("at the start, a note never described was handed on since %v, want [0]", got)
		}
		rig.settled(3 * testSettle)
		if got := ears.seqs(); len(got) != 1 {
			t.Fatalf("an unchanged note was handed on again: %v", got)
		}

		rig.namer.stop()
		rig.namer = rig.newNamer()
		restarted := rig.listen(true)
		rig.settled(2 * testSettle)
		if got := restarted.seqs(); len(got) != 0 {
			t.Fatalf("at the start, a note described at its seq was handed on since %v", got)
		}

		rig.commit(strokeAdd(page(2), stroke(7)))
		rig.settled(testSettle / 2)
		if got := restarted.seqs(); len(got) != 0 {
			t.Fatalf("handed on before it settled: %v", got)
		}
		rig.settled(testSettle)
		if got := restarted.seqs(); !slices.Equal(got, []uint32{6}) {
			t.Fatalf("after a record, handed on since %v, want [6]", got)
		}

		rig.commit(strokeAdd(page(2), stroke(8)))
		if err := rig.nameNow(); err != nil {
			t.Fatal(err)
		}
		rig.settled(testSettle)
		if got := restarted.seqs(); !slices.Equal(got, []uint32{6, 7}) {
			t.Errorf("a note named by hand before it settled was handed on since %v, want [6 7]", got)
		}

		rig.namer.stop()
		rig.namer = rig.newNamer()
		early := rig.listen(true)
		rig.commit(strokeAdd(page(2), stroke(9)))
		rig.settled(0)
		rig.settled(2 * testSettle)
		if got := early.seqs(); !slices.Equal(got, []uint32{8}) {
			t.Errorf("a record before the faces were read: handed on since %v, want [8]", got)
		}
	})
}

// A hand-off the listener answers false for leaves the note due: it is handed on again after the
// retry pause, and not before.
func TestNoteNamer_AHandOffNotDealtWithIsTriedAgainAfterThePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, inkLog()...)
		ears := rig.listen(false)
		rig.settled(testSettle)
		if got := ears.seqs(); len(got) != 1 {
			t.Fatalf("handed on %d times once settled, want 1", len(got))
		}
		rig.settled(retryBase - time.Second)
		if got := ears.seqs(); len(got) != 1 {
			t.Fatalf("handed on again within the pause: %v", got)
		}
		ears.mu.Lock()
		ears.answer = true
		ears.mu.Unlock()
		rig.settled(time.Second)
		rig.settled(retryMax)
		if got := ears.seqs(); !slices.Equal(got, []uint32{0, 0}) {
			t.Errorf("handed on since %v, want [0 0]: once, then once again after the pause", got)
		}
	})
}
