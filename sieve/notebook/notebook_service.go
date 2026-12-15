package notebook

import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
)

// NotebookSessions is what may be holding a notebook open beside its service: a
// tablet's sync session, which replicates the notebook as its tablet writes it.
// NotebookService makes a rename and a delete through it, so that a session
// holding the notebook takes the write in step. InkService implements it;
// until one is registered, no session holds any notebook.
type NotebookSessions interface {
	// Rename makes write, the write of a name given by hand to the .meta of
	// notebook uuid alone, under the session holding the notebook, which then
	// holds what was written, and has the sessions show the notebook as written:
	// its name and description reach its tablet. It returns what write returns.
	Rename(uuid string, write func() (*domain.Notebook, error)) (*domain.Notebook, error)
	// Delete makes remove, the removal of notebook uuid, once no session will
	// write the notebook again, and returns what remove returns. A session that
	// still needs the notebook refuses, and remove is not called.
	Delete(uuid string, remove func() error) error
}

// noSessions is the NotebookSessions of a service no session is registered on:
// it holds no notebook, and makes each write directly.
type noSessions struct{}

func (noSessions) Rename(_ string, write func() (*domain.Notebook, error)) (*domain.Notebook, error) {
	return write()
}

func (noSessions) Delete(_ string, remove func() error) error { return remove() }

// MaxNotebookNameBytes is the longest name a notebook may be given: the longest
// META carries to its tablet (docs/ink-contract.md §7.3).
const MaxNotebookNameBytes = 512

// ErrNotebookNameTooLong is a notebook given a name longer than
// MaxNotebookNameBytes.
var ErrNotebookNameTooLong = fmt.Errorf("a notebook's name is at most %d bytes", MaxNotebookNameBytes)

// ErrNotebookNamedByTablet is a rename of a notebook its tablet names
// (domain.Notebook.Renamable).
var ErrNotebookNamedByTablet = errors.New("the notebook is named by its tablet")

// ContainerChangeListener is told that a container changed behind whoever holds
// it open, so that an open session adopts what the container's owner now holds.
// editor.EditorService implements it.
type ContainerChangeListener interface {
	Refresh(uuid string) error
}

