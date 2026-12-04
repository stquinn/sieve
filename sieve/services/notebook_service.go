package services

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/store"
)

// NotebookFormat is what a notebook needs of the format its content file is
// written in. block.NotebookCodec implements it.
type NotebookFormat interface {
	// Encode writes a notebook's own facts and its page entries, in order, as its
	// content file. A fact named kind and a page that is not of
	// domain.PageKind are refused.
	Encode(facts map[string]interface{}, pages []domain.SieveBlock) ([]byte, error)

	// Decode reads a notebook's content file into its own facts and its page
	// entries, in order. A body that will not parse, or that names another kind
	// than domain.NotebookKind, is refused.
	Decode(body []byte) (facts map[string]interface{}, pages []domain.SieveBlock, err error)
}

// ContainerChangeListener is told that a container changed behind whoever holds
// it open, so that an open session adopts what the container's owner now holds.
// editor.EditorService implements it.
type ContainerChangeListener interface {
	Refresh(uuid string) error
}

// NotebookService owns every notebook: every store.TypeBlock storable whose
// .meta kind is domain.NotebookKind. It is to a domain.Notebook what ChatService
// is to a domain.Chat, and the one writer of a notebook's files. A notebook is
// born in domain.DigitalInk and may be moved to any of the categories Find
// looks in. Each save lays the notebook's face (domain.Notebook.Face) over its
// .meta, so a listing reads it without its content file.
type NotebookService struct {
	store    store.Store
	format   NotebookFormat
	listener ContainerChangeListener
	// writes is held while Save, Update, SaveMeta or a write built on it reads a
	// notebook's stored .meta and writes it.
	writes sync.Mutex
}

// notebookCategories are the categories Find looks in: the one a notebook is
// born in, domain.Blocks, where one was born before it, and every one a
// notebook can be moved to.
var notebookCategories = []store.Category{domain.Blocks, domain.DigitalInk, domain.LibraryCategory, domain.WorkingCopy}

// NewNotebookService prepares domain.DigitalInk and builds the service.
func NewNotebookService(st store.Store, format NotebookFormat) (*NotebookService, error) {
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		return nil, err
	}
	return &NotebookService{store: st, format: format}, nil
}

// SetChangeListener registers who hears each successful Save, each Update that
// writes and each SaveMeta. It must be called before the service is shared: the
// field is read without a lock.
func (s *NotebookService) SetChangeListener(l ContainerChangeListener) {
	s.listener = l
}

// Create makes a new notebook with no pages, in domain.DigitalInk. Its uuid is
// minted here and handed to facts, which returns the notebook's own facts; the
// facts' id is pinned to the uuid. Its .meta holds its uuid, its kind and its
// face.
func (s *NotebookService) Create(facts func(uuid string) map[string]interface{}) (*domain.Notebook, error) {
	id := ident.New()
	own := maps.Clone(facts(id))
	if own == nil {
		own = map[string]interface{}{}
	}
	own["id"] = id
	draft := domain.NewNotebook(nil, own, nil)
	body, err := s.format.Encode(draft.Facts(), nil)
	if err != nil {
		return nil, fmt.Errorf("notebook: create: %w", err)
	}
	meta := map[string]string{"uuid": id, store.MetaKeyKind: domain.NotebookKind}
	maps.Copy(meta, draft.Face())
	ms, err := s.store.CreateTyped(domain.DigitalInk, id, store.TypeBlock, meta, body)
	if err != nil {
		return nil, fmt.Errorf("notebook: create: %w", err)
	}
	return s.open(ms)
}

// Load returns the notebook named by uuid. A uuid naming no notebook is
// domain.ErrNotNotebook; a notebook whose body will not parse is a different
// error, so a broken file never reads as a missing one.
func (s *NotebookService) Load(uuid string) (*domain.Notebook, error) {
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	return s.open(ms)
}

// Save writes nb's facts and pages and its face, bumping the version and
// writing a snapshot where the notebook's category keeps history (domain.DigitalInk
// keeps none). The .meta written is the
// notebook's .meta as stored now with the face laid over it: every key the face
// does not hold is the store's, so what a SaveMeta wrote after nb was loaded is
// kept, and nb's own .meta gives only the version it was loaded at. It returns
// the new notebook; nb is stale. store.ErrStaleStorable is surfaced. The
// listener hears it.
func (s *NotebookService) Save(nb *domain.Notebook) (*domain.Notebook, error) {
	saved, err := s.save(nb)
	if err != nil {
		return nil, err
	}
	s.tell(saved.UUID())
	return saved, nil
}

