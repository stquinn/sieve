package ink

import (
	"errors"
	"fmt"
	"go/build"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
)

// A session catches its replicas up to the companion and follows it, telling its observer every
// event between Began and Ended; the status shows the link connected and the catch-up's numbers.
func TestInkService_ASessionCatchesUpTellingItsObserverBetweenBeganAndEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := strokesLog(3)
		rig := newInkRig(t, records)
		rig.start(linkKey)
		st := rig.settled("caught up", func(st Status) bool { return connected(st) && st.Session.Records == len(records) })
		if st.Link.Companion != companionID || st.Session.Companion != companionID || st.Session.Bytes == 0 || !st.HasSession {
			t.Errorf("session %+v link %+v", st.Session, st.Link)
		}
		if got := rig.replicas.Replica(noteID).Records(); len(got) != len(records) {
			t.Errorf("the replica holds %d records, want %d", len(got), len(records))
		}
		rig.stop()
		want := []string{"began " + companionID, "notes 1", fmt.Sprintf("opened %d from 0", len(records))}
		for _, r := range records {
			want = append(want, fmt.Sprintf("committed %d", r.Seq))
		}
		want = append(want, fmt.Sprintf("done %d after %d", len(records), len(records)), "ended")
		if got := rig.obs.heard(); !slices.Equal(got, want) {
			t.Errorf("heard\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

func TestInkService_ADroppedLinkIsRedialledAndResumesFromTheCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := strokesLog(4)
		rig := newInkRig(t, records[:2])
		rig.start(linkKey)
		rig.settled("caught up to 2", func(st Status) bool { return connected(st) && st.Session.Records == 2 })
		rig.companion.SetRecords(records)
		rig.radio.drop()
		rig.settled("looking, undialled until the pause has passed", func(st Status) bool {
			return st.Link.Phase == LinkLooking && len(rig.radio.dialled()) == 1
		})
		time.Sleep(redialBase)
		rig.settled("caught up the rest", func(st Status) bool { return connected(st) && st.Session.Records == len(records)-2 })
		var opens []uint32
		for len(rig.companion.Opens) > 0 {
			opens = append(opens, <-rig.companion.Opens)
		}
		if !slices.Equal(opens, []uint32{0, 2}) {
			t.Errorf("OPENs asked from %v, want 0 then 2", opens)
		}
		rig.stop()
		if began := strings.Count(strings.Join(rig.obs.heard(), "\n"), "began "); began != 2 {
			t.Errorf("%d sessions began, want 2", began)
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
		{"while a session follows", false, func(st Status) bool { return connected(st) && st.Session.Records == 5 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, strokesLog(3))
				rig.radio.hold.Store(tc.hold)
				rig.start(linkKey)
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
				rig.start(linkKey)
				st := rig.settled("dialled once", func(Status) bool { return len(rig.radio.dialled()) == 1 })
				if st.Supported != tc.supported || st.Link.Problem != tc.wantProblem {
					t.Errorf("status %+v", st)
				}
				time.Sleep(redialBase)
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
		rig := newInkRig(t, strokesLog(1))
		rig.start(link.Key{9})
		st := rig.settled("rejected", func(st Status) bool { return st.Link.Problem == ProblemKeyRejected })
		if st.Link.Phase != LinkLooking || st.HasSession {
			t.Errorf("status %+v", st)
		}
		time.Sleep(redialBase)
		rig.settled("tried again after the base pause", func(Status) bool { return len(rig.radio.dialled()) == 2 })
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

// A companion that keeps refusing the key is dialled ever less often, and the listener is told
// nothing while nothing shown changes; starting again, with a new key, dials at once and starts
// the pauses again from the base.
func TestInkService_ARefusingCompanionIsDialledLessOftenAndQuietly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkRig(t, strokesLog(1))
		rig.start(link.Key{9})
		rig.settled("rejected", func(st Status) bool { return st.Link.Problem == ProblemKeyRejected })
		shown := rig.changes.Load()
		time.Sleep((1 + 2 + 4 + 8 + 16 + 30 + 30) * time.Second)
		synctest.Wait()
		if n := rig.changes.Load(); n != shown {
			t.Errorf("%d changes told after seven more refusals, %d after the first", n, shown)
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
		restarted := time.Now()
		rig.svc.Stop()
		rig.start(link.Key{8})
		time.Sleep((1 + 2) * time.Second)
		synctest.Wait()
		if got, want := pauses(restarted, rig.radio.dialled()[len(dialled):]), []time.Duration{0, 1, 2}; !slices.Equal(got, want) {
			t.Errorf("pauses from the restart %v s, want %v s", got, want)
		}
		rig.stop()
	})
}

// The listener is told when the link is looking, when it connects and when the catch-up is over;
// within the catch-up a record is told only once the throttle since the last telling has passed,
// so with the service's own throttle, and no time passing, none is; with none, each is.
func TestInkService_TellsItsListenerOfChangesAndThrottlesTheCatchUp(t *testing.T) {
	records := strokesLog(50)
	for _, tc := range []struct {
		name      string
		throttled bool
		want      int32
	}{
		{"throttled", true, 3},
		{"unthrottled", false, 3 + int32(len(records))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, records)
				if !tc.throttled {
					rig.svc.throttle = 0
				}
				rig.start(linkKey)
				rig.settled("caught up", func(st Status) bool { return connected(st) && st.Session.Records == len(records) })
				if n := rig.changes.Load(); n != tc.want {
					t.Errorf("%d changes told, want %d", n, tc.want)
				}
				before := rig.changes.Load()
				rig.stop()
				if rig.changes.Load() == before {
					t.Error("stopping told nothing")
				}
			})
		})
	}
}