// NotebookService owns every notebook: every store.TypeNotebook storable. It is to a domain.Notebook
// what services.ChatService is to a domain.Chat, and the one writer of a notebook's files: its .meta,
// which holds its facts, and its content file, which holds its pages. A notebook is born in
// domain.DigitalInk and may be moved to any of domain.NotebookCategories, where Find looks.
//
// As a services.ContainerService: New makes nothing, since a notebook is made on the tablet it is
// written on (Create), so every kind is services.ErrNotMadeHere. Rename gives the notebook a name,
// trimmed, by hand, in its .meta alone, through its sessions (NotebookSessions.Rename): a description
// then keeps it, and it is sent to the tablet again. A blank name hands naming back: the notebook is
// called by its tablet's title, when that is marked a person's, and holds a description of no seq, so
// it is described when next due, and what is next described is sent. A name longer than
// MaxNotebookNameBytes is ErrNotebookNameTooLong, a notebook that is not Renamable (a diary)
// ErrNotebookNamedByTablet. Delete removes the notebook, its history and its assets, through its
// sessions (NotebookSessions.Delete), which refuse it while a tablet still needs the notebook; the
// removal runs apart from every write, so a write that started first finishes before the notebook
// goes and one that starts after finds no notebook. A uuid naming no notebook is
// domain.ErrNotNotebook to every verb that takes one.
//
// It tells its services.ContainerEvents of each write: a write of the content file as saved, and as
// updated too when the .meta it writes with it changes more than the store's own stamps; a write of
// the .meta alone and a create as updated; a delete as deleted. Its ContainerChangeListener hears each
// successful Save, each Update that writes and each .meta verb.
//
// Every notebook is read in the shape it has now (domain.NotebookMigrator): its facts in its .meta,
// and each page's transcription in its job status. One stored in an older shape is migrated as it is
// read, and written in that shape at its next write, or by MigrateStored.
//
// The setters are wiring: each must be called before the service is shared.
type NotebookService interface {
	services.ContainerService
	// SetSessions registers what may be holding a notebook open beside the service; nil is nothing.
	SetSessions(sessions NotebookSessions)
	// SetEvents registers who hears each write; nil hears nothing.
	SetEvents(events services.ContainerEvents)
	// SetChangeListener registers who is told each notebook a write changed.
	SetChangeListener(l ContainerChangeListener)
	// Create makes a new notebook with no pages, in domain.DigitalInk. Its uuid is minted here and
	// handed to facts, which returns the notebook's facts as .meta values (domain.NotebookFacts.Meta).
	// Its .meta holds its uuid, those facts and the counts of its pages (domain.Notebook.PageCounts).
	Create(facts func(uuid string) map[string]string) (*domain.Notebook, error)
	// Load returns notebook uuid, its facts in its .meta. A notebook whose body will not parse is an
	// error other than domain.ErrNotNotebook, so a broken file never reads as a missing one.
	Load(uuid string) (*domain.Notebook, error)
	// Save writes nb's pages as its content file and its .meta, bumping the version and writing a
	// snapshot where the notebook's category keeps history (domain.DigitalInk keeps none). The .meta
	// written is the notebook's .meta as stored now, migrated, with the facts nb set
	// (domain.Notebook.SetFacts, as domain.NotebookMeta.Laid lays them: a changed title takes the name
	// back for the tablet) and the counts of its pages laid over it: what a .meta verb wrote after nb
	// was loaded is kept, and nb's own .meta gives only the version it was loaded at. It returns the
	// new notebook; nb is stale. store.ErrStaleStorable is surfaced.
	Save(nb *domain.Notebook) (*domain.Notebook, error)
	// Update applies edit to notebook uuid as it is stored now, migrated, and writes what edit
	// changed. Update, Save, the .meta verbs and MigrateStored run one at a time and each starts from
	// what is stored, so no caller loses what another wrote.
	//
	// edit may change the notebook's pages and set its facts (domain.Notebook.SetFacts). An edit that
	// changes neither writes nothing, moves no version and tells nobody. Otherwise the content file is
	// written, with the .meta, bumping the version, when the pages it encodes differ from the file
	// stored, as they do for a notebook still stored with its facts beside its pages; and the .meta
	// alone is written, moving no version, when they do not.
	//
	// edit must be pure: it reads and writes the notebook it is given, calls no service and takes no
	// lock. Whatever it needs, a page's key included, is worked out before the call.
	Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error)
	// Describe keeps d as the description of notebook uuid as its tablet's log stood at seq, in its
	// .meta alone, keeping its name when who names it is Kept (domain.NamedBy.Kept: a person or its
	// tablet). It returns the notebook as stored after the write.
	Describe(uuid string, d domain.NoteMetadata, seq uint32) (*domain.Notebook, error)
	// MarkSent records in the .meta of notebook uuid alone that the description of its tablet's log
	// to seq was sent to the tablet. It returns the notebook as stored after the write.
	MarkSent(uuid string, seq uint32) (*domain.Notebook, error)
	// Find returns, keyed by uuid, the .meta of every notebook whose .meta holds each of face's
	// fields with the same value, in any of the categories a notebook can be in and at any folder
	// depth. It reads .meta only and parses no body, so a notebook whose body will not parse is still
	// found.
	Find(face map[string]string) (map[string]domain.NotebookMeta, error)
	// SaveAsset keeps data as a file beside the notebook, replacing any file of the same key. The
	// notebook's version does not move.
	SaveAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error)
	// AppendAsset appends data to a file beside the notebook, creating it when absent, without
	// reading or rewriting what the file already holds. The notebook's version does not move.
	AppendAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error)
	// LoadAsset reads a file the notebook keeps.
	LoadAsset(nb *domain.Notebook, assetKey string) (store.AssetStorable, error)
	// DeleteAsset removes a file the notebook keeps. nb's Assets list is stale afterwards; Load again
	// to read it.
	DeleteAsset(nb *domain.Notebook, assetKey string) error
	// MigrateStored writes once, content file and .meta together, every notebook stored in an older
	// shape — its content file holding its facts beside its pages, or a page holding the state of its
	// transcription in attrs of its own — as domain.NotebookMigrator reads it; a notebook already in
	// the shape it is read in is not touched. It logs each notebook it migrates and each it could not,
	// and goes on to the next; it returns how many it migrated. It tells nobody.
	MigrateStored() int
}

