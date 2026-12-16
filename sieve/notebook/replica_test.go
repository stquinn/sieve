package notebook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"sieve/ident"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
	"sieve/store"
	"sieve/store/filestore"
)

// catchUpObserver hears a session and keeps nothing but, when committed is set, calls it at each
// record committed.
type catchUpObserver struct {
	committed func(link.Record)
}

func (catchUpObserver) Notes([]link.NoteEntry)         {}
func (catchUpObserver) Opened(link.ID, uint32, uint32) {}
func (o catchUpObserver) Committed(_ link.ID, rec link.Record) {
	if o.committed != nil {
		o.committed(rec)
	}
}
func (catchUpObserver) Done(link.ID, uint32, int)       {}
func (catchUpObserver) Live(link.ID, link.ID)           {}
func (catchUpObserver) Ink([]link.LiveRecord)           {}
func (catchUpObserver) Refused(link.ID, string)         {}
func (catchUpObserver) Rewound(link.ID, uint32)         {}
func (catchUpObserver) Parked(link.ID, uint32, link.Op) {}

// replicaRig is one Sieve's store and one companion serving noteID, synced by real sessions.
type replicaRig struct {
	t  *testing.T
	st *filestore.FileStore
	// store is the store notebooks is over, which a restart replaces.
	store     *filestore.FileStore
	notebooks *notebookService
	companion *link.ScriptedCompanion
	replicas  *NoteReplicas
	// staging outlives a restart, as the machine's temporary directory does.
	staging *NoteStaging
}

func newReplicaRig(t *testing.T, records []link.Record) *replicaRig {
	notebooks, st := newTestNotebooks(t)
	rig := &replicaRig{t: t, st: st, notebooks: notebooks, staging: NewNoteStaging(t.TempDir()),
		companion: link.NewScriptedCompanion(linkKey, noteID, page(1), records)}
	rig.restart()
	return rig
}

// restart is the Sieve starting again: a fresh store over the same disk, and fresh replicas.
func (rig *replicaRig) restart() {
	rig.store = reopenStore(rig.t, rig.st)
	rig.notebooks = notebooksOver(rig.t, rig.store)
	rig.replicas = newNoteReplicas(rig.notebooks, rig.staging, newPageLogs(rig.notebooks), companionID)
}

// sync runs one catch-up session to its end, then ends the replicas' session.
func (rig *replicaRig) sync() error {
	rig.t.Helper()
	return rig.syncHeard(catchUpObserver{})
}

// syncHeard is sync heard by obs, over an in-memory link.
func (rig *replicaRig) syncHeard(obs catchUpObserver) error {
	rig.t.Helper()
	ours, err := radio.NewMemory(companionID, rig.companion.Serve).Dial(context.Background())
	if err != nil {
		rig.t.Fatal(err)
	}
	err = link.NewSession(ours, linkKey, rig.replicas, obs, link.Plan{CatchUp: true}).Run()
	ours.Close()
	if endErr := rig.replicas.End(); endErr != nil {
		rig.t.Fatalf("End: %v", endErr)
	}
	return err
}

// opens is every OPEN's haveSeq since it was last asked.
func (rig *replicaRig) opens() []uint32 {
	var out []uint32
	for {
		select {
		case have := <-rig.companion.Opens:
			out = append(out, have)
		default:
			return out
		}
	}
}

// notebook is the one notebook holding noteID, or nil.
func (rig *replicaRig) notebook() *domain.Notebook {
	rig.t.Helper()
	found, err := reopen(rig.t, rig.st).find(map[string]string{"note_source_id": noteID.String()})
	if err != nil || len(found) > 1 {
		rig.t.Fatalf("found %v, %v", found, err)
	}
	for uuid := range found {
		c, err := reopen(rig.t, rig.st).Load(uuid)
		if err != nil {
			rig.t.Fatal(err)
		}
		return c
	}
	return nil
}

// dir is a container's directory.
func (rig *replicaRig) dir(c *domain.Notebook) string {
	dir, _ := rig.st.DocDirByUUID(c.UUID())
	return dir
}

// asset reads an asset of c from disk.
func (rig *replicaRig) asset(c *domain.Notebook, key string) []byte {
	rig.t.Helper()
	raw, err := os.ReadFile(filepath.Join(rig.dir(c), key))
	if err != nil {
		rig.t.Fatal(err)
	}
	return raw
}

// contentFile reads the content file of container uuid from disk.
func (rig *replicaRig) contentFile(uuid string) []byte {
	rig.t.Helper()
	dir, _ := rig.st.DocDirByUUID(uuid)
	raw, err := os.ReadFile(filepath.Join(dir, uuid+".notebook"))
	if err != nil {
		rig.t.Fatal(err)
	}
	return raw
}

// writeContentFile replaces the content file of container uuid on disk with raw, under every
// service.
func (rig *replicaRig) writeContentFile(uuid string, raw []byte) {
	rig.t.Helper()
	dir, _ := rig.st.DocDirByUUID(uuid)
	if err := os.WriteFile(filepath.Join(dir, uuid+".notebook"), raw, 0o644); err != nil {
		rig.t.Fatal(err)
	}
}

// storeLegacy stores in rig.st a notebook as one was stored before it had a type of its own: a
// store.TypeBlock storable whose content file is body, of the shape that held its facts beside its
// pages, its notebook named goldenNotebookUUID there, and whose .meta is meta beside its uuid and
// kind. It is then retyped as start-up retypes it (filestore.FileStore.Retype); it returns its
// uuid.
func (rig *replicaRig) storeLegacy(body []byte, meta map[string]string) string {
	rig.t.Helper()
	uuid := ident.New()
	stored := map[string]string{"uuid": uuid, store.MetaKeyKind: string(domain.NotebookKind)}
	maps.Copy(stored, meta)
	if _, err := rig.st.CreateTyped(domain.DigitalInk, uuid, store.TypeBlock, stored,
		bytes.ReplaceAll(body, []byte(goldenNotebookUUID), []byte(uuid))); err != nil {
		rig.t.Fatal(err)
	}
	if rig.st.Retype(domain.NotebookCategories, store.TypeBlock, string(domain.NotebookKind), store.TypeNotebook) != 1 {
		rig.t.Fatalf("the notebook %s was not retyped", uuid)
	}
	return uuid
}

// assetOrNil reads an asset of c from disk, nil while there is none.
func (rig *replicaRig) assetOrNil(c *domain.Notebook, key string) []byte {
	raw, _ := os.ReadFile(filepath.Join(rig.dir(c), key))
	return raw
}

// logDamage is what a sync agent can leave of a published log of strokesLog(6)'s first six
// records: the bytes it leaves, and the seq of the last record they still replay to.
type logDamage struct {
	name   string
	damage func(t *testing.T, published []link.Record) []byte
	good   uint32
}

