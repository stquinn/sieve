package notebook

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"slices"
	"sync"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
)

// PageLogs keeps the log of each page of each notebook beside the notebook's log, as the asset
// InkPageKind.LogKey names, which the page's strokes attr addresses (InkPageKind.Place).
//
// A page's log is the notebook's log with every record about another page left out: every
// note-header and note-property record, and every record about the page, in the notebook's order,
// each line byte for byte as the notebook's log holds it, seq included; ReadPageLog reads
// it. Exactly the pages the notebook's log holds present have a log: a page the log removes loses
// it, and a page the log adds back has it again, whole.
//
// Bring is how page logs move: it is called after every write of a notebook's log, and by
// Reconcile for every notebook. Writing a page's log on its own tells nobody. read answers a page
// from its log without reading the notebook's. It is safe for concurrent use; Bring and read take
// no lock of the notebook's replica and may be called under one.
type PageLogs struct {
	notebooks *notebookService

	mu sync.Mutex
	// brought is, by notebook uuid, how far that notebook's page logs were last brought.
	brought map[string]*broughtLogs
}

// broughtLogs is how far the page logs of one notebook stand: the first length bytes of its log,
// replayed into fold and reaching cursor, sum their running SHA-256, of which common are the lines
// about no page, and seen every page a record so far was about. Its lock is held while the logs are
// brought and while one is read.
type broughtLogs struct {
	mu sync.Mutex
	// known is false until a pass over the whole log has brought the page logs, and after a write
	// of them failed.
	known  bool
	length int64
	cursor link.Cursor
	sum    hash.Hash
	fold   *StrokeBasedNote
	common []byte
	seen   map[link.ID]bool
}

// pageLogRead is a page's log as it stands with what is not yet written of its notebook's log, and
// the key of the notebook's whole log it stands at: what a replay of that whole log would read and
// reach.
type pageLogRead struct {
	log []byte
	at  logKey
}

// newPageLogs keeps the page logs of the notebooks of notebooks.
func newPageLogs(notebooks *notebookService) *PageLogs {
	return &PageLogs{notebooks: notebooks, brought: map[string]*broughtLogs{}}
}

// Bring brings the page logs of nb up to nb's log, which is now at bytes followed by tail.
//
// When the page logs were last brought to a log of exactly at bytes, only tail is read: each line
// is appended to the log of each page present that it is about, a line about no page to every page
// present; a page added is given a log of the lines about no page before it, then its own; a page
// removed has its log deleted. Each page log is written at most once per call.
//
// Otherwise, and when tail adds back a page that was removed, nb's log is read whole as it is
// stored now, up to its first damaged line, and every page's log is brought to it: a log that
// holds all it should is not written, a log the notebook's log goes on from is appended to, and any
// other is written again whole; the log of a page the notebook's log does not hold present is
// deleted; and every page the notebook holds that its log holds is placed (InkPageKind.Place),
// through NotebookService.Update, which writes nothing for a page placed already.
//
// A failed write is returned, and the next call reads the notebook's log whole.
func (l *PageLogs) Bring(nb *domain.Notebook, at int64, tail []byte) error {
	b := l.of(nb.UUID())
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.known && b.length == at {
		if appended, err := l.appendTail(nb, b, tail); appended || err != nil {
			return err
		}
	}
	return l.rebuild(nb.UUID(), b)
}

// ReconcileJobCategory is the category of the jobs that bring every notebook up to what is stored
// as a library opens: PageLogs.ReconcileJob and PageTranscripts.ReconcileJob. Its pool is to have
// one worker: both write the notebooks, and they must not run beside each other.
const ReconcileJobCategory = "ink-reconcile"

// ReconcileJob is Reconcile, as a job of ReconcileJobCategory.
func (l *PageLogs) ReconcileJob() services.JobDescriptor {
	return services.JobDescriptor{
		Category: ReconcileJobCategory,
		Meta:     domain.JobInfo{Label: "Checking notebooks' page logs"},
		Job:      services.NewJob(ident.New(), func() (any, error) { l.Reconcile(); return nil, nil }),
	}
}

// Reconcile brings the page logs of every notebook up to its log as stored (Bring); a notebook
// whose logs cannot be brought is logged.
func (l *PageLogs) Reconcile() {
	found, err := l.notebooks.find(nil)
	if err != nil {
		logger.Warn("ink: finding the notebooks whose page logs to bring", "err", err.Error())
		return
	}
	for uuid := range found {
		nb, err := l.notebooks.Load(uuid)
		if err == nil {
			var size int64
			if log, lerr := l.notebooks.loadAsset(nb, StrokesKey); lerr == nil {
				size = log.Size()
			}
			err = l.Bring(nb, size, nil)
		}
		if err != nil {
			logger.Warn("ink: bringing a notebook's page logs", "container", uuid, "err", err.Error())
		}
	}
}

