package services

import (
	"fmt"
	"path"
	"path/filepath"
	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/store"
	"strconv"
	"strings"
	"time"
)

// DocumentFormat is what a document needs of the format its body is written in.
// block.DocumentCodec implements it.
type DocumentFormat interface {
	// Deserialize reads a document's body into its blocks, in order. It is a
	// pure parse: it mints no id and migrates nothing.
	Deserialize(markdown string) ([]domain.SieveBlock, error)
}

// DocumentService owns every store.TypeDocument storable: the buffers of the
// WorkingCopy and the notes of the Library. It is their one writer, and tells
// its ContainerEvents of each write: a content Save as saved; a .meta write, a
// create, a filing and a move as updated; a delete as deleted.
type DocumentService struct {
	store  store.Store
	format DocumentFormat
	events ContainerEvents
}

// NewDocumentService prepares the Library and the WorkingCopy and builds the
// service; format reads each document's body into its blocks.
func NewDocumentService(st store.Store, format DocumentFormat) (*DocumentService, error) {
	if err := st.PrepareCategory(domain.LibraryCategory); err != nil {
		return nil, err
	}
	if err := st.PrepareCategory(domain.WorkingCopy); err != nil {
		return nil, err
	}
	return &DocumentService{store: st, format: format, events: silentEvents{}}, nil
}

// SetEvents registers who hears each write; nil hears nothing. It must be called
// before the service is shared: the field is read without a lock.
func (ds *DocumentService) SetEvents(events ContainerEvents) {
	if events == nil {
		events = silentEvents{}
	}
	ds.events = events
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
	storable, err := ds.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotContainer, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s: not MetaStorable", domain.ErrNotContainer, uuid)
	}
	return ds.open(ms)
}

// Save persists the current state of n. The Store bumps the version and
// modified timestamp and writes a snapshot. Returns a new Note — n is stale
// after this call. It is told as its saved state changed; a save the store
// finds changes nothing moves no version and is told to nobody.
func (ds *DocumentService) Save(n domain.Document) (domain.Document, error) {
	was := storedContainer{}.version(n.Storable())
	saved, err := ds.store.Save(n.Storable())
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
		ds.events.ContainerUpdated(doc.UUID(), domain.ChangeState, false)
	}
	return doc, nil
}

// Delete removes the note and its entire version history from the Store.
func (ns *DocumentService) Delete(n domain.Document) error {
	if err := ns.store.Delete(n.Storable()); err != nil {
		return err
	}
	ns.events.ContainerDeleted(n.UUID(), n.Kind())
	return nil
}