var logDamages = []logDamage{
	{"lines removed from the middle", func(t *testing.T, p []link.Record) []byte {
		return append(jsonlOf(t, p[:2]), jsonlOf(t, p[4:])...)
	}, 2},
	{"the tail cut", func(t *testing.T, p []link.Record) []byte {
		b := jsonlOf(t, p)
		return b[:len(b)-10]
	}, 5},
}

// writeLog replaces the published log of c on disk with raw, under every replica.
func (rig *replicaRig) writeLog(c *domain.Notebook, raw []byte) {
	rig.t.Helper()
	if err := os.WriteFile(filepath.Join(rig.dir(c), StrokesKey), raw, 0o644); err != nil {
		rig.t.Fatal(err)
	}
}

// expectAside checks that c keeps exactly one log aside, holding want.
func (rig *replicaRig) expectAside(c *domain.Notebook, want []byte) {
	rig.t.Helper()
	if got := rig.assetOrNil(c, "strokes.aside-1.jsonl"); !bytes.Equal(got, want) {
		rig.t.Errorf("the aside holds %q, want %q", got, want)
	}
	if extra := rig.assetOrNil(c, "strokes.aside-2.jsonl"); extra != nil {
		rig.t.Errorf("a second aside holds %q", extra)
	}
}

// expectHeld checks that the container holds exactly records: every line re-parses, their chain
// is the companion's, and the block's synced seq and face agree with them.
func (rig *replicaRig) expectHeld(records []link.Record) *domain.Notebook {
	rig.t.Helper()
	c := rig.notebook()
	if c == nil {
		rig.t.Fatal("no container")
	}
	raw := rig.asset(c, StrokesKey)
	if !bytes.Equal(raw, jsonlOf(rig.t, records)) {
		rig.t.Errorf("the log is not the companion's, byte for byte")
	}
	lines := strings.SplitAfter(string(raw), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var held []link.Record
	for i, line := range lines {
		r, err := link.ParseJSONLine([]byte(line))
		if err != nil {
			rig.t.Fatalf("line %d: %v", i+1, err)
		}
		held = append(held, r)
	}
	if len(held) != len(records) || chainOf(rig.t, held) != chainOf(rig.t, records) {
		rig.t.Errorf("holds %d records whose chain is not the companion's %d", len(held), len(records))
	}
	if got := c.NotebookMeta().SyncedSeq(); got != uint32(len(records)) {
		rig.t.Errorf("note_synced_seq = %v, want %d", got, len(records))
	}
	if got := c.Storable().Meta()["note_synced_seq"]; got != strconv.Itoa(len(records)) {
		rig.t.Errorf("stored note_synced_seq = %q", got)
	}
	return c
}

func TestReplica_FullCatchUpCreatesTheNoteAndHoldsTheCompanionsLog(t *testing.T) {
	records := logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(2), offSheet), strokeRemove(page(1), stroke(1)))
	rig := newReplicaRig(t, records)
	if _, err := rig.replicas.Open(noteID); err != nil || rig.notebook() != nil {
		t.Fatalf("opening an unknown note: %v, or it created a container", err)
	}
	if err := rig.replicas.End(); err != nil {
		t.Fatal(err)
	}
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	c := rig.expectHeld(records)
	if meta := c.NotebookMeta(); c.Title() != "Ideas" || meta.PageCount() != 2 || meta.SourceAsset() != "sieve://"+c.UUID()+"/"+StrokesKey {
		t.Errorf("meta %v", meta)
	}
	if meta := c.NotebookMeta(); meta.SourceID() != noteID.String() || meta.Companion() != companionID {
		t.Errorf("provenance %v", meta)
	}
	if v := c.Version(); v != 1 {
		t.Errorf("at version %d after one session", v)
	}
	if cat := c.Storable().Category(); cat.Key != domain.DigitalInk.Key || len(c.Storable().Versions()) != 0 {
		t.Errorf("held in %s with %d versions, want %s with none", cat.Key, len(c.Storable().Versions()), domain.DigitalInk.Key)
	}
	if _, err := os.Stat(filepath.Join(rig.dir(c), ".history")); !os.IsNotExist(err) {
		t.Errorf("a notebook has a .history directory: %v", err)
	}
	note := ReadStrokeBasedNote(c.UUID(), rig.asset(c, StrokesKey))
	if note.PageCount() != 2 || len(note.Strokes(0)) != 0 || len(note.Strokes(1)) != 1 {
		t.Errorf("replayed %s", shape(note))
	}
	rig.expectPageLogs(c, records)
}

func TestReplica_ResumesFromWhatTheAssetHolds(t *testing.T) {
	records := strokesLog(6)
	for _, tc := range []struct {
		name string
		// interrupt leaves the Sieve holding part of the log, as a crash or a dropped link does.
		interrupt func(rig *replicaRig)
		want      []uint32
	}{
		{"after a session dropped mid catch-up", func(rig *replicaRig) {
			rig.companion.GapAt = 4
			if err := rig.sync(); err == nil {
				t.Fatal("a gap was taken")
			}
			rig.companion.GapAt = 0
			if c := rig.notebook(); rig.assetOrNil(c, StrokesKey) != nil || c.Storable().Meta()["note_synced_seq"] != "0" {
				t.Errorf("a catch-up the link dropped reached the container: face %v", c.Storable().Meta())
			}
		}, []uint32{0, 3}},
		{"with the asset ahead of the block", func(rig *replicaRig) {
			rig.companion.SetRecords(records[:3])
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			c := rig.notebook()
			if _, err := rig.notebooks.appendAsset(c, StrokesKey, jsonlOf(t, records[3:5])); err != nil {
				t.Fatal(err)
			}
			rig.companion.SetRecords(records)
		}, []uint32{0, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReplicaRig(t, records)
			tc.interrupt(rig)
			rig.restart()
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			if got := rig.opens(); len(got) != len(tc.want) || got[0] != tc.want[0] || got[1] != tc.want[1] {
				t.Errorf("OPENs asked from %v, want %v", got, tc.want)
			}
			rig.expectPageLogs(rig.expectHeld(records), records)
		})
	}
}

