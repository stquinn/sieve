package services

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"sieve/ident"
	"sieve/sieve/domain"
	"sieve/store"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DocumentFormat is what a document needs of the format its body is written in.
// block.DocumentCodec implements it.
type DocumentFormat interface {
	// Deserialize reads a document's body into its blocks, in order. It
	// migrates and writes nothing; a block the body gives no id is given a new
	// one, which the stored file does not hold.
	Deserialize(markdown string) ([]domain.SieveBlock, error)

	// Texts is the searchable text of each of blocks: one per top-level block
	// that bears any, in order, read through each kind's own reading of its
	// text and of the children it holds.
	Texts(blocks []domain.SieveBlock) []domain.BlockText
}

// ErrBlankDocumentName is a document renamed to a blank name.
var ErrBlankDocumentName = errors.New("a document's name cannot be blank")

// ErrBlankFolderName is a folder made with, or renamed to, a blank name.
var ErrBlankFolderName = errors.New("a folder's name cannot be blank")

// PageFolders is what the page may call of DocumentService: the library's
// folders, made, renamed and deleted, and a note moved between them. Each
// folder is named by its id, as List answers it. A folder made, renamed or
// deleted is told as the folders topic gone stale (domain.TopicFolders).
type PageFolders interface {
	// NewFolder makes the folder name at the LibraryCategory's root; one already
	// there is left as it is. A blank name is ErrBlankFolderName.
	NewFolder(name string) error
	// RenameFolder gives folder id the name name; its id stays, and so does
	// everything in it. A blank name is ErrBlankFolderName.
	RenameFolder(id, name string) error
	// FolderContents counts what lives beneath folder id, at every depth: what
	// DeleteFolder would destroy.
	FolderContents(id string) (FolderContents, error)
	// DeleteFolder removes folder id and everything beneath it, sub-folders
	// included, irreversibly. Each container that goes with it is told deleted.
	DeleteFolder(id string) error
	// Move moves note uuid into the folder at the path folder within the
	// LibraryCategory (e.g. "ai-stuff" or "projects/go"), made when it is not
	// there; "" is the LibraryCategory's root. The filename is preserved. It
	// returns the document moved, and is told as the document's move
	// (ContainerEvents.Moved).
	Move(uuid, folder string) (domain.Document, error)
}

// DocumentService owns every store.TypeDocument storable: the buffers of the
// WorkingCopy and the notes of the Library. It is their one writer, and
// tells Go each write (ContainerEvents): a content Save as ContentWritten; a
// .meta write as MetaChanged; a create as Created; a filing and a move as
// Moved; a delete as Deleted. The Library's folders are its too (PageFolders).
//
// A document's .meta is written only by the service's own verbs, each naming
// the document by uuid: each starts from the .meta stored now, so no verb loses
// what another wrote, and a content Save keeps the .meta stored now rather than
// the one its document was loaded with.
type DocumentService struct {
	store  store.Store
	format DocumentFormat
	events ContainerEvents
	// publisher is told of the folders; nil is told nothing.
	publisher domain.EventPublisher
	// writes is held while Save, New, File, Move, Rename or editMeta reads a
	// document's stored .meta and writes it, and while Delete removes one.
	writes sync.Mutex
	// texts holds each document's searchable block texts for Search.
	texts searchTexts
}

// NewDocumentService prepares the Library and the WorkingCopy and builds the
// service; format reads each document's body into its blocks, and its writes
// are published to events; nil publishes none.
func NewDocumentService(st store.Store, format DocumentFormat, events domain.EventPublisher) (*DocumentService, error) {
	if err := st.PrepareCategory(domain.LibraryCategory); err != nil {
		return nil, err
	}
	if err := st.PrepareCategory(domain.WorkingCopy); err != nil {
		return nil, err
	}
	return &DocumentService{store: st, format: format, events: NewContainerEvents(events), publisher: events}, nil
}

func (ds *DocumentService) StoreChanged(change store.Change, c domain.Container) {
	ds.events.StoreChanged(change, c)
}

// OpenStored is open, as the ContainerService contract has it.
func (ds *DocumentService) OpenStored(item store.MetaStorable) (domain.Container, error) {
	return ds.open(item)
}