// read is the log of page of nb followed by the lines of tail, the notebook's records after its
// stored log not yet written, that are about page or about no page, and the key of the notebook's
// stored log followed by tail. It reads neither the notebook's stored log nor tail's other lines
// into a note. It is false, and nothing is to be answered from it, unless the page logs of nb were
// brought to a log as long as the one stored now, the page is present there and its log is held,
// and every line of tail is the next record of the log.
func (l *PageLogs) read(nb *domain.Notebook, page link.ID, tail []byte) (pageLogRead, bool) {
	b := l.of(nb.UUID())
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.known || b.fold.present(page) < 0 {
		return pageLogRead{}, false
	}
	var stored int64
	if asset, err := l.notebooks.loadAsset(nb, StrokesKey); err == nil {
		stored = asset.Size()
	}
	if stored != b.length {
		return pageLogRead{}, false
	}
	asset, err := l.notebooks.loadAsset(nb, NewInkPageKind(l.notebooks.registry).LogKey(page.String()))
	if err != nil {
		return pageLogRead{}, false
	}
	log := asset.Body()
	cloner, ok := b.sum.(hash.Cloner)
	if len(log) == 0 || !ok {
		return pageLogRead{}, false
	}
	sum, err := cloner.Clone()
	if err != nil {
		return pageLogRead{}, false
	}
	cursor := b.cursor
	err = l.lines(tail, func(rec link.Record, line []byte) error {
		body, err := rec.Body()
		if err != nil {
			return err
		}
		if err := cursor.Accept(rec, body); err != nil {
			return err
		}
		if about, ok := l.about(rec); !ok || about == page {
			log = append(log, line...)
		}
		return nil
	})
	if err != nil {
		return pageLogRead{}, false
	}
	sum.Write(tail)
	at := logKey{length: int(b.length) + len(tail), seq: cursor.Seq}
	sum.Sum(at.sum[:0])
	return pageLogRead{log: log, at: at}, true
}

// of is the record of how far the page logs of notebook uuid stand, made unknown when there is
// none.
func (l *PageLogs) of(uuid string) *broughtLogs {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.brought[uuid]
	if !ok {
		b = &broughtLogs{}
		l.brought[uuid] = b
	}
	return b
}

// errPageRestored is a tail that adds back a page that was removed, whose log only a whole read
// can give.
var errPageRestored = errors.New("ink: a page was added back")

// appendTail is Bring when b stands where tail begins: the lines of tail appended to the logs of
// the pages they are about. It reports false, having written nothing, for a tail that adds back a
// removed page or has a line that does not parse or is not the next record; b is then to be
// rebuilt. b.mu is held.
func (l *PageLogs) appendTail(nb *domain.Notebook, b *broughtLogs, tail []byte) (bool, error) {
	// adds are the bytes to write to each page's log, in the order the pages were first written
	// to; begun are the pages whose log adds holds whole, and gone those whose log is deleted.
	var order, gone []link.ID
	adds := map[link.ID][]byte{}
	begun := map[link.ID]bool{}
	add := func(page link.ID, line []byte) {
		if _, ok := adds[page]; !ok {
			order = append(order, page)
		}
		adds[page] = append(adds[page], line...)
	}
	cursor := b.cursor
	err := l.lines(tail, func(rec link.Record, line []byte) error {
		body, err := rec.Body()
		if err != nil {
			return err
		}
		if err := cursor.Accept(rec, body); err != nil {
			return err
		}
		page, about := l.about(rec)
		if !about {
			for _, p := range b.fold.pages {
				add(p.ID, line)
			}
			b.common = append(b.common, line...)
			b.fold.Apply(rec)
			return nil
		}
		was := b.fold.present(page) >= 0
		b.fold.Apply(rec)
		now := b.fold.present(page) >= 0
		switch {
		case now && !was:
			if b.seen[page] {
				return errPageRestored
			}
			add(page, b.common)
			add(page, line)
			begun[page] = true
		case now:
			add(page, line)
		case was:
			if !begun[page] {
				gone = append(gone, page)
			}
			delete(adds, page)
			delete(begun, page)
		}
		b.seen[page] = true
		return nil
	})
	if err != nil {
		return false, nil
	}
	b.known = false
	kind := NewInkPageKind(l.notebooks.registry)
	for _, page := range order {
		data, ok := adds[page]
		if !ok {
			continue
		}
		write := l.notebooks.appendAsset
		if begun[page] {
			write = l.notebooks.saveAsset
		}
		if _, err := write(nb, kind.LogKey(page.String()), data); err != nil {
			return true, fmt.Errorf("ink: writing the log of page %s of %s: %w", page, nb.UUID(), err)
		}
	}
	for _, page := range gone {
		if err := l.notebooks.deleteAsset(nb, kind.LogKey(page.String())); err != nil {
			return true, fmt.Errorf("ink: deleting the log of page %s of %s: %w", page, nb.UUID(), err)
		}
	}
	b.sum.Write(tail)
	b.known, b.length, b.cursor = true, b.length+int64(len(tail)), cursor
	return true, nil
}