// A published log damaged under the replica — found when the replica opens it, or by the next
// write following it, whose length is wrong — is rewound to its last good record: the whole
// damaged file is kept aside, the note is asked for from that record, and the log ends as the
// companion's, byte for byte.
func TestReplica_ADamagedLogIsRewoundToItsLastGoodRecordAndRefilled(t *testing.T) {
	records := strokesLog(6)
	published := records[:6]
	for _, d := range logDamages {
		for _, tc := range []struct {
			name string
			// detect damages the log and brings the replica to find it, returning what the aside
			// must hold.
			detect func(t *testing.T, rig *replicaRig) []byte
		}{
			{"on open", func(t *testing.T, rig *replicaRig) []byte {
				damaged := d.damage(t, published)
				rig.writeLog(rig.notebook(), damaged)
				return damaged
			}},
			{"on the next append", func(t *testing.T, rig *replicaRig) []byte {
				opened, err := rig.replicas.Open(noteID)
				if err != nil {
					t.Fatal(err)
				}
				r := opened.(*NoteReplica)
				rig.replicas.flushBytes, rig.replicas.flushAfter = 1, time.Hour
				damaged := d.damage(t, published)
				rig.writeLog(rig.notebook(), damaged)
				for i, rec := range records[6:] {
					body, _ := rec.Body()
					err := r.Append(rec, body)
					if i == 0 && err != nil {
						t.Fatal(err)
					}
					if i == 1 && !errors.Is(err, link.ErrRewound) {
						t.Fatalf("the append after the damage: %v", err)
					}
				}
				if got := r.Cursor().Seq; got != d.good {
					t.Errorf("rewound to %d, want %d", got, d.good)
				}
				if err := rig.replicas.End(); err != nil {
					t.Fatal(err)
				}
				return append(damaged, jsonlOf(t, records[6:7])...)
			}},
		} {
			t.Run(d.name+" "+tc.name, func(t *testing.T) {
				rig := newReplicaRig(t, published)
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				rig.opens()
				transcript := domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "kept"})}
				rig.setPage(page(1), map[string]interface{}{AttrTranscript: transcript, AttrTranscriptKey: "k1", "status": string(domain.BlockStatusComplete)})
				rig.restart()
				aside := tc.detect(t, rig)
				rig.companion.SetRecords(records)
				rig.restart()
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				if got := rig.opens(); len(got) != 1 || got[0] != d.good {
					t.Errorf("OPENs asked from %v, want %d", got, d.good)
				}
				rig.expectAside(rig.expectHeld(records), aside)
				rig.expectPageLogs(rig.notebook(), records)
				if p1 := rig.pageAttrs(page(1)); p1[AttrTranscriptKey] != "k1" || len(newTestPageKind().Children(&domain.SieveBlock{Attrs: p1})) != 1 {
					t.Errorf("a rewind that keeps page 1 lost its transcript: %v", p1)
				}
			})
		}
	}
}