// open is the wall between documents and every other MetaStorable: anything not
// of type document is domain.ErrNotADocument, in every category, because the
// category alone does not say what a body holds.
func (ds *DocumentService) open(item store.MetaStorable) (domain.Document, error) {
	if item == nil {
		return nil, fmt.Errorf("Nill MetaStoreable not allowed")
	}
	if item.Type() != store.TypeDocument {
		return nil, fmt.Errorf("%w: %s has type %q", domain.ErrNotADocument, item.Key(), item.Type())
	}
	if item.Category().Key == domain.LibraryCategory.Key {
		result := domain.NewNote(item, ds.format.Deserialize)
		return result, nil
	}
	if item.Category().Key == domain.WorkingCopy.Key {
		result := domain.NewBuffer(item, ds.format.Deserialize)
		return result, nil
	}
	return nil, fmt.Errorf("Unsupported MetaStoreable type %s", item.Category().Key)
}

// LoadByUUID retrieves the document uuid names. A uuid the store holds nothing
// under, or nothing with a .meta, is domain.ErrNotContainer; a storable of
// another type is domain.ErrNotADocument.
func (ds *DocumentService) LoadByUUID(uuid string) (domain.Document, error) {
	ms, err := ds.stored(uuid)
	if err != nil {
		return nil, err
	}
	return ds.open(ms)
}

// stored is the storable uuid names as the store holds it now, of any type; a
// uuid the store holds nothing under, or nothing with a .meta, is
// domain.ErrNotContainer.
func (ds *DocumentService) stored(uuid string) (store.MetaStorable, error) {
	storable, err := ds.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotContainer, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s: not MetaStorable", domain.ErrNotContainer, uuid)
	}
	return ms, nil
}

// Save writes n's body. The Store bumps the version and modified timestamp and
// writes a snapshot. The .meta written is the document's .meta as stored now, so
// what a .meta verb wrote after n was loaded is kept, and n's own .meta gives
// only the version it was loaded at, the optimistic lock: store.ErrStaleStorable
// is surfaced. It returns the new document; n is stale. It is told as ContentWritten; a
// save the store finds changes nothing moves no version and is told to nobody.
func (ds *DocumentService) Save(n domain.Document) (domain.Document, error) {
	ds.writes.Lock()
	defer ds.writes.Unlock()
	ms := n.Storable()
	was := domain.NewDocumentMeta(ms.Meta(), ms.SetMeta).Version()
	if stored, err := ds.stored(n.UUID()); err == nil {
		meta := maps.Clone(stored.Meta())
		meta["version"] = ms.Meta()["version"]
		ms.SetMeta(meta)
	}
	saved, err := ds.store.Save(ms)
	if err != nil {
		return nil, fmt.Errorf("document: save: %w", err)
	}
	ms, ok := saved.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("document: save: not MetaStorable")
	}
	doc, err := ds.open(ms)
	if err != nil {
		return nil, err
	}
	if version := doc.Meta().Version(); version != was {
		ds.events.ContentWritten(doc)
	}
	return doc, nil
}

// Delete removes document uuid and its entire version history from the Store.
// It runs apart from every write, so a write that started first finishes before
// the document goes and one that starts after finds no document. A uuid naming
// no document is domain.ErrNotContainer or domain.ErrNotADocument, as LoadByUUID
// says.
func (ds *DocumentService) Delete(uuid string) error {
	ds.writes.Lock()
	doc, err := ds.LoadByUUID(uuid)
	if err == nil {
		err = ds.store.Delete(doc.Storable())
	}
	ds.writes.Unlock()
	if err != nil {
		return err
	}
	ds.texts.Drop(uuid)
	ds.events.Deleted(uuid, doc.Kind())
	return nil
}

// foldersChanged publishes the library's folders gone stale.
func (ns *DocumentService) foldersChanged() {
	if ns.publisher != nil {
		ns.publisher.Publish(domain.Invalidation{Topic: domain.TopicFolders})
	}
}

func (ns *DocumentService) DeleteFolder(id string) error {
	folder, err := ns.store.LoadFolder(domain.LibraryCategory, id)
	if err != nil {
		return err
	}
	// Once the directory is gone nothing is left to enumerate.
	beneath := ns.storedBeneath(folder.Owns())
	if err := ns.store.Delete(folder); err != nil {
		return err
	}
	deleted := make([]string, len(beneath))
	for i, ms := range beneath {
		deleted[i] = ms.Key()
	}
	// The delete named only the folder, so every uuid beneath it would still
	// resolve to a storable whose directory no longer exists. Same list, second
	// use: the uuids collected above are exactly what has to stop resolving.
	ns.store.ForgetUUIDs(deleted)
	ns.texts.Drop(deleted...)
	for _, ms := range beneath {
		ns.events.Deleted(ms.Key(), domain.StoredContainer{Storable: ms}.Kind())
	}
	ns.foldersChanged()
	return nil
}