var _ NotebookService = (*notebookService)(nil)

// notebookService is the NotebookService over a store.
type notebookService struct {
	store    store.Store
	format   *block.NotebookCodec
	listener ContainerChangeListener
	events   services.ContainerEvents
	sessions NotebookSessions
	// writes is held while Save, Update, editMeta, MigrateStored or a write built
	// on them reads a notebook's stored files and writes them.
	writes sync.Mutex
}

// NewNotebookService prepares domain.DigitalInk and builds the service over st, its content files
// read and written by format.
func NewNotebookService(st store.Store, format *block.NotebookCodec) (NotebookService, error) {
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		return nil, err
	}
	return &notebookService{store: st, format: format, events: services.SilentEvents{}, sessions: noSessions{}}, nil
}

func (s *notebookService) SetSessions(sessions NotebookSessions) {
	if sessions == nil {
		sessions = noSessions{}
	}
	s.sessions = sessions
}

func (s *notebookService) SetEvents(events services.ContainerEvents) {
	if events == nil {
		events = services.SilentEvents{}
	}
	s.events = events
}

func (s *notebookService) SetChangeListener(l ContainerChangeListener) {
	s.listener = l
}

func (s *notebookService) New(kind domain.ContainerKind) (domain.Container, error) {
	return nil, fmt.Errorf("%w: a notebook is made on the tablet it is written in", services.ErrNotMadeHere)
}

func (s *notebookService) Create(facts func(uuid string) map[string]string) (*domain.Notebook, error) {
	id := ident.New()
	body, err := s.format.Encode(nil)
	if err != nil {
		return nil, fmt.Errorf("notebook: create: %w", err)
	}
	meta := map[string]string{}
	maps.Copy(meta, facts(id))
	maps.Copy(meta, domain.NewNotebook(nil, nil, nil).PageCounts())
	meta["uuid"] = id
	ms, err := s.store.CreateTyped(domain.DigitalInk, id, store.TypeNotebook, meta, body)
	if err != nil {
		return nil, fmt.Errorf("notebook: create: %w", err)
	}
	nb, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	s.events.ContainerUpdated(id, domain.ChangeMeta, true)
	return nb, nil
}

func (s *notebookService) Load(uuid string) (*domain.Notebook, error) {
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	return s.open(ms)
}

func (s *notebookService) Save(nb *domain.Notebook) (*domain.Notebook, error) {
	saved, wrote, err := s.save(nb)
	if err != nil {
		return nil, err
	}
	s.told(saved, wrote)
	return saved, nil
}