// Staged records that do not replay to the cursor the replica was sent to are not published: the
// replica is rewound to its published log, which is kept as it is, and Settle is ErrRewound.
func TestReplica_AStagedCatchUpThatDoesNotReachItsCursorIsRewound(t *testing.T) {
	records := strokesLog(4)
	rig := newReplicaRig(t, records[:3])
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	rig.restart()
	opened, err := rig.replicas.Open(noteID)
	if err != nil {
		t.Fatal(err)
	}
	r := opened.(*NoteReplica)
	if err := r.Begin(uint32(len(records))); err != nil {
		t.Fatal(err)
	}
	for _, rec := range records[3:] {
		body, _ := rec.Body()
		if err := r.Append(rec, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	uuid := r.UUID()
	if err := os.WriteFile(filepath.Join(rig.staging.dir, uuid+".jsonl"), jsonlOf(t, records[3:4]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Settle(); !errors.Is(err, link.ErrRewound) {
		t.Fatalf("Settle: %v", err)
	}
	body, _ := records[3].Body()
	if err := r.Append(records[3], body); !errors.Is(err, link.ErrRewound) || r.Cursor().Seq != 3 {
		t.Errorf("an append to the rewound replica: %v at %d", err, r.Cursor().Seq)
	}
	if err := rig.replicas.End(); err != nil {
		t.Fatal(err)
	}
	c := rig.expectHeld(records[:3])
	if aside := rig.assetOrNil(c, "strokes.aside-1.jsonl"); aside != nil {
		t.Errorf("a whole published log was kept aside: %q", aside)
	}
}

// A catch-up writes nothing into the container until its DONE, however often its queue is
// written; at the DONE its records are published in one write — the whole log for a note that had
// none, otherwise one append to the same file — and its staged file is dropped. While it runs,
// notebookOf answers the published note with what Sieve derived for its pages.
func TestReplica_ACatchUpIsPublishedWholeAtItsDone(t *testing.T) {
	records := strokesLog(8)
	for _, tc := range []struct {
		name string
		// synced is how many records an earlier session published.
		synced int
	}{
		{"a note's first catch-up", 0},
		{"a catch-up onto a published log", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReplicaRig(t, records[:tc.synced])
			var before os.FileInfo
			if tc.synced > 0 {
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(filepath.Join(rig.dir(rig.notebook()), StrokesKey))
				if err != nil {
					t.Fatal(err)
				}
				before = info
				rig.setPage(page(1), map[string]interface{}{AttrTranscriptKey: "k1", "status": string(domain.BlockStatusComplete)})
				rig.restart()
			}
			rig.companion.SetRecords(records)
			rig.replicas.flushBytes = 1
			var during []string
			var lacking []uint32
			err := rig.syncHeard(catchUpObserver{committed: func(rec link.Record) {
				if got := rig.assetOrNil(rig.notebook(), StrokesKey); !bytes.Equal(got, jsonlOf(t, records[:tc.synced])) {
					during = append(during, fmt.Sprintf("seq %d: %d bytes", rec.Seq, len(got)))
				}
				if tc.synced == 0 {
					return
				}
				if nb, ok := rig.replicas.notebookOf(rig.notebook().UUID()); !ok || nb.Pages()[0].Attrs[AttrTranscriptKey] != "k1" {
					lacking = append(lacking, rec.Seq)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			if len(during) > 0 {
				t.Errorf("the container's log moved before the DONE: %v", during)
			}
			if len(lacking) > 0 {
				t.Errorf("notebookOf lacked the derived attrs while catching up, at seqs %v", lacking)
			}
			c := rig.expectHeld(records)
			after, err := os.Stat(filepath.Join(rig.dir(c), StrokesKey))
			if err != nil {
				t.Fatal(err)
			}
			if before != nil && !os.SameFile(before, after) {
				t.Error("the published log was rewritten, not appended to")
			}
			if staged, _ := os.ReadDir(rig.staging.dir); len(staged) != 0 {
				t.Errorf("staging holds %d files after the publish", len(staged))
			}
		})
	}
}

// A staged catch-up is resumed only where it follows the published log and replays cleanly: one
// complete before the link dropped is published by the next DONE with no record sent, and any
// other staged file is deleted and the note asked for from its published log.
func TestReplica_ResumesAStagedCatchUpOnlyWhereItFollowsThePublishedLog(t *testing.T) {
	records := strokesLog(5)
	all := uint32(len(records))
	for _, tc := range []struct {
		name   string
		staged func(t *testing.T) []byte
		// open is the haveSeq the next session's OPEN asks from.
		open uint32
	}{
		{"the rest of the log, staged whole", func(t *testing.T) []byte { return jsonlOf(t, records[2:]) }, all},
		{"part of the rest", func(t *testing.T) []byte { return jsonlOf(t, records[2:4]) }, 4},
		{"records already published", func(t *testing.T) []byte { return jsonlOf(t, records[:4]) }, 2},
		{"records past a gap", func(t *testing.T) []byte { return jsonlOf(t, records[3:]) }, 2},
		{"a last line cut short", func(t *testing.T) []byte {
			b := jsonlOf(t, records[2:])
			return b[:len(b)-3]
		}, 2},
		{"garbage", func(*testing.T) []byte { return []byte("{not a record\n") }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReplicaRig(t, records[:2])
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			rig.opens()
			uuid := rig.notebook().UUID()
			if err := rig.staging.Append(uuid, tc.staged(t)); err != nil {
				t.Fatal(err)
			}
			rig.companion.SetRecords(records)
			rig.restart()
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			if got := rig.opens(); len(got) != 1 || got[0] != tc.open {
				t.Errorf("OPENs asked from %v, want %d", got, tc.open)
			}
			rig.expectHeld(records)
			if _, err := os.Stat(filepath.Join(rig.staging.dir, uuid+".jsonl")); !os.IsNotExist(err) {
				t.Errorf("the staged file outlived the publish: %v", err)
			}
		})
	}
}

// A log whose chain is not the companion's — a line altered, or a HEAD or REFUSE that disowns it —
// is rewound to nothing and synced again whole: what is kept aside is the published log, and the
// records of a catch-up under way are dropped.
func TestReplica_ALogTheCompanionDisownsIsRewoundToNothingAndReplayed(t *testing.T) {
	records := strokesLog(4)
	for _, tc := range []struct {
		name string
		// setup returns what the published log holds once it has done its work.
		setup func(t *testing.T, rig *replicaRig) []byte
	}{
		{"a HEAD whose chain differs", func(t *testing.T, rig *replicaRig) []byte {
			rig.companion.CorruptHead = true
			return jsonlOf(t, records[:2])
		}},
		{"REFUSE ahead", func(t *testing.T, rig *replicaRig) []byte {
			rig.companion.RefuseAhead = true
			return jsonlOf(t, records[:2])
		}},
		{"a line altered", func(t *testing.T, rig *replicaRig) []byte {
			altered := bytes.Replace(jsonlOf(t, records[:2]), []byte(`"Strokes"`), []byte(`"Strokez"`), 1)
			rig.writeLog(rig.notebook(), altered)
			return altered
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReplicaRig(t, records[:2])
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			first := rig.notebook()
			rig.companion.SetRecords(records)
			published := tc.setup(t, rig)
			rig.restart()
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
			if got := rig.opens(); len(got) != 3 || got[1] != 2 || got[2] != 0 {
				t.Errorf("OPENs asked from %v, want 0, 2, 0", got)
			}
			c := rig.expectHeld(records)
			if c.UUID() != first.UUID() {
				t.Errorf("set aside into a new container %s", c.UUID())
			}
			rig.expectAside(c, published)
		})
	}
}

// A catch-up saves a changed note once, when the note reaches its head, however many records it
// takes: strokes alone move its facts, so its .meta alone is written and its version stays; a
// session that changes nothing writes nothing, and one that skips a note never replays its asset.
func TestReplica_SavesOncePerSessionAndSkipsWhatIsHeld(t *testing.T) {
	records := strokesLog(300)
	rig := newReplicaRig(t, records[:200])
	rig.replicas.flushBytes = 4 << 10
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	rig.expectHeld(records[:200])
	rig.companion.SetRecords(records)
	rig.restart()
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	c := rig.expectHeld(records)
	if v := c.Version(); v != 1 {
		t.Errorf("at version %d after two sessions, the second of strokes alone", v)
	}
	metaFile := func() []byte {
		raw, err := os.ReadFile(filepath.Join(rig.dir(c), ".meta"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	held := metaFile()

	// A broken asset a replay would cut: skipping the note must leave it as it is.
	broken := append(rig.asset(c, StrokesKey), "{not a record"...)
	if err := os.WriteFile(filepath.Join(rig.dir(c), StrokesKey), broken, 0o644); err != nil {
		t.Fatal(err)
	}
	rig.restart()
	if err := rig.sync(); err != nil {
		t.Fatal(err)
	}
	if got := rig.opens(); len(got) != 2 {
		t.Errorf("OPENs %v: a held note was opened", got)
	}
	if !bytes.Equal(rig.asset(c, StrokesKey), broken) {
		t.Error("a skipped note's asset was replayed")
	}
	if _, err := rig.replicas.Open(noteID); err != nil {
		t.Fatal(err)
	}
	if err := rig.replicas.End(); err != nil {
		t.Fatal(err)
	}
	if v := rig.notebook().Version(); v != 1 || !bytes.Equal(metaFile(), held) {
		t.Errorf("an unchanged note was written: at version %d", v)
	}
}

// The first block of a note already describes its header, and its container holds no log until
// the catch-up settles. Once it has, its block and face equal what the asset holds, with the
// session still open; after that a structural record saves the notebook at once and a stroke record
// never does, so End saves only what strokes moved. Only a write of its pages moves its version: one
// for the catch-up and one per record after it that changes a page; a header and the seq strokes
// move are its facts, written to its .meta alone.
func TestReplica_SavesWhenSettledAndOnStructureButNeverPerStroke(t *testing.T) {
	caughtUp := strokesLog(3)
	strokes := func(from, n int) []link.Record {
		var out []link.Record
		for i := 0; i < n; i++ {
			out = append(out, strokeAdd(page(1), stroke(byte(from+i))))
		}
		return out
	}
	for _, tc := range []struct {
		name string
		live []link.Record
		// live and ended are the versions after the live records and after End.
		live1, ended int
	}{
		{"nothing after the catch-up", nil, 1, 1},
		{"a run of strokes", strokes(10, 20), 1, 1},
		{"a page added", []link.Record{pageAdd(page(2), 1, dots, link.BoundsFixed)}, 2, 2},
		{"a page added and drawn on", append([]link.Record{pageAdd(page(2), 1, nil, link.BoundsFixed)}, strokes(10, 3)...), 2, 2},
		{"a template, a removal and a new header", []link.Record{pageTemplate(page(1), dots), pageRemove(page(1)), header("Renamed")}, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			all := logOf(append(append([]link.Record(nil), caughtUp...), tc.live...)...)
			rig := newReplicaRig(t, nil)
			opened, err := rig.replicas.Open(noteID)
			if err != nil {
				t.Fatal(err)
			}
			r := opened.(*NoteReplica)
			r.owner.flushBytes = 1
			if err := r.Begin(uint32(len(caughtUp))); err != nil {
				t.Fatal(err)
			}
			appendAll := func(records []link.Record) {
				for _, rec := range records {
					body, err := rec.Body()
					if err != nil {
						t.Fatal(err)
					}
					if err := r.Append(rec, body); err != nil {
						t.Fatal(err)
					}
				}
			}
			appendAll(all[:1])
			if c := rig.notebook(); c.Title() != "Strokes" || c.Storable().Meta()["note_device"] != aDevice.Name ||
				c.NotebookMeta().SyncedSeq() != 0 {
				t.Errorf("first facts %v", c.NotebookMeta())
			}
			appendAll(all[1:len(caughtUp)])
			if log := rig.assetOrNil(rig.notebook(), StrokesKey); log != nil {
				t.Errorf("the container holds %q before the catch-up settled", log)
			}
			if err := r.Settle(); err != nil {
				t.Fatal(err)
			}
			c := rig.expectHeld(all[:len(caughtUp)])
			if c.Storable().Meta()["note_pages"] != "1" || c.Version() != 1 {
				t.Errorf("caught up: face %v, at version %d", c.Storable().Meta(), c.Version())
			}
			appendAll(all[len(caughtUp):])
			if v := rig.notebook().Version(); v != tc.live1 {
				t.Errorf("at version %d after the live records, want %d", v, tc.live1)
			}
			if err := rig.replicas.End(); err != nil {
				t.Fatal(err)
			}
			rig.expectHeld(all)
			if v := rig.notebook().Version(); v != tc.ended || v > 2+len(tc.live) {
				t.Errorf("at version %d after End, want %d", v, tc.ended)
			}
		})
	}
}

// A replica's saves and a note's description, written through the ink service or straight to the
// notebook service, never undo each other: in either order, and at once, the notebook and its face
// are the replica's last and the description is the last written. Writing the description moves
// no version.
func TestReplica_SavesAndADescriptionKeepEachOther(t *testing.T) {
	for _, tc := range []struct {
		name string
		// direct writes the description straight to the notebook service rather than through the
		// ink service.
		direct bool
		// describedFirst describes before the replica's next save rather than after it.
		describedFirst bool
	}{
		{"described during the session, then saved", false, true},
		{"saved, then described", false, false},
		{"described straight to the notebook, then saved", true, true},
		{"saved, then described straight to the notebook", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newImagesRig(t, inkLog()...)
			describe := func(seq uint32) {
				t.Helper()
				uuid := rig.uuid()
				var err error
				if tc.direct {
					_, err = rig.notebooks.writeDescription(uuid, kitchen, seq)
				} else {
					_, err = rig.svc.writeNoteMeta(uuid, func() (*domain.Notebook, error) {
						return rig.svc.writeDescription(uuid, kitchen, seq)
					})
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			before := rig.notebook().Version()
			if tc.describedFirst {
				describe(6)
				if v := rig.notebook().Version(); v != before {
					t.Errorf("describing moved the version %d → %d", before, v)
				}
			}
			rig.append(pageAdd(page(3), 2, nil, link.BoundsFixed))
			if !tc.describedFirst {
				describe(6)
			}
			if err := rig.replicas.End(); err != nil {
				t.Fatal(err)
			}
			c := rig.notebook()
			meta := c.Storable().Meta()
			if meta["display_name"] != kitchen.Title || meta["note_meta_seq"] != "6" || meta["note_pages"] != "3" ||
				meta["note_synced_seq"] != "7" || c.NotebookMeta().SyncedSeq() != 7 || c.Version() != before+1 {
				t.Errorf("version %d (from %d), .meta %v", c.Version(), before, meta)
			}
		})
	}
}

// A replica saving its notebook on every page added while descriptions are written beside it ends
// with its last facts, pages and face and the last description.
func TestReplica_SavesAndDescriptionsAtOnceKeepEachOther(t *testing.T) {
	const rounds = 40
	rig := newImagesRig(t, inkLog()...)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			rig.append(pageAdd(testID(0x80+byte(i)), uint32(2+i), nil, link.BoundsFixed))
		}
	}()
	uuid := rig.uuid()
	go func() {
		defer wg.Done()
		for seq := uint32(1); seq <= rounds; seq++ {
			if _, err := rig.svc.writeNoteMeta(uuid, func() (*domain.Notebook, error) {
				return rig.svc.writeDescription(uuid, kitchen, seq)
			}); err != nil {
				t.Error(err)
			}
		}
	}()
	wg.Wait()
	if err := rig.replicas.End(); err != nil {
		t.Fatal(err)
	}
	meta := rig.notebook().Storable().Meta()
	if meta["note_meta_seq"] != strconv.Itoa(rounds) || meta["note_pages"] != strconv.Itoa(2+rounds) ||
		meta["note_synced_seq"] != strconv.Itoa(6+rounds) || meta["display_name"] != kitchen.Title {
		t.Errorf(".meta %v", meta)
	}
}

// Queued lines reach the asset on the timer alone, and a failed write is reported by the next
// Append and Flush rather than lost.
func TestReplica_WritesOnTheTimerAndReportsAFailedWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := strokesLog(3)
		rig := newReplicaRig(t, records)
		opened, err := rig.replicas.Open(noteID)
		if err != nil {
			t.Fatal(err)
		}
		r := opened.(*NoteReplica)
		appendRecord := func(rec link.Record) error {
			body, err := rec.Body()
			if err != nil {
				t.Fatal(err)
			}
			return r.Append(rec, body)
		}
		if err := appendRecord(records[0]); err != nil {
			t.Fatal(err)
		}
		if err := appendRecord(records[2]); err == nil || r.Cursor().Seq != 1 {
			t.Errorf("a record out of order was taken: %v at %d", err, r.Cursor().Seq)
		}
		c, err := rig.notebooks.Load(r.UUID())
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(flushAfter)
		synctest.Wait()
		if !bytes.Equal(rig.assetOrNil(c, StrokesKey), jsonlOf(t, records[:1])) {
			t.Fatal("the timer did not write the queue")
		}

		if err := os.RemoveAll(rig.dir(c)); err != nil {
			t.Fatal(err)
		}
		if err := appendRecord(records[1]); err != nil {
			t.Fatal(err)
		}
		if err := r.Flush(); err == nil {
			t.Fatal("a failed write was not reported")
		}
		if err := appendRecord(records[2]); err == nil {
			t.Error("an Append after a failed write was taken")
		}
		if err := rig.replicas.End(); err == nil {
			t.Error("End hid a failed write")
		}
	})
}

// A forgotten replica takes nothing and is not ended; restored, it takes records again and its
// queue is written as if it had never been forgotten.
func TestReplica_ForgetStopsWritesAndRestorePutsThemBack(t *testing.T) {
	records := strokesLog(2)
	rig := newReplicaRig(t, records)
	rig.replicas.flushAfter = time.Hour
	opened, err := rig.replicas.Open(noteID)
	if err != nil {
		t.Fatal(err)
	}
	r := opened.(*NoteReplica)
	appendRecord := func(rec link.Record) error {
		body, err := rec.Body()
		if err != nil {
			t.Fatal(err)
		}
		return r.Append(rec, body)
	}
	if err := appendRecord(records[0]); err != nil {
		t.Fatal(err)
	}
	restore := rig.replicas.forget(r.UUID())
	if err := appendRecord(records[1]); !errors.Is(err, errForgotten) {
		t.Errorf("an Append to a forgotten replica: %v", err)
	}
	restore()
	if err := appendRecord(records[1]); err != nil {
		t.Fatalf("an Append after restore: %v", err)
	}
	c, err := rig.notebooks.Load(r.UUID())
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.replicas.End(); err != nil {
		t.Fatal(err)
	}
	if got := rig.assetOrNil(c, StrokesKey); !bytes.Equal(got, jsonlOf(t, records[:2])) {
		t.Errorf("asset after restore and End: %q", got)
	}
}

// expectPageLogs checks that c's pages' logs are the ones records, its whole log, give: exactly
// each page present in their replay has one, holding the records about no page and the records
// about it, in order, byte for byte, whose replay gives that page with the export and the key the
// whole log gives it; and the page names its origin and its log.
func (rig *replicaRig) expectPageLogs(c *domain.Notebook, records []link.Record) {
	rig.t.Helper()
	whole := ReadStrokeBasedNote(c.UUID(), jsonlOf(rig.t, records))
	logs := map[string]bool{}
	for i, p := range whole.Pages() {
		key := pageLogName(p.ID)
		logs[key] = true
		var own []link.Record
		for _, r := range records {
			if r.Op == link.OpNoteHeader || r.Op == link.OpNoteProperty || r.Page == p.ID {
				own = append(own, r)
			}
		}
		held := rig.assetOrNil(c, key)
		if !bytes.Equal(held, jsonlOf(rig.t, own)) {
			rig.t.Errorf("the log of page %s holds\n%s\nwant\n%s", p.ID, held, jsonlOf(rig.t, own))
		}
		one := ReadPageLog(c.UUID(), held)
		export, _ := one.ExportPage(0)
		wantExport, _ := whole.ExportPage(i)
		key0, _ := one.PageKey(0)
		wantKey, _ := whole.PageKey(i)
		if one.PageCount() != 1 || !bytes.Equal(export, wantExport) || key0 != wantKey {
			rig.t.Errorf("the log of page %s replays to %d pages, key %s, export\n%s\nwant key %s, export\n%s", p.ID, one.PageCount(), key0, export, wantKey, wantExport)
		}
		pg, _ := c.Page(p.ID.String())
		if pg.StringAttr(AttrPageOrigin) != domain.NewLeafAddress(c.UUID(), p.ID.String()).String() ||
			pg.StringAttr(AttrPageStrokes) != domain.NewLeafAddress(c.UUID(), key).String() {
			rig.t.Errorf("page %s names origin %q and log %q", p.ID, pg.StringAttr(AttrPageOrigin), pg.StringAttr(AttrPageStrokes))
		}
	}
	entries, err := os.ReadDir(rig.dir(c))
	if err != nil {
		rig.t.Fatal(err)
	}
	for _, e := range entries {
		if _, isLog := newTestPageKind().LogOf(e.Name()); isLog && !logs[e.Name()] {
			rig.t.Errorf("%s is the log of no page present", e.Name())
		}
	}
}

// pageLogsWritten are the pages' logs of c written since the last call, which marks every page
// log as written long ago.
func (rig *replicaRig) pageLogsWritten(c *domain.Notebook) []string {
	rig.t.Helper()
	longAgo := time.Unix(1, 0)
	entries, err := os.ReadDir(rig.dir(c))
	if err != nil {
		rig.t.Fatal(err)
	}
	var written []string
	for _, e := range entries {
		if _, isLog := newTestPageKind().LogOf(e.Name()); !isLog {
			continue
		}
		path := filepath.Join(rig.dir(c), e.Name())
		if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(longAgo) {
			written = append(written, e.Name())
		}
		if err := os.Chtimes(path, longAgo, longAgo); err != nil {
			rig.t.Fatal(err)
		}
	}
	return written
}

// Each page present in a followed note keeps its own log as each record is written: a stroke
// reaches its own page's log and no other's, a whiteboard's page as any other's; a record about no
// page reaches every page's log; a page added has a log begun with the records about no page, a
// page removed loses its log, a record about it while removed reaches none, and the page added back
// has its log again, whole; a settle that brings nothing writes no log. A rewind brings every log
// back to the published log it leaves, a page it removes losing its log.
func TestReplica_EachPageKeepsItsOwnLog(t *testing.T) {
	rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsUnbounded),
		strokeAdd(page(1), stroke(1)))
	c := rig.notebook()
	rig.expectPageLogs(c, rig.appended)
	rig.pageLogsWritten(c)
	p1, p2, p3 := pageLogName(page(1)), pageLogName(page(2)), pageLogName(page(3))
	for _, step := range []struct {
		name    string
		records []link.Record
		written []string
	}{
		{"a stroke on page 1", []link.Record{strokeAdd(page(1), stroke(2))}, []string{p1}},
		{"a stroke on the whiteboard's page", []link.Record{strokeAdd(page(2), stroke(3), offSheet)}, []string{p2}},
		{"a note property", []link.Record{noteProperty("x.later", "a")}, []string{p1, p2}},
		{"a page added and drawn on", []link.Record{pageAdd(page(3), 2, nil, link.BoundsFixed), strokeAdd(page(3), stroke(4))}, []string{p3}},
		{"a page removed", []link.Record{pageRemove(page(1))}, nil},
		{"a stroke on the removed page and a new header", []link.Record{strokeAdd(page(1), stroke(5)), header("Renamed")}, []string{p2, p3}},
		{"the page added back", []link.Record{pageAdd(page(1), 0, nil, link.BoundsFixed)}, []string{p1}},
		{"nothing new", nil, nil},
	} {
		rig.append(step.records...)
		if err := rig.replica.Settle(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		c := rig.notebook()
		rig.expectPageLogs(c, rig.appended)
		if got := rig.pageLogsWritten(c); !slices.Equal(got, step.written) {
			t.Errorf("%s: wrote %q, want %q", step.name, got, step.written)
		}
	}
	if err := rig.replica.Rewind(9); err != nil {
		t.Fatal(err)
	}
	rig.expectPageLogs(rig.notebook(), rig.appended[:9])
}

// pageAttrs are the attrs of page p of the notebook as stored now.
func (rig *replicaRig) pageAttrs(p link.ID) map[string]interface{} {
	rig.t.Helper()
	pg, ok := rig.notebook().Page(p.String())
	if !ok {
		rig.t.Fatalf("no page %s", p)
	}
	return pg.Attrs
}

// setPage writes attrs into page p of the stored notebook, as a transcript kept or failed does.
func (rig *replicaRig) setPage(p link.ID, attrs map[string]interface{}) {
	rig.t.Helper()
	_, err := rig.notebooks.Update(rig.notebook().UUID(), func(nb *domain.Notebook) {
		nb.EditPage(p.String(), func(pg *domain.SieveBlock) { maps.Copy(pg.Attrs, attrs) })
	})
	if err != nil {
		rig.t.Fatal(err)
	}
}

// Each save a following replica makes is one write its notebook's service tells of: the notebook
// itself updated, as stored then, and its pages as the records leave them, each "{page} status={job
// status} name={name}" in order; a settle that brings nothing writes nothing and tells nobody.
func TestReplica_ASaveIsOneWriteOfTheNotebook(t *testing.T) {
	own := func(title string) string { return "own name=" + title + " title=" + title + " seq=5" }
	p1, p2, p3 := page(1).String(), page(2).String(), page(3).String()
	before := []string{p1 + " status=COMPLETE name=", p2 + " status=COMPLETE name="}
	for _, tc := range []struct {
		name    string
		records []link.Record
		told    []string
		pages   []string
	}{
		{"nothing new", nil, nil, before},
		{"a stroke on an untranscribed page", []link.Record{strokeAdd(page(2), stroke(2))}, []string{own("Ideas")}, before},
		{"a stroke on a transcribed page", []link.Record{strokeAdd(page(1), stroke(2))}, []string{own("Ideas")},
			[]string{p1 + " status=PENDING name=", p2 + " status=COMPLETE name="}},
		{"a stroke removed", []link.Record{strokeRemove(page(1), stroke(1))}, []string{own("Ideas")},
			[]string{p1 + " status=PENDING name=", p2 + " status=COMPLETE name="}},
		{"a page added", []link.Record{pageAdd(page(3), 2, nil, link.BoundsFixed)}, []string{own("Ideas")},
			append(slices.Clone(before), p3+" status=COMPLETE name=")},
		{"a page added where one is", []link.Record{pageAdd(page(2), 0, nil, link.BoundsFixed)}, []string{own("Ideas")}, before},
		{"a page removed", []link.Record{pageRemove(page(2))}, []string{own("Ideas")}, before[:1]},
		{"a page's template", []link.Record{pageTemplate(page(1), dots)}, []string{own("Ideas")},
			[]string{p1 + " status=PENDING name=", p2 + " status=COMPLETE name="}},
		{"a page named", []link.Record{pageProperty(page(2), "name", "Plans")}, []string{own("Ideas")},
			[]string{p1 + " status=COMPLETE name=", p2 + " status=COMPLETE name=Plans"}},
		{"a note property", []link.Record{noteProperty("x.later", "a")}, []string{own("Ideas")}, before},
		{"a new header", []link.Record{header("Renamed")}, []string{own("Renamed")}, before},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
				pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
			rig.setPage(page(1), map[string]interface{}{AttrTranscriptKey: "k1", "status": string(domain.BlockStatusComplete),
				AttrTranscript: domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "kept"})}})
			heard := &heardWrites{notebooks: rig.notebooks}
			rig.notebooks.publishTo(heard)
			rig.append(tc.records...)
			if err := rig.replica.Settle(); err != nil {
				t.Fatal(err)
			}
			if got := heard.take(); !slices.Equal(got, tc.told) {
				t.Errorf("told %q, want %q", got, tc.told)
			}
			var pages []string
			kind := newTestPageKind()
			for _, pg := range rig.notebook().Pages() {
				pages = append(pages, fmt.Sprint(pg.ID, " status=", kind.Status(&pg), " name=", pg.StringAttr("name")))
			}
			if !slices.Equal(pages, tc.pages) {
				t.Errorf("pages %q, want %q", pages, tc.pages)
			}
		})
	}
}