// storedBeneath collects every MetaStorable at every depth, documents or not:
// this is what a folder delete destroys.
func (ns *DocumentService) storedBeneath(children []store.Storable) []store.MetaStorable {
	var beneath []store.MetaStorable
	for _, child := range children {
		switch child := child.(type) {
		case store.MetaStorable:
			beneath = append(beneath, child)
		case store.FolderStorable:
			beneath = append(beneath, ns.storedBeneath(child.Owns())...)
		}
	}
	return beneath
}

// FolderContents is what a folder delete would destroy: how many documents and
// sub-folders lie beneath it, at every depth.
type FolderContents struct {
	Notes   int `json:"notes"`
	Folders int `json:"folders"`
}

func (ns *DocumentService) FolderContents(id string) (FolderContents, error) {
	folder, err := ns.store.LoadFolder(domain.LibraryCategory, id)
	if err != nil {
		return FolderContents{}, err
	}
	return countBeneath(folder.Owns()), nil
}

// countBeneath walks a folder's children, counting documents and sub-folders at
// every depth.
func countBeneath(children []store.Storable) FolderContents {
	var c FolderContents
	for _, child := range children {
		switch child := child.(type) {
		case store.MetaStorable:
			c.Notes++
		case store.FolderStorable:
			c.Folders++
			beneath := countBeneath(child.Owns())
			c.Notes += beneath.Notes
			c.Folders += beneath.Folders
		}
	}
	return c
}

func (ns *DocumentService) RenameFolder(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrBlankFolderName
	}
	folder, err := ns.store.LoadFolder(domain.LibraryCategory, id)
	if err != nil {
		return err
	}
	if _, err := ns.store.Rename(folder, name); err != nil {
		return err
	}
	ns.foldersChanged()
	return nil
}

// SetUserIntent writes intent as the user_intent of document uuid, in its .meta
// alone; it is the only writer of that field, which only a person's explicit act
// sets. The zero intent clears the field. It returns the document as stored
// after the write.
func (ds *DocumentService) SetUserIntent(uuid string, intent domain.UserIntent) (domain.Document, error) {
	return ds.editMeta(uuid, func(m domain.DocumentMeta) {
		if intent == "" {
			delete(m.All(), "user_intent")
			return
		}
		m.All()["user_intent"] = string(intent)
	})
}

// editMeta applies edit to the .meta of document uuid as it is stored now and
// writes the .meta alone: the version does not move and no snapshot is written.
// Every .meta verb is built on it. It returns the document as stored after the
// write; uuid naming no document is the error LoadByUUID gives. It is told as
// MetaChanged.
func (ds *DocumentService) editMeta(uuid string, edit func(domain.DocumentMeta)) (domain.Document, error) {
	ds.writes.Lock()
	defer ds.writes.Unlock()
	doc, err := ds.writeMeta(uuid, edit)
	if err != nil {
		return nil, err
	}
	ds.events.MetaChanged(doc)
	return doc, nil
}

// writeMeta is editMeta without the lock and without telling anyone. The caller
// holds writes. edit is applied to a copy of the stored .meta and must not set
// the keys the store writes. It answers the document as stored after the write.
func (ds *DocumentService) writeMeta(uuid string, edit func(domain.DocumentMeta)) (domain.Document, error) {
	doc, err := ds.LoadByUUID(uuid)
	if err != nil {
		return nil, err
	}
	ms := doc.Storable()
	meta := maps.Clone(ms.Meta())
	edit(domain.NewDocumentMeta(meta, func(map[string]string) {}))
	ms.SetMeta(meta)
	saved, err := ds.store.SaveMeta(ms)
	if err != nil {
		return nil, fmt.Errorf("document %s: save meta: %w", uuid, err)
	}
	return ds.open(saved)
}

// AttachAsset attaches an asset Storable to the note and saves it.
func (ds *DocumentService) AttachAsset(n domain.Document, a store.AssetStorable) error {
	n.Storable().AttachAsset(a)
	_, err := ds.Save(n)
	return err
}

// IncrementFocusCount counts one more focus on document uuid, in its .meta
// alone. It returns the document as stored after the write.
func (ds *DocumentService) IncrementFocusCount(uuid string) (domain.Document, error) {
	return ds.editMeta(uuid, func(m domain.DocumentMeta) {
		m.SetFocusCount(m.FocusCount() + 1)
	})
}