// save is Save without telling anyone, and what it wrote.
func (s *notebookService) save(nb *domain.Notebook) (*domain.Notebook, notebookWrite, error) {
	body, err := s.format.Encode(nb.Entries())
	if err != nil {
		return nil, notebookWrite{}, fmt.Errorf("notebook %s: save: %w", nb.UUID(), err)
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	ms := nb.Storable()
	meta := nb.NotebookMeta()
	var storedMeta map[string]string
	if stored, err := s.stored(nb.UUID()); err == nil {
		storedMeta = maps.Clone(stored.Meta())
		meta = maps.Clone(stored.Meta())
		if current, err := s.open(stored); err == nil {
			meta = current.NotebookMeta()
		}
		meta["version"] = ms.Meta()["version"]
	}
	meta = domain.NotebookMeta(meta).Laid(nb.FactsSet())
	maps.Copy(meta, nb.PageCounts())
	ms.SetMeta(meta)
	ms.SetBody(body)
	return s.written(ms, nb.UUID(), storedMeta)
}

// notebookWrite is what a write of a notebook wrote: its content file (with its
// .meta), and its .meta changed beyond the store's own stamps.
type notebookWrite struct {
	content, meta bool
}

// told tells the events of what was written of nb.
func (s *notebookService) told(nb *domain.Notebook, wrote notebookWrite) {
	if wrote.content {
		s.events.ContainerUpdated(nb.UUID(), domain.ChangeState, false)
	}
	if wrote.meta {
		s.events.ContainerUpdated(nb.UUID(), domain.ChangeMeta, false)
	}
	if wrote.content || wrote.meta {
		s.tell(nb.UUID())
	}
}

// written writes ms, content file and .meta, bumping its version, and says what
// it wrote against storedMeta, the .meta stored before. The caller holds writes.
func (s *notebookService) written(ms store.MetaStorable, uuid string, storedMeta map[string]string) (*domain.Notebook, notebookWrite, error) {
	was := domain.NewDocumentMeta(ms.Meta(), nil).Version()
	saved, err := s.write(ms, uuid)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	wrote := notebookWrite{content: saved.Version() != was}
	wrote.meta = wrote.content && s.metaChanged(storedMeta, saved.Storable().Meta())
	return saved, wrote, nil
}

// metaChanged reports whether after differs from before beyond the keys the
// store stamps on a content write.
func (s *notebookService) metaChanged(before, after map[string]string) bool {
	stamped := func(k string) bool { return k == "version" || k == "modified" || k == store.MetaKeyContentHash }
	for k, v := range after {
		if !stamped(k) && before[k] != v {
			return true
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok && !stamped(k) {
			return true
		}
	}
	return false
}

func (s *notebookService) Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error) {
	updated, wrote, err := s.update(uuid, edit)
	if err != nil {
		return nil, err
	}
	s.told(updated, wrote)
	return updated, nil
}

// update is Update without telling anyone, and what it wrote: nothing when edit
// changed nothing.
func (s *notebookService) update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, notebookWrite, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	storedMeta, storedBody := maps.Clone(ms.Meta()), ms.Body()
	current, err := s.open(ms)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	before, err := s.format.Encode(current.Entries())
	if err != nil {
		return nil, notebookWrite{}, fmt.Errorf("notebook %s: update: %w", uuid, err)
	}
	was := current.NotebookMeta()
	edit(current)
	body, err := s.format.Encode(current.Entries())
	if err != nil {
		return nil, notebookWrite{}, fmt.Errorf("notebook %s: update: %w", uuid, err)
	}
	meta := current.NotebookMeta()
	if string(body) == string(before) && maps.Equal(meta, was) {
		return current, notebookWrite{}, nil
	}
	if string(body) != string(storedBody) {
		maps.Copy(meta, current.PageCounts())
		ms.SetMeta(meta)
		ms.SetBody(body)
		return s.written(ms, uuid, storedMeta)
	}
	if maps.Equal(meta, storedMeta) {
		return current, notebookWrite{}, nil
	}
	ms.SetMeta(meta)
	written, err := s.writeMeta(ms, uuid)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	return written, notebookWrite{meta: true}, nil
}

// write saves ms, bumping its version, and opens what was saved. The caller
// holds writes.
func (s *notebookService) write(ms store.MetaStorable, uuid string) (*domain.Notebook, error) {
	saved, err := s.store.Save(ms)
	if err != nil {
		return nil, fmt.Errorf("notebook %s: save: %w", uuid, err)
	}
	savedMS, ok := saved.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("notebook %s: save: not MetaStorable", uuid)
	}
	return s.open(savedMS)
}

// writeMeta saves ms's .meta alone, moving no version, and opens the notebook as
// stored after the write. The caller holds writes.
func (s *notebookService) writeMeta(ms store.MetaStorable, uuid string) (*domain.Notebook, error) {
	if _, err := s.store.SaveMeta(ms); err != nil {
		return nil, fmt.Errorf("notebook %s: save meta: %w", uuid, err)
	}
	reloaded, err := s.store.Load(ms.Category(), uuid)
	if err != nil {
		return nil, fmt.Errorf("notebook %s: save meta: %w", uuid, err)
	}
	reloadedMS, ok := reloaded.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	return s.open(reloadedMS)
}