// What Sieve derived for a page outlives every save of the note, and the replica marks a page due
// again when it is written on: a stroke marks its ready page stale on the timed flush, once; a page
// template sets a failed page due; a rename marks no page; notebookOf carries the derived attrs.
// Opening the replica marks nothing but the pages of records past note_synced_seq.
func TestReplica_MarksWrittenPagesDueAndKeepsWhatWasDerived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := logOf(header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
			strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)), pageTemplate(page(2), dots), header("Renamed"),
			strokeAdd(page(2), stroke(3)))
		rig := newReplicaRig(t, nil)
		opened, err := rig.replicas.Open(noteID)
		if err != nil {
			t.Fatal(err)
		}
		r := opened.(*NoteReplica)
		appendRecord := func(rec link.Record) {
			t.Helper()
			body, err := rec.Body()
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Append(rec, body); err != nil {
				t.Fatal(err)
			}
		}
		for _, rec := range all[:3] {
			appendRecord(rec)
		}
		transcript := domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "kept"})}
		rig.setPage(page(1), map[string]interface{}{AttrTranscript: transcript, AttrTranscriptKey: "k1", "status": string(domain.BlockStatusComplete),
			AttrPageImage: "sieve://x/page.png", AttrPageDrawing: "sieve://x/drawing.svg"})
		rig.setPage(page(2), map[string]interface{}{"status": string(domain.BlockStatusError), "error": "no"})

		if nb, ok := rig.replicas.notebookOf(r.UUID()); !ok || nb.Pages()[0].Attrs[AttrTranscriptKey] != "k1" {
			t.Errorf("notebookOf while following lacks the derived attrs: %v, %t", nb, ok)
		}

		appendRecord(all[3])
		time.Sleep(flushAfter)
		synctest.Wait()
		if status := rig.pageAttrs(page(1))["status"]; status != string(domain.BlockStatusPending) {
			t.Fatalf("the timed flush left page 1 %v, want it due", status)
		}
		// A save writes the content file, then the .meta that holds the version: the status can be read
		// between the two. Flush waits for the save to be done.
		if err := r.Flush(); err != nil {
			t.Fatal(err)
		}
		version := rig.notebook().Version()
		appendRecord(all[4])
		if err := r.Flush(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(flushAfter)
		synctest.Wait()
		if v := rig.notebook().Version(); v != version {
			t.Errorf("a second stroke on a stale page wrote the block: version %d → %d", version, v)
		}
		if p2 := rig.pageAttrs(page(2)); p2["status"] != string(domain.BlockStatusError) {
			t.Errorf("a stroke on page 1 touched page 2: %v", p2)
		}

		appendRecord(all[5])
		p1, p2 := rig.pageAttrs(page(1)), rig.pageAttrs(page(2))
		if p1[AttrTranscriptKey] != "k1" || p1[AttrPageImage] != "sieve://x/page.png" || p1[AttrPageDrawing] != "sieve://x/drawing.svg" || len(newTestPageKind().Children(&domain.SieveBlock{Attrs: p1})) != 1 {
			t.Errorf("a save lost page 1's derived attrs: %v", p1)
		}
		if _, has := p2["status"]; has || p2["error"] != nil {
			t.Errorf("a failed page with no transcript is not due after its template changed: %v", p2)
		}

		rig.setPage(page(1), map[string]interface{}{"status": string(domain.BlockStatusComplete)})
		rig.setPage(page(2), map[string]interface{}{AttrTranscript: transcript, AttrTranscriptKey: "k2", "status": string(domain.BlockStatusError), "error": "no"})
		appendRecord(all[6])
		if p1, p2 := rig.pageAttrs(page(1)), rig.pageAttrs(page(2)); p1["status"] != string(domain.BlockStatusComplete) || p2["status"] != string(domain.BlockStatusError) {
			t.Errorf("a rename marked a page: %v %v", p1, p2)
		}
		if err := rig.replicas.End(); err != nil {
			t.Fatal(err)
		}

		rig.restart()
		if _, err := rig.replicas.Open(noteID); err != nil {
			t.Fatal(err)
		}
		if err := rig.replicas.End(); err != nil {
			t.Fatal(err)
		}
		if p1 := rig.pageAttrs(page(1)); p1["status"] != string(domain.BlockStatusComplete) {
			t.Errorf("opening the replica marked page 1: %v", p1)
		}

		rig.setPage(page(2), map[string]interface{}{"status": string(domain.BlockStatusComplete)})
		rig.writeLog(rig.notebook(), jsonlOf(t, all))
		rig.restart()
		if _, err := rig.replicas.Open(noteID); err != nil {
			t.Fatal(err)
		}
		if err := rig.replicas.End(); err != nil {
			t.Fatal(err)
		}
		if p1, p2 := rig.pageAttrs(page(1)), rig.pageAttrs(page(2)); p1["status"] != string(domain.BlockStatusComplete) || p2["status"] != string(domain.BlockStatusPending) {
			t.Errorf("a stroke past note_synced_seq: page 1 %v, page 2 %v", p1["status"], p2["status"])
		}
	})
}