// UpdateAiMetadata records rec, the AI's filing recommendation for document
// uuid made by the CLI named cli, in its .meta alone: the evaluation as
// complete, the run, the keep verdict, and each of rec's title, filename,
// folder, summary, tags, justification and density signals that rec gives. It
// never writes user_intent. It returns the document as stored after the write.
func (ds *DocumentService) UpdateAiMetadata(uuid string, rec *domain.FilingRecommendation, cli string) (domain.Document, error) {
	return ds.editMeta(uuid, func(meta domain.DocumentMeta) {
		meta.SetAiEval("complete")
		meta.RecordAiRun(cli, time.Now())
		keep := rec.Keep
		meta.SetAiKeep(&keep)
		if rec.Title != "" {
			meta.SetDisplayName(rec.Title)
		}
		if rec.Filename != "" {
			fn := rec.Filename
			meta.SetFilename(&fn)
		}
		if rec.Folder != "" {
			folder := rec.Folder
			meta.SetAiFolderSuggestion(&folder)
		}
		if rec.Summary != "" {
			s2 := rec.Summary
			meta.SetSummary(&s2)
		}
		if len(rec.Tags) > 0 {
			meta.SetTags(rec.Tags)
		}
		if rec.AiJustification != "" {
			j := rec.AiJustification
			meta.SetAiJustification(&j)
		}
		if len(rec.DensitySignals) > 0 {
			meta.SetDensitySignals(rec.DensitySignals)
		}
	})
}

// RetrieveVersion fetches a historical snapshot of n identified by ref.
func (ds *DocumentService) RetrieveVersion(n domain.Document, ref store.VersionRef) (store.VersionedStorable, error) {
	return ds.store.RetrieveVersion(n.Storable(), ref)
}

// ReplaceVersion replaces the current version of a document with a historical snapshot.
func (ds *DocumentService) ReplaceWithVersion(doc domain.Document, ref store.VersionRef) (domain.Document, error) {
	version, err := ds.store.RetrieveVersion(doc.Storable(), ref)
	if err != nil {
		return nil, err
	}
	doc.SetBody(version.Body)
	newDoc, err := ds.Save(doc)
	if err != nil {
		return nil, err
	}
	return newDoc, nil
}

// Rename gives document uuid name, trimmed, as its display name, in its .meta. A
// note's directory is also renamed to the name's kebab form; a buffer's is not.
// A blank name is refused. It returns the document as stored after the write,
// and is told as MetaChanged.
func (ds *DocumentService) Rename(uuid, name string) (domain.Container, error) {
	if name = strings.TrimSpace(name); name == "" {
		return nil, fmt.Errorf("%w: %s", ErrBlankDocumentName, uuid)
	}
	ds.writes.Lock()
	defer ds.writes.Unlock()
	doc, err := ds.LoadByUUID(uuid)
	if err != nil {
		return nil, err
	}
	if doc.Kind() == domain.KindNote {
		if _, err := ds.store.Rename(doc.Storable(), domain.ToKebab(name)); err != nil {
			return nil, fmt.Errorf("document: rename to %q: %w", name, err)
		}
	}
	renamed, err := ds.writeMeta(uuid, func(m domain.DocumentMeta) { m.SetDisplayName(name) })
	if err != nil {
		return nil, err
	}
	ds.events.MetaChanged(renamed)
	return renamed, nil
}

// New creates a new empty buffer (domain.KindBuffer) in the WorkingCopy category
// with an "Untitled N" display name. The Store generates a timestamped key and
// stamps uuid, version, created, and modified. It is told as Created.
// A note is a buffer filed (File), and any other kind is not a document: either
// is ErrNotMadeHere.
func (ds *DocumentService) New(kind domain.ContainerKind) (domain.Container, error) {
	switch kind {
	case domain.KindBuffer:
	case domain.KindNote:
		return nil, fmt.Errorf("%w: a note is a buffer filed in the library", ErrNotMadeHere)
	default:
		return nil, fmt.Errorf("%w: %q is not a document", ErrNotMadeHere, kind)
	}
	ds.writes.Lock()
	defer ds.writes.Unlock()
	n := ds.nextUntitledNumber()
	body := ds.defaultMetaBody(n)

	s, err := ds.store.CreateMetaText(domain.WorkingCopy, "", []byte(body))
	if err != nil {
		return nil, fmt.Errorf("document: new: %w", err)
	}
	buffer := domain.NewBuffer(s, ds.format.Deserialize)
	ds.events.Created(buffer)
	return buffer, nil
}

func (ds *DocumentService) NewFolder(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrBlankFolderName
	}
	if _, err := ds.store.CreateOrLoadFolder(domain.LibraryCategory, name); err != nil {
		return fmt.Errorf("document: couldnt create folder: %w", err)
	}
	ds.foldersChanged()
	return nil
}