// editMeta applies edit to the .meta of notebook uuid as it is stored now,
// migrated, and writes the .meta alone: the content file is not encoded, the
// version does not move and no snapshot is written. Save, Update and editMeta run
// one at a time and each starts from the stored .meta, so none loses what
// another wrote. edit must not set the keys the store writes or the notebook's
// facts. Every .meta verb is built on it. It returns the notebook as stored
// after the write; a uuid naming no notebook is domain.ErrNotNotebook. The
// listener hears it as it hears a Save.
func (s *notebookService) editMeta(uuid string, edit func(domain.DocumentMeta)) (*domain.Notebook, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	current, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	meta := current.NotebookMeta()
	edit(domain.NewDocumentMeta(meta, func(map[string]string) {}))
	ms.SetMeta(meta)
	saved, err := s.writeMeta(ms, uuid)
	if err != nil {
		return nil, err
	}
	s.told(saved, notebookWrite{meta: true})
	return saved, nil
}

func (s *notebookService) Describe(uuid string, d domain.NoteMetadata, seq uint32) (*domain.Notebook, error) {
	return s.editMeta(uuid, func(m domain.DocumentMeta) {
		d.WriteTo(m, domain.NotebookMeta(m.All()).NamedBy().Kept(), uint64(seq))
	})
}

func (s *notebookService) Rename(uuid, name string) (domain.Container, error) {
	name = strings.TrimSpace(name)
	if len(name) > MaxNotebookNameBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrNotebookNameTooLong, len(name))
	}
	nb, err := s.Load(uuid)
	if err != nil {
		return nil, err
	}
	if !nb.Renamable() {
		return nil, fmt.Errorf("%w: %s", ErrNotebookNamedByTablet, uuid)
	}
	renamed, err := s.sessions.Rename(uuid, func() (*domain.Notebook, error) {
		return s.editMeta(uuid, func(m domain.DocumentMeta) {
			m.SetDisplayName(name)
			all := m.All()
			delete(all, domain.MetaKeySentSeq)
			if name != "" {
				all[domain.MetaKeyNamedBy] = string(domain.NamedByHand)
				return
			}
			delete(all, domain.MetaKeyNamedBy)
			delete(all, domain.MetaKeyDescribed)
		})
	})
	if err != nil {
		return nil, err
	}
	return renamed, nil
}

func (s *notebookService) MarkSent(uuid string, seq uint32) (*domain.Notebook, error) {
	return s.editMeta(uuid, func(m domain.DocumentMeta) {
		m.All()[domain.MetaKeySentSeq] = strconv.FormatUint(uint64(seq), 10)
	})
}

func (s *notebookService) Find(face map[string]string) (map[string]domain.NotebookMeta, error) {
	listed, err := s.store.ListFrom(domain.NotebookCategories, "")
	if err != nil {
		return nil, fmt.Errorf("notebook: find: %w", err)
	}
	found := map[string]domain.NotebookMeta{}
	for _, ms := range s.listed(listed) {
		if s.shows(ms.Meta(), face) {
			found[ms.Key()] = maps.Clone(ms.Meta())
		}
	}
	return found, nil
}

// shows reports whether meta holds every field of face with the same value.
func (s *notebookService) shows(meta, face map[string]string) bool {
	for k, v := range face {
		if got, ok := meta[k]; !ok || got != v {
			return false
		}
	}
	return true
}

func (s *notebookService) Delete(uuid string) error {
	return s.sessions.Delete(uuid, func() error { return s.remove(uuid) })
}

// remove removes notebook uuid, its history and its assets, apart from every write, and tells it.
func (s *notebookService) remove(uuid string) error {
	s.writes.Lock()
	ms, err := s.stored(uuid)
	if err == nil {
		err = s.store.Delete(ms)
	}
	s.writes.Unlock()
	if err != nil {
		return err
	}
	s.events.ContainerDeleted(uuid, domain.NotebookKind)
	return nil
}

func (s *notebookService) SaveAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Save(nb.Storable(), assetKey, data)
}

func (s *notebookService) AppendAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Append(nb.Storable(), assetKey, data)
}

func (s *notebookService) LoadAsset(nb *domain.Notebook, assetKey string) (store.AssetStorable, error) {
	return s.store.LoadAsset(nb.Storable().Category(), nb.UUID(), assetKey)
}

func (s *notebookService) DeleteAsset(nb *domain.Notebook, assetKey string) error {
	return s.store.DeleteAsset(nb.Storable().Category(), nb.UUID(), assetKey)
}