// A session knows how far its tablet holds a note it offered on this connection from whichever
// said most: the head it listed, the head it answered an OPEN with, the last record it sent. A
// note LIVE named is offered though nothing of it is known yet, and one the tablet has said
// nothing of is not offered: before the tablet lists, it is unlisted, and after, withdrawn.
func TestSessionRun_KnowsWhatItsTabletOffersAndTheHeadOfEach(t *testing.T) {
	listed, live, sent, both, unheard := testID(0xa1), testID(0xa2), testID(0xa3), testID(0xa4), testID(0xa5)
	r := &sessionRun{}
	if got := r.offering(listed); got != Unlisted {
		t.Errorf("before any listing, %v", got)
	}
	r.listed = map[link.ID]link.NoteEntry{listed: {ID: listed, HeadSeq: 4, Title: "Listed"}, both: {ID: both, HeadSeq: 4}}
	r.named = map[link.ID]bool{live: true}
	r.hear(sent, 3)
	r.hear(sent, 7)
	r.hear(sent, 5)
	r.hear(both, 9)
	for _, tc := range []struct {
		name     string
		note     link.ID
		head     uint32
		offered  bool
		offering Offering
	}{
		{"listed", listed, 4, true, Offered},
		{"named by LIVE and nothing sent", live, 0, true, Offered},
		{"sent, never listed", sent, 7, true, Withdrawn},
		{"listed, then sent past its listing", both, 9, true, Offered},
		{"nothing said of it", unheard, 0, false, Withdrawn},
	} {
		if head, offered := r.knownHead(tc.note); head != tc.head || offered != tc.offered {
			t.Errorf("%s: head %d offered %v, want %d %v", tc.name, head, offered, tc.head, tc.offered)
		}
		if got := r.offering(tc.note); got != tc.offering {
			t.Errorf("%s: offering %v, want %v", tc.name, got, tc.offering)
		}
	}
	if n, ok := r.listedEntry(listed); !ok || n.Title != "Listed" {
		t.Errorf("listed entry %+v, %v", n, ok)
	}
}