// A page is marked due only when a record moved its key: a rename, a note property or a page's name
// in an ordinary notebook marks none; a template for the note marks the pages drawn with it; a
// page's template its page; another page shape every page. It is so as the record is appended, through
// a catch-up, through a staged catch-up resumed, and for records past note_synced_seq on open.
func TestReplica_MarksOnlyThePagesWhoseKeyMoved(t *testing.T) {
	base := func() []link.Record {
		return []link.Record{header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, dots, link.BoundsFixed),
			strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2))}
	}
	reshaped := header("Ideas")
	reshaped.PageAspect = 1
	retemplated := header("Ideas")
	retemplated.Template = dots
	records := []struct {
		name  string
		rec   link.Record
		stale []link.ID
	}{
		{"a rename", header("Renamed"), nil},
		{"a note property", noteProperty("tag", "work"), nil},
		{"a page name", pageProperty(page(1), "name", "2026-01-05"), nil},
		{"a note template", retemplated, []link.ID{page(1)}},
		{"a page template", pageTemplate(page(2), ruled), []link.ID{page(2)}},
		{"a page shape", reshaped, []link.ID{page(1), page(2)}},
	}
	ways := []struct {
		name string
		run  func(t *testing.T, rig *replicaRig, all []link.Record)
	}{
		{"appended", func(t *testing.T, rig *replicaRig, all []link.Record) {
			opened, err := rig.replicas.Open(noteID)
			if err != nil {
				t.Fatal(err)
			}
			rec := all[len(all)-1]
			body, err := rec.Body()
			if err != nil {
				t.Fatal(err)
			}
			if err := opened.Append(rec, body); err != nil {
				t.Fatal(err)
			}
			if err := rig.replicas.End(); err != nil {
				t.Fatal(err)
			}
		}},
		{"caught up", func(t *testing.T, rig *replicaRig, all []link.Record) {
			rig.companion.SetRecords(all)
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
		}},
		{"resumed", func(t *testing.T, rig *replicaRig, all []link.Record) {
			if err := rig.staging.Append(rig.notebook().UUID(), jsonlOf(t, all[len(all)-1:])); err != nil {
				t.Fatal(err)
			}
			rig.restart()
			rig.companion.SetRecords(all)
			if err := rig.sync(); err != nil {
				t.Fatal(err)
			}
		}},
		{"past note_synced_seq", func(t *testing.T, rig *replicaRig, all []link.Record) {
			rig.writeLog(rig.notebook(), jsonlOf(t, all))
			rig.restart()
			if _, err := rig.replicas.Open(noteID); err != nil {
				t.Fatal(err)
			}
			if err := rig.replicas.End(); err != nil {
				t.Fatal(err)
			}
		}},
	}
	transcript := domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "kept"})}
	for _, way := range ways {
		for _, tc := range records {
			t.Run(way.name+"/"+tc.name, func(t *testing.T) {
				all := logOf(append(base(), tc.rec)...)
				rig := newReplicaRig(t, all[:len(all)-1])
				if err := rig.sync(); err != nil {
					t.Fatal(err)
				}
				for _, p := range []link.ID{page(1), page(2)} {
					rig.setPage(p, map[string]interface{}{AttrTranscript: transcript, AttrTranscriptKey: "k", "status": string(domain.BlockStatusComplete)})
				}
				rig.restart()

				way.run(t, rig, all)

				for _, p := range []link.ID{page(1), page(2)} {
					want := domain.BlockStatusComplete
					if slices.Contains(tc.stale, p) {
						want = domain.BlockStatusPending
					}
					if got := rig.pageAttrs(p)["status"]; got != string(want) {
						t.Errorf("page %s is %v, want %s", p, got, want)
					}
				}
			})
		}
	}
}