// File files document uuid: its .meta is marked filed, and a buffer becomes a
// note in the Library; either way it is placed in the folder and under the name
// its stored .meta derives. It is told as updated.
func (ds *DocumentService) File(uuid string) (domain.Document, error) {
	ds.writes.Lock()
	defer ds.writes.Unlock()
	b, err := ds.writeMeta(uuid, func(m domain.DocumentMeta) { m.All()["status"] = "filed" })
	if err != nil {
		return nil, fmt.Errorf("document: file: %w", err)
	}
	folderName := deriveFolderFromMeta(b.Meta())
	kebab := deriveKebabNameFromMeta(b.Meta(), b.Body())
	var moved store.Storable
	// If Buffer - Move to LibraryCategory category (FileStore migrates version history automatically).
	if b.Kind() == domain.KindBuffer {
		moved, err = ds.store.Move(b.Storable(), domain.LibraryCategory)
		if err != nil {
			return nil, fmt.Errorf("document: file: move to LibraryCategory: %w", err)
		}
	} else {
		//if its was already a Note - its already moved
		moved = b.Storable()
	}

	folder, err := ds.store.CreateOrLoadFolder(moved.Category(), folderName)
	if err != nil {
		return nil, fmt.Errorf("document: file: Couldnt Create Folder")
	}
	reparented := moved
	//move to folder if specified
	if folderName != "" {
		reparented, err = ds.store.Reparent(moved, folder)
		if err != nil {
			return nil, fmt.Errorf("document: file: rename to %q: %w", kebab, err)
		}
	}
	//rename
	renamed, err := ds.store.Rename(reparented, kebab)
	if err != nil {
		return nil, fmt.Errorf("document: file: rename to %q: %w", kebab, err)
	}

	ms, ok := renamed.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("buffer: file: moved storable is not MetaStorable")
	}
	filed := domain.NewNote(ms, ds.format.Deserialize)
	ds.events.Moved(filed)
	return filed, nil
}

// List returns the LibraryCategory tree as a []NoteEntry (the same projection used
// by the sidebar). Backed by the Store — no direct filesystem access.
func (ds *DocumentService) List() ([]NoteEntry, error) {
	storables, err := ds.store.List(domain.LibraryCategory, "")
	if err != nil {
		return nil, err
	}
	return buildNoteTree(storables), nil
}

// Buffers is every buffer the working copy holds, oldest created first; a tie
// on the created time, which the store keeps to the second, falls to the
// lesser uuid, minted earlier. A buffer with no created time is last, after
// every buffer that has one. A buffer with no uuid is left out. No body is
// parsed.
func (ds *DocumentService) Buffers() ([]domain.Document, error) {
	storables, err := ds.store.List(domain.WorkingCopy, "")
	if err != nil {
		return nil, fmt.Errorf("document: list buffers: %w", err)
	}
	var out []domain.Document
	for _, ms := range flattenDocs(storables) {
		if !ident.Valid(metaString(ms.Meta(), "uuid")) {
			continue
		}
		if doc, err := ds.open(ms); err == nil {
			out = append(out, doc)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Document) int {
		ac, bc := a.Meta().Created(), b.Meta().Created()
		if ac.IsZero() != bc.IsZero() {
			if ac.IsZero() {
				return 1
			}
			return -1
		}
		if c := ac.Compare(bc); c != 0 {
			return c
		}
		return strings.Compare(a.UUID(), b.UUID())
	})
	return out, nil
}

// AllUUIDs returns the uuid of every document the store holds — WorkingCopy
// buffers as well as filed Library notes, folders flattened away.
//
// List covers only the Library, which is right for the sidebar but wrong for any
// operation that must touch EVERY document: Sieve is scratchpad-first, so most
// documents at any moment are unfiled buffers. Mirrors the category pair the
// asset service and the store migration already sweep.
func (ds *DocumentService) AllUUIDs() ([]string, error) {
	var out []string
	seen := make(map[string]bool)
	for _, cat := range []store.Category{domain.WorkingCopy, domain.LibraryCategory} {
		storables, err := ds.store.List(cat, "")
		if err != nil {
			return nil, fmt.Errorf("document: list %s: %w", cat.Key, err)
		}
		for _, doc := range flattenDocs(storables) {
			uuid := metaString(doc.Meta(), "uuid")
			if uuid == "" || seen[uuid] {
				continue
			}
			seen[uuid] = true
			out = append(out, uuid)
		}
	}
	return out, nil
}