// stored is the storable of notebook uuid as the store holds it now; a uuid
// naming no notebook is domain.ErrNotNotebook, saying what uuid names instead
// when it names a storable of another type.
func (s *notebookService) stored(uuid string) (store.MetaStorable, error) {
	storable, err := s.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotNotebook, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	if !s.owns(ms) {
		return nil, fmt.Errorf("%w: %s is a %s", domain.ErrNotNotebook, uuid, ms.Type())
	}
	return ms, nil
}

// owns reports whether ms is a notebook: a store.TypeNotebook storable.
func (s *notebookService) owns(ms store.MetaStorable) bool {
	return ms.Type() == store.TypeNotebook
}

// tell tells the listener that notebook uuid changed.
func (s *notebookService) tell(uuid string) {
	if s.listener == nil {
		return
	}
	if err := s.listener.Refresh(uuid); err != nil {
		logger.Warn("notebook: listener could not reload", "uuid", uuid, "err", err)
	}
}

func (s *notebookService) MigrateStored() int {
	listed, err := s.store.ListFrom(domain.NotebookCategories, "")
	if err != nil {
		logger.Error("notebook: listing notebooks to migrate", "err", err.Error())
		return 0
	}
	migrated := 0
	for _, ms := range s.listed(listed) {
		done, err := s.migrateStored(ms.Key())
		if err != nil {
			logger.Error("notebook: could not migrate a notebook", "uuid", ms.Key(), "err", err.Error())
			continue
		}
		if done {
			logger.Info("notebook: migrated to the shape it is read in", "uuid", ms.Key())
			migrated++
		}
	}
	return migrated
}

// migrateStored writes notebook uuid, its .meta and then its content file, when
// it is stored in an older shape; done is false, and nothing is written, when it
// is not. The .meta is written first and alone: an older content file is the
// only place some of its facts are held, so it is rewritten only once they are
// in the .meta, and a run cut short between the two is migrated again to the
// same result.
func (s *notebookService) migrateStored(uuid string) (done bool, err error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return false, err
	}
	nb, older, err := s.opened(ms)
	if err != nil || !older {
		return false, err
	}
	body, err := s.format.Encode(nb.Entries())
	if err != nil {
		return false, err
	}
	meta := nb.NotebookMeta()
	maps.Copy(meta, nb.PageCounts())
	ms.SetMeta(meta)
	if _, err := s.store.SaveMeta(ms); err != nil {
		return false, fmt.Errorf("notebook %s: migrate its .meta: %w", uuid, err)
	}
	ms.SetBody(body)
	_, err = s.write(ms, uuid)
	return err == nil, err
}

// listed is every notebook storable in listed, at any folder depth.
func (s *notebookService) listed(listed []store.Storable) []store.MetaStorable {
	var out []store.MetaStorable
	for len(listed) > 0 {
		item := listed[0]
		listed = listed[1:]
		if folder, ok := item.(store.FolderStorable); ok {
			listed = append(listed, folder.Owns()...)
			continue
		}
		if ms, ok := item.(store.MetaStorable); ok && s.owns(ms) {
			out = append(out, ms)
		}
	}
	return out
}

func (s *notebookService) OpenStored(ms store.MetaStorable) (domain.Container, error) {
	nb, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	return nb, nil
}

// open reads the pages out of a notebook storable's body and pairs them with
// it, read as domain.NotebookMigrator migrates it: its .meta with the facts its
// body holds beside them, and its pages.
func (s *notebookService) open(ms store.MetaStorable) (*domain.Notebook, error) {
	nb, _, err := s.opened(ms)
	return nb, err
}

// opened is open, and whether the notebook read differs from the one stored:
// its body held its facts beside its pages, or a page was migrated.
func (s *notebookService) opened(ms store.MetaStorable) (*domain.Notebook, bool, error) {
	pages, legacy, err := s.format.Decode(ms.Body())
	if err != nil {
		return nil, false, fmt.Errorf("notebook %s: parse body: %w", ms.Key(), err)
	}
	migrator := domain.NotebookMigrator{}
	meta, _ := migrator.Migrate(legacy, ms.Meta(), ms.Key())
	pages, migrated := migrator.Pages(pages)
	return domain.NewNotebook(ms, meta, pages), legacy != nil || migrated, nil
}