// rebuild is Bring reading the log of notebook uuid whole. b.mu is held.
func (l *PageLogs) rebuild(uuid string, b *broughtLogs) error {
	b.known = false
	nb, err := l.notebooks.Load(uuid)
	if err != nil {
		return err
	}
	var log []byte
	if asset, err := l.notebooks.loadAsset(nb, StrokesKey); err == nil {
		log = asset.Body()
	}
	fold := NewHeaderFold(uuid)
	var common []byte
	seen := map[link.ID]bool{}
	want := map[link.ID][]byte{}
	at := 0
	cursor, read := fold.ReadOn(log, link.Cursor{}, 0, func(rec link.Record) {
		end := at + bytes.IndexByte(log[at:], '\n') + 1
		line := log[at:end]
		at = end
		fold.Apply(rec)
		page, about := l.about(rec)
		if !about {
			common = append(common, line...)
			for p := range want {
				want[p] = append(want[p], line...)
			}
			return
		}
		if !seen[page] {
			want[page] = slices.Clone(common)
		}
		seen[page] = true
		want[page] = append(want[page], line...)
	})
	kind := NewInkPageKind(l.notebooks.registry)
	present := map[string]bool{}
	for _, p := range fold.pages {
		present[p.ID.String()] = true
		key := kind.LogKey(p.ID.String())
		var held []byte
		if asset, err := l.notebooks.loadAsset(nb, key); err == nil {
			held = asset.Body()
		}
		var werr error
		switch whole := want[p.ID]; {
		case bytes.Equal(held, whole):
		case len(held) > 0 && bytes.HasPrefix(whole, held):
			_, werr = l.notebooks.appendAsset(nb, key, whole[len(held):])
		default:
			_, werr = l.notebooks.saveAsset(nb, key, whole)
		}
		if err := werr; err != nil {
			return fmt.Errorf("ink: writing the log of page %s of %s: %w", p.ID, uuid, err)
		}
	}
	for _, a := range nb.Assets() {
		if page, ok := kind.LogOf(a.Key()); ok && !present[page.String()] {
			if err := l.notebooks.deleteAsset(nb, a.Key()); err != nil {
				return fmt.Errorf("ink: deleting the log of page %s of %s: %w", page, uuid, err)
			}
		}
	}
	if _, err := l.notebooks.Update(uuid, func(nb *domain.Notebook) {
		for id := range present {
			nb.EditPage(id, func(pg *domain.SieveBlock) { kind.Place(pg, uuid) })
		}
	}); err != nil {
		return fmt.Errorf("ink: placing the pages of %s: %w", uuid, err)
	}
	sum := sha256.New()
	sum.Write(log[:read])
	b.known, b.length, b.cursor, b.sum, b.fold, b.common, b.seen = true, int64(read), cursor, sum, fold, common, seen
	return nil
}

// lines calls each with every line of tail and its record, in order, and stops at the first error
// it returns; a line that has no "\n" or does not parse is an error.
func (l *PageLogs) lines(tail []byte, each func(link.Record, []byte) error) error {
	for read := 0; read < len(tail); {
		end := bytes.IndexByte(tail[read:], '\n')
		if end < 0 {
			return errors.New("ink: a log ends inside a line")
		}
		line := tail[read : read+end+1]
		rec, err := link.ParseJSONLine(line)
		if err != nil {
			return err
		}
		if err := each(rec, line); err != nil {
			return err
		}
		read += end + 1
	}
	return nil
}

// about is the page rec is about; false for a record about no page, the note's header and
// properties.
func (l *PageLogs) about(rec link.Record) (link.ID, bool) {
	switch rec.Op {
	case link.OpPageAdd, link.OpPageRemove, link.OpPageTemplate, link.OpPageProperty, link.OpStrokeAdd, link.OpStrokeRemove:
		return rec.Page, true
	}
	return link.ID{}, false
}