func (ds *DocumentService) Move(uuid string, folderName string) (domain.Document, error) {
	ds.writes.Lock()
	defer ds.writes.Unlock()
	n, err := ds.LoadByUUID(uuid)
	if err != nil {
		return nil, err
	}
	folder, err := ds.store.CreateOrLoadFolder(n.Storable().Category(), folderName)
	if err != nil {
		return nil, fmt.Errorf("document: file: couldnt create folder %q: %w", folderName, err)
	}
	moved, err := ds.store.Reparent(n.Storable(), folder)
	if err != nil {
		return nil, fmt.Errorf("document: move to %q: %w", folderName, err)
	}
	ms, ok := moved.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("buffer: file: moved storable is not MetaStorable")
	}
	note := domain.NewNote(ms, ds.format.Deserialize)
	ds.events.Moved(note)
	return note, nil
}

// Count returns the number of notes in the LibraryCategory.
func (ds *DocumentService) Count() int {
	storables, err := ds.store.List(domain.LibraryCategory, "")
	if err != nil {
		return 0
	}
	return len(flattenDocs(storables))
}

// searchShelves are the documents Search reads, in the order it reads them: the
// filed notes, durable and filed in folders, then the buffers of the working
// copy, which are neither.
var searchShelves = [...]struct {
	kind     domain.ContainerKind
	category store.Category
	durable  bool
}{
	{domain.KindNote, domain.LibraryCategory, true},
	{domain.KindBuffer, domain.WorkingCopy, false},
}

// Search answers a search over every document the store holds, in no order of
// its own: the caller ranks. Every document, note or buffer, is matched on its
// name, summary, tags and content; one with no summary or tags offers empty
// faces there, which match nothing. A document with no uuid has no address and
// is never a hit.
//
// A document's content is the text of its blocks as each kind reads it
// (DocumentFormat.Texts), one value per top-level block, never the stored file:
// no attr, id or fence line is matched. A body that does not parse has no
// content. A content hit's snippet is cut from the first block whose text
// holds the terms, and its At is that block's leaf address when the block's id
// is a uuid the stored file holds. A block the file gives no id, or only a
// legacy handle, has no address until the document is opened and saved, so its
// hit has no At. The texts are read once per document content hash and held
// until the content changes or the document is deleted.
func (ds *DocumentService) Search(c domain.SearchCriteria) ([]domain.Candidate, error) {
	var out []domain.Candidate
	for _, shelf := range searchShelves {
		if !c.Includes(string(shelf.kind), shelf.durable) {
			continue
		}
		storables, err := ds.store.List(shelf.category, "")
		if err != nil {
			return nil, fmt.Errorf("document: search %s: %w", shelf.category.Key, err)
		}
		for _, ms := range flattenDocs(storables) {
			if hit, ok := ds.searchHit(c, shelf.kind, ms); ok {
				out = append(out, hit)
			}
		}
	}
	return out, nil
}

// searchHit matches one document against c, answering the candidate it is when
// it is a hit.
func (ds *DocumentService) searchHit(c domain.SearchCriteria, kind domain.ContainerKind, ms store.MetaStorable) (domain.Candidate, bool) {
	uuid := metaString(ms.Meta(), "uuid")
	if !ident.Valid(uuid) {
		return domain.Candidate{}, false
	}
	folder := ""
	if kind == domain.KindNote {
		folder = ds.folderOf(ms.ExternalRef())
	}
	if !c.InFolder(folder) {
		return domain.Candidate{}, false
	}
	meta := domain.NewDocumentMeta(ms.Meta(), ms.SetMeta)
	summary := strings.TrimSpace(metaString(ms.Meta(), "summary"))
	faces := map[domain.SearchField][]string{domain.SearchName: {meta.DisplayName()}}
	var texts []domain.BlockText
	if c.Fields.Has(domain.SearchContent) && strings.TrimSpace(c.Terms) != "" {
		texts = ds.searchTexts(uuid, meta.ContentHash(), ms.Body())
		for _, text := range texts {
			faces[domain.SearchContent] = append(faces[domain.SearchContent], text.Text)
		}
	}
	tags := meta.Tags()
	faces[domain.SearchSummary] = []string{summary}
	faces[domain.SearchTags] = tags
	matched, ok := c.Match(faces)
	if !ok {
		return domain.Candidate{}, false
	}
	modified := ""
	if t := meta.Modified(); !t.IsZero() {
		modified = t.Format(time.RFC3339)
	}
	snippet, at := ds.searchSnippet(matched, faces), ""
	if text, ok := c.FirstHolding(texts); ok && matched.Has(domain.SearchContent) {
		snippet = c.Snippet(text.Text)
		if text.Block != "" {
			at = domain.NewLeafAddress(uuid, text.Block).String()
		}
	}
	return domain.Candidate{
		URI:      domain.NewContainerAddress(uuid).String(),
		At:       at,
		Title:    meta.DisplayName(),
		Kind:     string(kind),
		Detail:   ds.searchDetail(folder, snippet),
		Summary:  summary,
		Folder:   folder,
		Tags:     tags,
		Modified: modified,
		Matched:  matched,
	}, true
}