// What the service answers of a note, and the acts it takes, concern the session running now with
// the companion named: with none, a note is offered by nobody and an act is ErrNotRunning; with the
// companion, it is what that session heard. A note LIVE names that NOTES did not list is offered.
func TestInkService_AnswersOfTheSessionRunningWithTheCompanionNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		written := testID(0xa7)
		rig := newInkRig(t, strokesLog(1))
		rig.companion.Live = true
		rig.companion.LiveOf = written
		noSession := func(when, companion string) {
			t.Helper()
			if got := rig.svc.Offering(companion, noteID); got != NotConnected {
				t.Errorf("%s: offering %v", when, got)
			}
			if _, ok := rig.svc.KnownHead(companion, noteID); ok {
				t.Errorf("%s: a head is known", when)
			}
			if _, ok := rig.svc.Listed(companion, noteID); ok {
				t.Errorf("%s: the note is listed", when)
			}
			if err := rig.svc.SendMeta(companion, link.Meta{Note: noteID}); !errors.Is(err, link.ErrNotRunning) {
				t.Errorf("%s: SendMeta %v", when, err)
			}
			if err := rig.svc.Reopen(companion, noteID); !errors.Is(err, link.ErrNotRunning) {
				t.Errorf("%s: Reopen %v", when, err)
			}
		}
		noSession("before Start", companionID)
		if got := rig.svc.OpenNote(companionID, noteID, link.ID{}); got.Outcome != OpenNoTablet {
			t.Errorf("OpenNote with no session: %+v", got)
		}

		rig.start(linkKey)
		st := rig.settled("following the live note", connected)
		noSession("of another companion", "another-companion")
		if got := rig.svc.OpenNote("another-companion", noteID, link.ID{}); got.Outcome != OpenOtherTablet {
			t.Errorf("OpenNote of another companion: %+v", got)
		}
		for _, note := range []link.ID{noteID, written} {
			if got := rig.svc.Offering(companionID, note); got != Offered {
				t.Errorf("offering of %v: %v", note, got)
			}
			if !st.Offered[companionID][note] {
				t.Errorf("status offers %v", st.Offered)
			}
		}
		if got := rig.svc.Offering(companionID, testID(0xee)); got != Withdrawn {
			t.Errorf("offering of a note never offered: %v", got)
		}
		if n, ok := rig.svc.Listed(companionID, noteID); !ok || n.HeadSeq != 3 {
			t.Errorf("listed %+v, %v", n, ok)
		}
		if _, ok := rig.svc.Listed(companionID, written); ok {
			t.Error("a note LIVE named is listed")
		}
		meta := link.Meta{Note: noteID, Title: "Kitchen", AsOfSeq: 3, NamedBy: link.NamedByAI}
		if err := rig.svc.SendMeta(companionID, meta); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := rig.companion.ReceivedMetas(); len(got) != 1 || got[0].Title != "Kitchen" {
			t.Errorf("the companion received %+v", got)
		}
		rig.stop()
		if st := rig.svc.Status(); !st.Offered[companionID][written] {
			t.Errorf("what the companion offered is forgotten once the link ends: %v", st.Offered)
		}
		noSession("after Stop", companionID)
	})
}

// Asked to open a note, the companion's answer is the outcome, and a companion that does not
// answer within the wait is no answer; the session is not held up meanwhile.
func TestInkService_OpenNoteAnswersWithTheCompanionsOutcome(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer link.OpenNoteAnswer
		want   OpenResult
	}{
		{"opened", link.OpenNoteAnswer{}, OpenResult{Outcome: OpenOpened}},
		{"refused", link.OpenNoteAnswer{Refuse: link.RefuseNotForeground}, OpenResult{Outcome: OpenRefused, Reason: link.RefuseNotForeground}},
		{"silent", link.OpenNoteAnswer{Silent: true}, OpenResult{Outcome: OpenNoAnswer}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newInkRig(t, strokesLog(1))
				rig.companion.SetOpenNoteAnswer(tc.answer)
				rig.start(linkKey)
				rig.settled("connected", connected)
				started := time.Now()
				if got := rig.svc.OpenNote(companionID, noteID, pageID); got != tc.want {
					t.Errorf("answered %+v, want %+v", got, tc.want)
				}
				if waited := time.Since(started); (tc.want.Outcome == OpenNoAnswer) != (waited == openAnswerWait) {
					t.Errorf("waited %v", waited)
				}
				if asked := <-rig.companion.OpenNotes; asked.Note != noteID || asked.Page != pageID {
					t.Errorf("asked %+v", asked)
				}
				rig.stop()
			})
		})
	}
}

// A listing arriving while Status reads what the tablets offer is no concurrent map access.
func TestInkService_AListingDuringStatusIsNoRace(t *testing.T) {
	svc := NewInkService(nil, nil).(*inkService)
	stop, listed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(listed)
		for i := uint32(0); ; i++ {
			select {
			case <-stop:
				return
			default:
				svc.offer(companionID, map[link.ID]bool{noteID: i%2 == 0})
			}
		}
	}()
	for range 50 {
		svc.Status()
	}
	close(stop)
	<-listed
}

// The package is a leaf beside the link and the radio: it imports nothing else of this module but
// the logger.
func TestInk_ImportsOnlyTheLinkTheRadioAndTheLogger(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("ImportDir: %v", err)
	}
	for _, path := range pkg.Imports {
		if strings.HasPrefix(path, "sieve/") && !slices.Contains([]string{"sieve/sieve/ink/link", "sieve/sieve/ink/radio", "sieve/logger"}, path) {
			t.Errorf("imports %s", path)
		}
	}
}