// DeleteFolder removes the folder and everything beneath it — the Store deletes
// the whole directory, subfolders included — and returns the uuid of every
// container that went with it, whatever its type. Each is told deleted.
//
// Those uuids are the point of the return value: a deleted document is news the
// rest of the app has to hear, and once the directory is gone there is nothing
// left to enumerate, so they are collected BEFORE the delete.
func (ns *DocumentService) DeleteFolder(id string) ([]string, error) {
	folder, err := ns.store.LoadFolder(domain.LibraryCategory, id)
	if err != nil {
		return nil, err
	}
	beneath := ns.storedBeneath(folder.Owns())
	if err := ns.store.Delete(folder); err != nil {
		return nil, err
	}
	deleted := make([]string, len(beneath))
	for i, ms := range beneath {
		deleted[i] = ms.Key()
	}
	// The delete named only the folder, so every uuid beneath it would still
	// resolve to a storable whose directory no longer exists. Same list, second
	// use: the uuids collected above are exactly what has to stop resolving.
	ns.store.ForgetUUIDs(deleted)
	for _, ms := range beneath {
		ns.events.ContainerDeleted(ms.Key(), storedContainer{}.kind(ms))
	}
	return deleted, nil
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

// FolderContents is what a folder delete would destroy, counted before it is
// destroyed. Both counts reach all the way down: a sub-folder's documents go
// just as thoroughly as the ones sitting directly in the folder.
type FolderContents struct {
	Notes   int
	Folders int
}

// IsEmpty reports whether deleting the folder would take nothing with it — the
// only case the delete dialog's original "it must be empty" wording described.
func (c FolderContents) IsEmpty() bool { return c.Notes == 0 && c.Folders == 0 }

// FolderContents counts what lives beneath a folder, so a delete can say what it
// is about to take. The delete itself is os.RemoveAll and enumerates nothing, so
// the caller has to ask FIRST — afterwards there is nothing left to count.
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

// Delete removes the note and its entire version history from the Store.
func (ns *DocumentService) RenameFolder(id string, newName string) error {
	folder, err := ns.store.LoadFolder(domain.LibraryCategory, id)
	if err == nil {
		_, err := ns.store.Rename(folder, newName)
		return err
	}
	return err
}

// SetUserIntent writes user_intent to the buffer's metadata and saves it.
// intent must be "keep", "trash", or "" (clears the field).
func (ds *DocumentService) SetUserIntent(d domain.Document, intent string) (domain.Document, error) {
	meta := d.Storable().Meta()
	if intent == "" {
		delete(meta, "user_intent")
	} else {
		meta["user_intent"] = intent
	}
	d.Storable().SetMeta(meta)
	return ds.SaveMeta(d)
}

// SaveMeta persists only the metadata of the document, avoiding a version bump.
// It is told as updated.
func (ds *DocumentService) SaveMeta(n domain.Document) (domain.Document, error) {
	ms, err := ds.store.SaveMeta(n.Storable())
	if err != nil {
		return nil, err
	}
	doc, err := ds.open(ms)
	if err != nil {
		return nil, err
	}
	ds.events.ContainerUpdated(doc.UUID(), domain.ChangeMeta, false)
	return doc, nil
}

// AttachAsset attaches an asset Storable to the note and saves it.
func (ds *DocumentService) AttachAsset(n domain.Document, a store.AssetStorable) error {
	n.Storable().AttachAsset(a)
	_, err := ds.Save(n)
	return err
}

// IncrementFocusCount increments the focus_count in metadata and saves it.
func (ds *DocumentService) IncrementFocusCount(n domain.Document) (domain.Document, error) {
	meta := n.Meta()
	meta.SetFocusCount(meta.FocusCount() + 1)
	return ds.SaveMeta(n)
}

// UpdateAiMetadata applies an AI filing recommendation to the document metadata and saves it.
func (ds *DocumentService) UpdateAiMetadata(d domain.Document, rec *domain.FilingRecommendation, cli string) (domain.Document, error) {
	meta := d.Meta()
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
	return ds.SaveMeta(d)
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
	logger.Info("version found", "version", version)
	logger.Info("old body found", "body", string(version.Body))
	logger.Info("existing body found", "body", string(doc.Body()))
	doc.SetBody(version.Body)
	newDoc, err := ds.Save(doc)
	if err != nil {
		return nil, err
	}
	logger.Info("new body found", "body", string(newDoc.Body()))
	return newDoc, nil
}

// Rename changes the display name of a document. For notes the directory is
// also renamed to its kebab form; the display_name is then written back via
// SaveMeta because store.Rename reloads from disk, discarding any in-memory
// meta changes. Buffers are purely cosmetic — only meta is updated.
func (ds *DocumentService) Rename(d domain.Document, name string) (domain.Document, error) {
	n, ok := d.(*domain.Note)
	if ok {
		renamed, err := ds.store.Rename(n.Storable(), domain.ToKebab(name))
		if err != nil {
			return nil, fmt.Errorf("document: rename to %q: %w", name, err)
		}
		ms, ok := renamed.(store.MetaStorable)
		if !ok {
			return nil, fmt.Errorf("note: document: renamed storable is not MetaStorable")
		}
		renamedNote := domain.NewNote(ms, ds.format.Deserialize)
		renamedNote.Meta().SetDisplayName(name)
		return ds.SaveMeta(renamedNote)
	}
	d.Meta().SetDisplayName(name)
	return ds.SaveMeta(d)
}

// New creates a new empty buffer in the WorkingCopy category with an
// "Untitled N" display name. The Store generates a timestamped key and stamps
// uuid, version, created, and modified. It is told as updated, created.
func (ds *DocumentService) New() (domain.Document, error) {
	n := ds.nextUntitledNumber()
	body := ds.defaultMetaBody(n)

	s, err := ds.store.CreateMetaText(domain.WorkingCopy, "", []byte(body))
	if err != nil {
		return nil, fmt.Errorf("document: new: %w", err)
	}
	buffer := domain.NewBuffer(s, ds.format.Deserialize)
	ds.events.ContainerUpdated(buffer.UUID(), domain.ChangeMeta, true)
	return buffer, nil
}

func (ds *DocumentService) NewFolder(folderName string) error {
	_, err := ds.store.CreateOrLoadFolder(domain.LibraryCategory, folderName)
	if err != nil {
		return fmt.Errorf("document: couldnt create folder: %w", err)
	}
	return nil
}

// File files b: a buffer becomes a note in the Library, in the folder and under
// the name its .meta derives. It is told as updated.
func (ds *DocumentService) File(b domain.Document) (domain.Document, error) {
	// Update meta before renaming.
	raw := b.Storable().Meta()
	raw["status"] = "filed"
	b.Storable().SetMeta(raw)
	// Derive target path (may include folder prefix).
	folderName := deriveFolderFromMeta(b.Meta())
	kebab := deriveKebabNameFromMeta(b.Meta(), b.Body())
	var moved store.Storable
	var err error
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
	ds.events.ContainerUpdated(filed.UUID(), domain.ChangeLocation, false)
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

// Move relocates a note to a different folder within the LibraryCategory. folder is
// the target folder path (e.g. "ai-stuff" or "projects/go"). An empty folder
// moves the note to the LibraryCategory root. The filename is preserved. It is
// told as updated.
func (ds *DocumentService) Move(n domain.Document, folderName string) (domain.Document, error) {
	folder, err := ds.store.CreateOrLoadFolder(n.Storable().Category(), folderName)
	if err != nil {
		return nil, fmt.Errorf("document: file: couldnt create folder %q: %w", folderName, err)
	}
	moved, err := ds.store.Reparent(n.Storable(), folder)
	ms, ok := moved.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("buffer: file: moved storable is not MetaStorable")
	}
	note := domain.NewNote(ms, ds.format.Deserialize)
	ds.events.ContainerUpdated(note.UUID(), domain.ChangeLocation, false)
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

// Search answers a search over every document the store holds, in store scan
// order, not relevance order: a filed note is matched on its name, summary,
// tags and content, a buffer on its name and content only, since it has no
// summary or tags yet. A document with no uuid has no address and is never a
// hit.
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
			if c.Full(len(out)) {
				return out, nil
			}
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
	if c.Fields.Has(domain.SearchContent) {
		faces[domain.SearchContent] = []string{string(ms.Body())}
	}
	var tags []string
	if kind == domain.KindNote {
		tags = meta.Tags()
		faces[domain.SearchSummary] = []string{summary}
		faces[domain.SearchTags] = tags
	}
	matched, ok := c.Match(faces)
	if !ok {
		return domain.Candidate{}, false
	}
	modified := ""
	if t := meta.Modified(); !t.IsZero() {
		modified = t.Format(time.RFC3339)
	}
	return domain.Candidate{
		URI:      domain.NewContainerAddress(uuid).String(),
		Title:    meta.DisplayName(),
		Kind:     string(kind),
		Detail:   ds.searchDetail(folder, ds.searchSnippet(c, matched, faces)),
		Summary:  summary,
		Folder:   folder,
		Tags:     tags,
		Modified: modified,
		Matched:  matched,
	}, true
}

// searchSnippet is where the terms were found: the content around them, or else
// the summary, shortened.
func (ds *DocumentService) searchSnippet(c domain.SearchCriteria, matched domain.SearchFields, faces map[domain.SearchField][]string) string {
	switch {
	case matched.Has(domain.SearchContent):
		return c.Snippet(faces[domain.SearchContent][0])
	case matched.Has(domain.SearchSummary):
		summary := faces[domain.SearchSummary][0]
		if len(summary) > 60 {
			summary = summary[:60] + "..."
		}
		return summary
	}
	return ""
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