// searchTexts is the searchable text of each block of document uuid, whose
// content hash is hash and body is body: held from an earlier search of the
// same content, or else parsed now and held. A text's Block is kept only when
// it is a uuid body holds, and is otherwise empty: an id minted by the parse or
// a legacy handle names no block a reader of the address can find. A body that
// does not parse has none.
func (ds *DocumentService) searchTexts(uuid, hash string, body []byte) []domain.BlockText {
	if texts, ok := ds.texts.For(uuid, hash); ok {
		return texts
	}
	var texts []domain.BlockText
	if blocks, err := ds.format.Deserialize(string(body)); err == nil {
		for _, text := range ds.format.Texts(blocks) {
			if !ident.Valid(text.Block) || !bytes.Contains(body, []byte(text.Block)) {
				text.Block = ""
			}
			texts = append(texts, text)
		}
	}
	ds.texts.Store(uuid, hash, texts)
	return texts
}

// searchSnippet is the summary cut to 60 bytes when the terms matched it, and
// empty otherwise.
func (ds *DocumentService) searchSnippet(matched domain.SearchFields, faces map[domain.SearchField][]string) string {
	if !matched.Has(domain.SearchSummary) {
		return ""
	}
	summary := faces[domain.SearchSummary][0]
	if len(summary) > 60 {
		summary = summary[:60] + "..."
	}
	return summary
}

// searchDetail is a hit's disambiguation line: the folder first, since two notes
// may share a title, then the snippet.
func (ds *DocumentService) searchDetail(folder, snippet string) string {
	var parts []string
	for _, part := range []string{folder, snippet} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " · ")
}

// folderOf is the folder a filed note's store external ref places it in: the ref
// without its leading category key, up to its parent directory. A note at the
// library root has none.
func (ds *DocumentService) folderOf(externalRef string) string {
	ref := filepath.ToSlash(externalRef)
	if i := strings.IndexByte(ref, '/'); i >= 0 {
		ref = ref[i+1:]
	}
	if dir := path.Dir(ref); dir != "." && dir != "/" && dir != "" {
		return dir
	}
	return ""
}

// nextUntitledNumber scans existing WorkingCopy buffers to find the highest
// "Untitled N" display_name and returns N+1.
// TODO Store creates the Buffer - why isnt it telling you the name?
func (bs *DocumentService) nextUntitledNumber() int {
	storables, err := bs.store.List(domain.WorkingCopy, "")
	if err != nil {
		return 1
	}
	max := 0
	for _, s := range storables {
		ms, ok := s.(store.MetaStorable)
		if !ok || ms.Type() != store.TypeDocument {
			continue
		}
		dn := domain.NewDocumentMeta(ms.Meta(), ms.SetMeta).DisplayName()
		if strings.HasPrefix(dn, "Untitled ") {
			if n, err := strconv.Atoi(strings.TrimPrefix(dn, "Untitled ")); err == nil && n > max {
				max = n
			}
		}
	}
	return max + 1
}

// defaultMetaBody returns the initial frontmatter body for a new buffer.
// uuid, version, created, and modified are omitted — the Store stamps them.
func (bs *DocumentService) defaultMetaBody(untitledN int) string {
	return fmt.Sprintf(`---
status: unfiled
focus_count: 0
user_intent: null
ai_eval: none
ai_last_evaluated: null
ai_folder_suggestion: null
user_suggested_name: null
display_name: Untitled %d
filename: null
summary: null
tags: []
ai_justification: null
density_signals: []
cli: null

---

`, untitledN)
}

// metaString extracts a value from a raw metadata map, normalising YAML "null"
// and bare quote characters to the empty string.
func metaString(meta map[string]string, key string) string {
	v := strings.TrimSpace(meta[key])
	v = strings.Trim(v, `"'`)
	if v == "null" {
		return ""
	}
	return v
}