// save is Save without telling the listener.
func (s *NotebookService) save(nb *domain.Notebook) (*domain.Notebook, error) {
	body, err := s.format.Encode(nb.Facts(), nb.Entries())
	if err != nil {
		return nil, fmt.Errorf("notebook %s: save: %w", nb.UUID(), err)
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	ms := nb.Storable()
	meta := maps.Clone(ms.Meta())
	if stored, err := s.stored(nb.UUID()); err == nil {
		meta = maps.Clone(stored.Meta())
		meta["version"] = ms.Meta()["version"]
	}
	maps.Copy(meta, nb.Face())
	ms.SetMeta(meta)
	ms.SetBody(body)
	return s.write(ms, nb.UUID())
}

// Update applies edit to notebook uuid as it is stored now and saves it.
// Update, Save and SaveMeta run one at a time and each starts from what is
// stored, so no caller loses what another wrote. An edit that changes no byte
// of the content file writes nothing, moves no version and tells nobody;
// otherwise the listener hears it as it hears a Save.
//
// edit must be pure: it reads and writes the notebook it is given, calls no
// service and takes no lock. Whatever it needs, a page's key included, is worked
// out before the call.
func (s *NotebookService) Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error) {
	updated, changed, err := s.update(uuid, edit)
	if err != nil || !changed {
		return updated, err
	}
	s.tell(uuid)
	return updated, nil
}

// update is Update without telling the listener; changed is false when edit
// left the content file as stored and nothing was written.
func (s *NotebookService) update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, bool, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, false, err
	}
	current, err := s.open(ms)
	if err != nil {
		return nil, false, err
	}
	before, err := s.format.Encode(current.Facts(), current.Entries())
	if err != nil {
		return nil, false, fmt.Errorf("notebook %s: update: %w", uuid, err)
	}
	edit(current)
	body, err := s.format.Encode(current.Facts(), current.Entries())
	if err != nil {
		return nil, false, fmt.Errorf("notebook %s: update: %w", uuid, err)
	}
	if string(body) == string(before) {
		return current, false, nil
	}
	meta := maps.Clone(ms.Meta())
	maps.Copy(meta, current.Face())
	ms.SetMeta(meta)
	ms.SetBody(body)
	written, err := s.write(ms, uuid)
	return written, err == nil, err
}