// deriveKebabNameFromMeta extracts a kebab-case filename from meta and body.
// Priority: filename field > user_suggested_name field > first heading > timestamp.
func deriveKebabNameFromMeta(meta domain.DocumentMeta, body []byte) string {
	if fn := meta.Filename(); fn != nil && *fn != "" {
		return domain.ToKebab(strings.TrimSuffix(*fn, ".md"))
	}
	if usn := meta.UserSuggestedName(); usn != nil && *usn != "" {
		return domain.ToKebab(*usn)
	}
	// First heading in the body.
	for _, line := range strings.SplitN(string(body), "\n", 200) {
		if strings.HasPrefix(line, "#") {
			if heading := strings.TrimSpace(strings.TrimLeft(line, "#")); heading != "" {
				return domain.ToKebab(heading)
			}
		}
	}
	return "note-" + time.Now().Format("20060102-1504")
}

// deriveFolderFromMeta returns a cleaned folder path from ai_folder_suggestion,
// or an empty string if none is set.
func deriveFolderFromMeta(meta domain.DocumentMeta) string {
	if s := meta.AiFolderSuggestion(); s != nil && *s != "" {
		return domain.CleanFolderPath(*s)
	}
	return ""
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// flattenDocs recursively collects the documents from a List() result, traversing
// into FolderStorable.Owns() for nested items. Any other MetaStorable is left out.
func flattenDocs(storables []store.Storable) []store.MetaStorable {
	var docs []store.MetaStorable
	for _, s := range storables {
		switch s := s.(type) {
		case store.MetaStorable:
			if s.Type() == store.TypeDocument {
				docs = append(docs, s)
			}
		case store.FolderStorable:
			docs = append(docs, flattenDocs(s.Owns())...)
		}
	}
	return docs
}

// ── Tree builder ──────────────────────────────────────────────────────────────

// buildNoteTree converts a []store.Storable (from Store.List, root items only)
// into the hierarchical []NoteEntry the sidebar expects. Folders carry their
// children via Owns() — no path filtering needed here.
func buildNoteTree(storables []store.Storable) []NoteEntry {
	var entries []NoteEntry
	for _, s := range storables {
		switch s := s.(type) {
		case store.MetaStorable:
			// MetaStorable before FolderStorable: fileMetaStorable satisfies both;
			// documents must not render as folders.
			if s.Type() != store.TypeDocument {
				continue
			}
			dm := domain.NewDocumentMeta(s.Meta(), s.SetMeta)
			entries = append(entries, NoteEntry{
				ID:          s.Key(),
				Name:        dm.DisplayName(),
				DisplayName: dm.DisplayName(),
				Status:      "filed",
				UserIntent:  metaString(s.Meta(), "user_intent"),
				IsDir:       false,
			})
		case store.FolderStorable:
			entries = append(entries, NoteEntry{
				ID:       s.Key(),
				Name:     s.Name(),
				IsDir:    true,
				Children: buildFolderChildren(s.Owns()),
			})
		}
	}
	return entries
}

func buildFolderChildren(owns []store.Storable) []NoteEntry {
	var children []NoteEntry
	for _, s := range owns {
		switch s := s.(type) {
		case store.MetaStorable:
			// MetaStorable before FolderStorable: fileMetaStorable satisfies both;
			// documents must not render as folders.
			if s.Type() != store.TypeDocument {
				continue
			}
			dm := domain.NewDocumentMeta(s.Meta(), s.SetMeta)
			children = append(children, NoteEntry{
				ID:          s.Key(),
				Name:        dm.DisplayName(),
				DisplayName: dm.DisplayName(),
				Status:      "filed",
				UserIntent:  metaString(s.Meta(), "user_intent"),
				IsDir:       false,
			})
		case store.FolderStorable:
			children = append(children, NoteEntry{
				ID:       s.Key(),
				Name:     s.Name(),
				IsDir:    true,
				Children: buildFolderChildren(s.Owns()),
			})
		}
	}
	return children
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ── Types ─────────────────────────────────────────────────────────────────────

// NoteEntry represents a single node in the LibraryCategory tree.
// Directories have IsDir=true and a Children slice; files carry a UUID ID.
type NoteEntry struct {
	ID          string      `json:"id"` // UUID for files; ExternalRef for folders (opaque to frontend)
	Name        string      `json:"name"`
	DisplayName string      `json:"displayName,omitempty"`
	Status      string      `json:"status,omitempty"`
	UserIntent  string      `json:"userIntent,omitempty"`
	IsDir       bool        `json:"isDir"`
	Children    []NoteEntry `json:"children,omitempty"`
}