// write saves ms, bumping its version, and opens what was saved. The caller
// holds writes.
func (s *NotebookService) write(ms store.MetaStorable, uuid string) (*domain.Notebook, error) {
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

// SaveMeta applies edit to the .meta of notebook uuid as it is stored now and
// writes the .meta alone: the content file is not encoded, the version does not
// move and no snapshot is written. Save and SaveMeta run one at a time and each
// starts from the stored .meta, so neither loses what the other wrote. edit must
// not set the keys the store writes or the notebook's face. It returns the
// notebook as stored after the write; a uuid naming no notebook is
// domain.ErrNotNotebook. The listener hears it as it hears a Save.
func (s *NotebookService) SaveMeta(uuid string, edit func(domain.DocumentMeta)) (*domain.Notebook, error) {
	saved, err := s.saveMeta(uuid, edit)
	if err != nil {
		return nil, err
	}
	s.tell(uuid)
	return saved, nil
}

// saveMeta is SaveMeta without telling the listener.
func (s *NotebookService) saveMeta(uuid string, edit func(domain.DocumentMeta)) (*domain.Notebook, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	meta := maps.Clone(ms.Meta())
	edit(domain.NewDocumentMeta(meta, func(map[string]string) {}))
	ms.SetMeta(meta)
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

// Describe keeps d as the description of notebook uuid as its tablet's log stood
// at seq, in its .meta alone, as SaveMeta writes, keeping its name when who
// names it is Kept (domain.NamedBy.Kept). It returns the notebook as stored after
// the write.
func (s *NotebookService) Describe(uuid string, d domain.NoteMetadata, seq uint32) (*domain.Notebook, error) {
	return s.SaveMeta(uuid, func(m domain.DocumentMeta) {
		d.WriteTo(m, domain.NotebookMeta(m.All()).NamedBy().Kept(), uint64(seq))
	})
}

// Rename gives notebook uuid name, trimmed, by hand, in its .meta alone, as SaveMeta
// writes: a description then keeps it, and it is sent to the tablet again. A
// blank name hands naming back: the notebook is called by its tablet's title and
// holds a description of no seq, so it is described when next due, and what is
// next described is sent. It returns the notebook as stored after the write.
func (s *NotebookService) Rename(uuid, name string) (*domain.Notebook, error) {
	name = strings.TrimSpace(name)
	return s.SaveMeta(uuid, func(m domain.DocumentMeta) {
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
}

// MarkSent records in the .meta of notebook uuid alone, as SaveMeta writes, that
// the description of its tablet's log to seq was sent to the tablet. It returns
// the notebook as stored after the write.
func (s *NotebookService) MarkSent(uuid string, seq uint32) (*domain.Notebook, error) {
	return s.SaveMeta(uuid, func(m domain.DocumentMeta) {
		m.All()[domain.MetaKeySentSeq] = strconv.FormatUint(uint64(seq), 10)
	})
}

// Find returns, keyed by uuid, the .meta of every notebook whose .meta holds
// each of face's fields with the same value, in any of the categories a notebook
// can be in and at any folder depth. It reads .meta only and parses no body, so
// a notebook whose body will not parse is still found.
func (s *NotebookService) Find(face map[string]string) (map[string]domain.NotebookMeta, error) {
	listed, err := s.store.ListFrom(notebookCategories, "")
	if err != nil {
		return nil, fmt.Errorf("notebook: find: %w", err)
	}
	found := map[string]domain.NotebookMeta{}
	for len(listed) > 0 {
		item := listed[0]
		listed = listed[1:]
		if folder, ok := item.(store.FolderStorable); ok {
			listed = append(listed, folder.Owns()...)
			continue
		}
		ms, ok := item.(store.MetaStorable)
		if !ok || !s.owns(ms) || !s.shows(ms.Meta(), face) {
			continue
		}
		found[ms.Key()] = maps.Clone(ms.Meta())
	}
	return found, nil
}

// shows reports whether meta holds every field of face with the same value.
func (s *NotebookService) shows(meta, face map[string]string) bool {
	for k, v := range face {
		if got, ok := meta[k]; !ok || got != v {
			return false
		}
	}
	return true
}

// Delete removes the notebook, its history and its assets. It runs apart from
// every write, so a write that started first finishes before the notebook goes
// and one that starts after finds no notebook.
func (s *NotebookService) Delete(nb *domain.Notebook) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	return s.store.Delete(nb.Storable())
}

// SaveAsset keeps data as a file beside the notebook, replacing any file of the
// same key. The notebook's version does not move.
func (s *NotebookService) SaveAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Save(nb.Storable(), assetKey, data)
}

// AppendAsset appends data to a file beside the notebook, creating it when
// absent, without reading or rewriting what the file already holds. The
// notebook's version does not move.
func (s *NotebookService) AppendAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Append(nb.Storable(), assetKey, data)
}

// LoadAsset reads a file the notebook keeps.
func (s *NotebookService) LoadAsset(nb *domain.Notebook, assetKey string) (store.AssetStorable, error) {
	return s.store.LoadAsset(nb.Storable().Category(), nb.UUID(), assetKey)
}

// DeleteAsset removes a file the notebook keeps. nb's Assets list is stale
// afterwards; Load again to read it.
func (s *NotebookService) DeleteAsset(nb *domain.Notebook, assetKey string) error {
	return s.store.DeleteAsset(nb.Storable().Category(), nb.UUID(), assetKey)
}

// stored is the storable of notebook uuid as the store holds it now; a uuid
// naming no notebook is domain.ErrNotNotebook, saying what uuid names instead
// when it names a block storable of another kind.
func (s *NotebookService) stored(uuid string) (store.MetaStorable, error) {
	storable, err := s.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotNotebook, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	if !s.owns(ms) {
		return nil, fmt.Errorf("%w: %s is a %s %s", domain.ErrNotNotebook, uuid, ms.Type(), ms.Meta()[store.MetaKeyKind])
	}
	return ms, nil
}

// owns reports whether ms is a notebook: a block storable whose .meta kind is
// domain.NotebookKind.
func (s *NotebookService) owns(ms store.MetaStorable) bool {
	return ms.Type() == store.TypeBlock && ms.Meta()[store.MetaKeyKind] == domain.NotebookKind
}

// tell tells the listener that notebook uuid changed.
func (s *NotebookService) tell(uuid string) {
	if s.listener == nil {
		return
	}
	if err := s.listener.Refresh(uuid); err != nil {
		logger.Warn("notebook: listener could not reload", "uuid", uuid, "err", err)
	}
}

// open reads the facts and pages out of a notebook storable's body and pairs
// them with it.
func (s *NotebookService) open(ms store.MetaStorable) (*domain.Notebook, error) {
	facts, pages, err := s.format.Decode(ms.Body())
	if err != nil {
		return nil, fmt.Errorf("notebook %s: parse body: %w", ms.Key(), err)
	}
	return domain.NewNotebook(ms, facts, pages), nil
}
