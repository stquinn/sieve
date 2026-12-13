package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/store"
)

// PageKind is the kind of every block a notebook holds: one page of it.
const PageKind = "ink-page"

// PageBoundsUnbounded is the bounds a page entry holds for a page with no edge,
// a whiteboard.
const PageBoundsUnbounded = "unbounded"

// MetaKeySentSeq is the .meta key of the seq of the description last sent to the
// notebook's tablet, in decimal.
const MetaKeySentSeq = "note_meta_sent_seq"

// UntitledNotebook is what a notebook with no name and no title from its tablet
// is called.
const UntitledNotebook = "Untitled notebook"

// ErrNotNotebook reports a uuid that names no notebook: nothing at all, a
// storable of another type, or a block storable of another kind.
var ErrNotNotebook = errors.New("notebook: uuid names no notebook")

// notebookNilPage is the UUID no page may have.
const notebookNilPage = "00000000-0000-0000-0000-000000000000"

// notebookDiaryType is the type property of a diary chunk, which its tablet names.
const notebookDiaryType = "diary"

// NamedBy is who gives a notebook the name it is called by: the namer, from its
// pages, unless a person or its tablet does (NotebookMeta.NamedBy).
type NamedBy string

const (
	// NamedByNamer is a notebook the namer names, its name the display_name of
	// its description.
	NamedByNamer NamedBy = ""
	// NamedByHand is a notebook a person named, its name their display_name.
	NamedByHand NamedBy = MetaNamedByHand
	// NamedByTablet is a notebook called by the title its tablet wrote, which has
	// no display_name used; a diary is always one.
	NamedByTablet NamedBy = "tablet"
)

// Kept is whether the namer keeps the notebook's name and describes only the rest.
func (n NamedBy) Kept() bool { return n != NamedByNamer }

// notebookTitledProperty is the note property by which a tablet says who chose
// its title, and notebookTitledByUser its value when a person did.
const (
	notebookTitledProperty = "named-by"
	notebookTitledByUser   = "user"
)

// NotebookMeta is a notebook as its .meta alone shows it, read without parsing
// its content file: its facts (NotebookFacts), what it is called, who named it,
// its description and how far it has been sent to its tablet. Its readers do
// not copy the map it was given.
type NotebookMeta map[string]string

// Name is what the notebook is called wherever it is shown: its display_name when
// a person or the namer names it, otherwise the title its tablet wrote.
func (m NotebookMeta) Name() string { return m.name(m[metaKeyNoteTitle]) }

// Called is Name, or UntitledNotebook when that is blank.
func (m NotebookMeta) Called() string { return m.called(m[metaKeyNoteTitle]) }

// NamedBy is who gives the notebook its name, read from what it holds: a person
// when its note_named_by is MetaNamedByHand; otherwise its tablet when it is a
// diary or has a title a person typed (TitledByUser); otherwise the namer.
func (m NotebookMeta) NamedBy() NamedBy {
	switch {
	case m[MetaKeyNamedBy] == MetaNamedByHand:
		return NamedByHand
	case m.Diary() || m.TitledByUser() && strings.TrimSpace(m[metaKeyNoteTitle]) != "":
		return NamedByTablet
	}
	return NamedByNamer
}

// Diary is whether the notebook is a chunk of a diary, its type property.
func (m NotebookMeta) Diary() bool { return m.Type() == notebookDiaryType }

// Renamable is whether a person may name the notebook: it is not a diary.
func (m NotebookMeta) Renamable() bool { return !m.Diary() }

// Laid is m with facts, .meta values such as NotebookFacts.Meta writes, laid
// over it, as a copy. What a person does to the notebook's name on its tablet
// takes the name back from a person who named it in Sieve, removing the hand mark
// and display_name: a title that is not blank, is marked a person's in the facts
// and is new to m (it differs from m's, or m's is not marked), and the mark
// removed from a title m holds marked, which hands naming back. A title and its
// mark may so arrive in either order, in one save or two. Facts of no
// properties say nothing of the mark.
func (m NotebookMeta) Laid(facts map[string]string) NotebookMeta {
	laid := maps.Clone(m)
	if laid == nil {
		laid = NotebookMeta{}
	}
	title, set := facts[metaKeyNoteTitle]
	marked := NotebookMeta(facts).TitledByUser()
	_, told := facts[metaKeyNoteProperties]
	typed := set && marked && strings.TrimSpace(title) != "" && (title != m[metaKeyNoteTitle] || !m.TitledByUser())
	handedBack := told && !marked && m.TitledByUser()
	if (typed || handedBack) && m[MetaKeyNamedBy] == MetaNamedByHand {
		delete(laid, MetaKeyNamedBy)
		delete(laid, "display_name")
	}
	maps.Copy(laid, facts)
	return laid
}

// Description is the description the .meta holds and the seq of the tablet's log
// it is of, its Title the name Sieve gave the notebook; false when it is of no
// seq and no person named the notebook.
func (m NotebookMeta) Description() (NoteMetadata, uint32, bool) {
	seq := m.seq(MetaKeyDescribed)
	d := NoteMetadata{Title: m.given()}
	d.ReadFrom(m)
	return d, seq, seq > 0 || m.NamedBy() == NamedByHand
}

// DescribedSeq is the seq of the log the description is of, 0 when there is none.
func (m NotebookMeta) DescribedSeq() uint32 { return m.seq(MetaKeyDescribed) }

// SentSeq is the seq of the description last sent to the tablet, 0 when none was.
func (m NotebookMeta) SentSeq() uint32 { return m.seq(MetaKeySentSeq) }

// Unsent is whether the .meta holds a description the tablet has not been sent:
// one of a later seq than the one last sent, or any since a person named the
// notebook or handed naming back. For a diary chunk, only an empty description
// — clearing one previously sent — is ever unsent.
func (m NotebookMeta) Unsent() bool {
	d, seq, ok := m.Description()
	if !ok {
		return false
	}
	if m.Diary() && !d.Empty() {
		return false
	}
	_, sent := m[MetaKeySentSeq]
	return !sent || seq > m.SentSeq()
}

// ClearDescription removes the stored summary, tags, keywords, categories and
// AI run provenance from m in place, leaving its name untouched. When a
// description had been sent to the tablet, note_meta_sent_seq is cleared while
// note_meta_seq stays at least as high as what was sent so one empty META
// replaces it; otherwise note_meta_seq is removed as well and nothing is sent.
func (m NotebookMeta) ClearDescription() {
	if m == nil {
		return
	}
	dm := NewDocumentMeta(m, func(map[string]string) {})
	dm.SetSummary(nil)
	dm.SetTags(nil)
	dm.SetCLI(nil)
	dm.SetAiLastEvaluated(nil)
	delete(m, MetaKeyKeywords)
	delete(m, MetaKeyCategories)
	if _, sent := m[MetaKeySentSeq]; sent {
		seq := m.DescribedSeq()
		if s := m.SentSeq(); s > seq {
			seq = s
		}
		m[MetaKeyDescribed] = strconv.FormatUint(uint64(seq), 10)
		delete(m, MetaKeySentSeq)
		return
	}
	delete(m, MetaKeyDescribed)
}

// Summary is the description's summary, trimmed; "" when there is none.
func (m NotebookMeta) Summary() string {
	d, _, _ := m.Description()
	return strings.TrimSpace(d.Summary)
}

// Tags are the description's keywords, then its categories.
func (m NotebookMeta) Tags() []string {
	d, _, _ := m.Description()
	return append(append([]string(nil), d.Keywords...), d.Categories...)
}

// Modified is when the .meta says the notebook last changed; zero when it does
// not say.
func (m NotebookMeta) Modified() time.Time { return NewDocumentMeta(m, nil).Modified() }

// Title is the title its tablet wrote, note_title.
func (m NotebookMeta) Title() string { return m[metaKeyNoteTitle] }

// Created is when the notebook's note-header says it was created, its
// note_created; zero when that is not an RFC 3339 time.
func (m NotebookMeta) Created() time.Time {
	t, err := time.Parse(time.RFC3339, m[metaKeyNoteCreated])
	if err != nil {
		return time.Time{}
	}
	return t
}

// CreatedText is note_created as written: RFC 3339, "" before any header.
func (m NotebookMeta) CreatedText() string { return m[metaKeyNoteCreated] }

// PageAspect is its pages' width over height, its note_page_aspect; 0 when that
// is no number.
func (m NotebookMeta) PageAspect() float64 {
	aspect, _ := strconv.ParseFloat(m[metaKeyNotePageAspect], 64)
	return aspect
}

// Template is the template its pages are drawn with, its note_template; nil
// for none, and when that is not the JSON of a template.
func (m NotebookMeta) Template() *NotebookTemplate {
	var template *NotebookTemplate
	if err := json.Unmarshal([]byte(m[metaKeyNoteTemplate]), &template); err != nil {
		return nil
	}
	return template
}

// Device is the device it was written on: note_device, note_device_id and
// note_device_model.
func (m NotebookMeta) Device() NotebookDevice {
	return NotebookDevice{ID: m[metaKeyNoteDeviceID], Name: m[metaKeyNoteDevice], Model: m[metaKeyNoteDeviceModel]}
}

// Properties are its note's properties, its note_properties; empty, never nil,
// when it holds none or that is not their JSON.
func (m NotebookMeta) Properties() map[string][]string {
	props := map[string][]string{}
	if err := json.Unmarshal([]byte(m[metaKeyNoteProperties]), &props); err != nil || props == nil {
		return map[string][]string{}
	}
	return props
}

// Type is its type property, note_type; "" when it has not exactly one.
func (m NotebookMeta) Type() string { return m[metaKeyNoteType] }

// TitledByUser is whether its tablet says a person chose its title: the named-by
// property holds exactly the one value "hand".
func (m NotebookMeta) TitledByUser() bool {
	values := m.Properties()[notebookTitledProperty]
	return len(values) == 1 && values[0] == notebookTitledByUser
}

// Period is its period property when that is a YYYY-MM month, note_period;
// "" otherwise.
func (m NotebookMeta) Period() string { return m[metaKeyNotePeriod] }

// SourceID is the companion's id of the note, note_source_id.
func (m NotebookMeta) SourceID() string { return m[metaKeyNoteSourceID] }

// Companion is the identity of the companion it came from, note_companion; ""
// for none.
func (m NotebookMeta) Companion() string { return m[metaKeyNoteCompanion] }

// SyncedSeq is the seq of the tablet's log its facts describe, its
// note_synced_seq; 0 when it says none.
func (m NotebookMeta) SyncedSeq() uint32 { return m.seq(metaKeyNoteSyncedSeq) }

// SourceAsset is the address of its source asset, note_source_asset; "" when
// it names none.
func (m NotebookMeta) SourceAsset() string { return m[metaKeyNoteSourceAsset] }

// PageCount is how many page entries its content file holds, its note_pages; 0
// when it does not say.
func (m NotebookMeta) PageCount() int {
	pages, _ := strconv.Atoi(m[metaKeyNotePages])
	return pages
}

// Whiteboard is whether one of its pages is unbounded, its note_whiteboard.
func (m NotebookMeta) Whiteboard() bool { return m[metaKeyNoteWhiteboard] == "true" }

// Titled is m as it shows a notebook whose tablet's title is title: a copy whose
// note_title is title, so Name and Called fall back on it.
func (m NotebookMeta) Titled(title string) NotebookMeta {
	titled := maps.Clone(m)
	if titled == nil {
		titled = NotebookMeta{}
	}
	titled[metaKeyNoteTitle] = title
	return titled
}

// Lifted is m with note_whiteboard read from the notebook load gives when m lacks
// it: a .meta written before that key was. m itself is returned when it has
// note_whiteboard, and when load fails.
func (m NotebookMeta) Lifted(load func() (*Notebook, error)) NotebookMeta {
	if _, ok := m[metaKeyNoteWhiteboard]; ok {
		return m
	}
	nb, err := load()
	if err != nil {
		return m
	}
	lifted := maps.Clone(m)
	lifted[metaKeyNoteWhiteboard] = nb.PageCounts()[metaKeyNoteWhiteboard]
	return lifted
}

// name is the name Sieve gave the notebook, otherwise tablet.
func (m NotebookMeta) name(tablet string) string {
	if given := m.given(); given != "" {
		return given
	}
	return tablet
}

// called is name, or UntitledNotebook when that is blank.
func (m NotebookMeta) called(tablet string) string {
	if name := strings.TrimSpace(m.name(tablet)); name != "" {
		return name
	}
	return UntitledNotebook
}

// given is the name Sieve gave the notebook, its display_name; "" when there is
// none or its tablet names the notebook.
func (m NotebookMeta) given() string {
	if given := m["display_name"]; given != "null" && m.NamedBy() != NamedByTablet {
		return given
	}
	return ""
}

// seq is the seq held under key, 0 when none is.
func (m NotebookMeta) seq(key string) uint32 {
	seq, _ := strconv.ParseUint(m[key], 10, 32)
	return uint32(seq)
}

// Notebook is a notebook of Digital Ink: its .meta and its pages, each a block
// of PageKind, in order. What it is (its facts: its tablet's title, its
// note-header, its device, where its log comes from and how far it is synced)
// is held in its .meta and read through NotebookMeta. A page holds its entry's
// map as its attrs, its transcript among them as elements (SieveBlock.Elements).
//
// A notebook is a container, not a block: a sibling of Chat and Document over
// store.MetaStorable, written by its service alone, whose content file holds
// its page entries alone (block.NotebookCodec). It holds every page entry as
// stored, so each is written back; one whose id is not a valid UUID, is the nil
// UUID or repeats an earlier one's is not one of its Pages.
//
// Every store mutation returns a new Notebook: a Notebook is stale once it has
// been passed to NotebookService.Save.
type Notebook struct {
	storable store.MetaStorable
	// meta is the notebook's .meta as it was read, with the facts set since laid
	// over it.
	meta map[string]string
	// set are the facts set since the notebook was read (SetFacts).
	set map[string]string
	// entries are the page entries as stored, in order.
	entries []SieveBlock
	// pages are the indexes in entries of the pages.
	pages []int
}

// NewNotebook pairs a notebook's storable with the .meta it is read with and its
// page entries, in order, already parsed out of its body. ms may be nil for a
// notebook not yet stored: it then has no uuid, version or assets. The notebook
// keeps meta and pages as copies.
func NewNotebook(ms store.MetaStorable, meta map[string]string, pages []SieveBlock) *Notebook {
	n := &Notebook{storable: ms, meta: maps.Clone(meta), set: map[string]string{}}
	if n.meta == nil {
		n.meta = map[string]string{}
	}
	n.Rebuild(pages)
	return n
}

// UUID is the notebook's identity; "" for a notebook not yet stored.
func (n *Notebook) UUID() string {
	if n.storable == nil {
		return ""
	}
	return n.storable.Key()
}

// Kind is NotebookKind.
func (n *Notebook) Kind() ContainerKind { return NotebookKind }

// Title is the title the notebook's tablet wrote (NotebookMeta.Title); "" when it
// wrote none.
func (n *Notebook) Title() string { return n.meta[metaKeyNoteTitle] }

// NotebookMeta is the notebook as its .meta shows it, the facts set since it was
// read included, as a copy.
func (n *Notebook) NotebookMeta() NotebookMeta { return maps.Clone(n.meta) }

// Meta is NotebookMeta as a DocumentMeta, over a copy: setting it changes nothing
// the notebook holds.
func (n *Notebook) Meta() DocumentMeta {
	return NewDocumentMeta(maps.Clone(n.meta), func(map[string]string) {})
}

// SetFacts lays facts, .meta values such as NotebookFacts.Meta writes, over the
// notebook's .meta (NotebookMeta.Laid). The change is local until
// NotebookService.Update or Save writes the .meta.
func (n *Notebook) SetFacts(facts map[string]string) {
	n.meta = NotebookMeta(n.meta).Laid(facts)
	maps.Copy(n.set, facts)
}

// SetSyncedSeq sets the seq of its log its facts describe, its note_synced_seq,
// and no other fact, as SetFacts does.
func (n *Notebook) SetSyncedSeq(seq uint32) {
	n.SetFacts(map[string]string{metaKeyNoteSyncedSeq: strconv.FormatUint(uint64(seq), 10)})
}

// FactsSet are the facts set since the notebook was read, as a copy.
func (n *Notebook) FactsSet() map[string]string { return maps.Clone(n.set) }

// Name is what the notebook is called: the name Sieve gave it, otherwise its
// Title, otherwise UntitledNotebook.
func (n *Notebook) Name() string { return NotebookMeta(n.meta).Called() }

// AIAbilities are the ability words of what an AI can do with a notebook:
// transcribe its pages, and — for a notebook that is not a diary chunk — name
// and summarise it.
func (n *Notebook) AIAbilities() []string {
	if NotebookMeta(n.meta).Diary() {
		return []string{AbilityTranscribe}
	}
	return []string{AbilityTranscribe, AbilityDescribe}
}

// Summary is its description's summary (NotebookMeta.Summary).
func (n *Notebook) Summary() string { return NotebookMeta(n.meta).Summary() }

// NamedBy is who gives the notebook its name (NotebookMeta.NamedBy).
func (n *Notebook) NamedBy() NamedBy { return NotebookMeta(n.meta).NamedBy() }

// Renamable is whether a person may name the notebook (NotebookMeta.Renamable).
func (n *Notebook) Renamable() bool { return NotebookMeta(n.meta).Renamable() }

// Description is the description its .meta holds (NotebookMeta.Description).
func (n *Notebook) Description() (NoteMetadata, uint32, bool) {
	return NotebookMeta(n.meta).Description()
}

// DescribedSeq is the seq its description is of (NotebookMeta.DescribedSeq).
func (n *Notebook) DescribedSeq() uint32 { return NotebookMeta(n.meta).DescribedSeq() }

// SentSeq is the seq last sent to its tablet (NotebookMeta.SentSeq).
func (n *Notebook) SentSeq() uint32 { return NotebookMeta(n.meta).SentSeq() }

// Unsent is whether its description is unsent (NotebookMeta.Unsent).
func (n *Notebook) Unsent() bool { return NotebookMeta(n.meta).Unsent() }

// Pages are the notebook's pages in order. The slice is a copy; each page
// shares its attrs with the entry the notebook holds.
func (n *Notebook) Pages() []SieveBlock {
	out := make([]SieveBlock, len(n.pages))
	for i, at := range n.pages {
		out[i] = n.entries[at]
	}
	return out
}

// Blocks are its Pages.
func (n *Notebook) Blocks() []SieveBlock { return n.Pages() }

// Page is the page whose id is id, sharing its attrs with the notebook's entry;
// false when the notebook holds no such page.
func (n *Notebook) Page(id string) (SieveBlock, bool) {
	if at, ok := n.pageAt(id); ok {
		return n.entries[at], true
	}
	return SieveBlock{}, false
}

// PageName is what the page whose id is id is called: "Page n", n its place
// among Pages counted from one, then " - " and the name its tablet gave it when
// it has one; false when the notebook holds no such page.
func (n *Notebook) PageName(id string) (string, bool) {
	place, page, ok := n.pagePlace(id)
	if !ok {
		return "", false
	}
	called := fmt.Sprintf("Page %d", place)
	if name := strings.TrimSpace(page.StringAttr("name")); name != "" {
		called += " - " + name
	}
	return called, true
}

// PageOrigin is the sentence saying what the page whose id is id is and where
// it is from: `Handwritten page n of the notebook "name".`, n its place as
// PageName counts it and name what the notebook is called (Name); false when
// the notebook holds no such page.
func (n *Notebook) PageOrigin(id string) (string, bool) {
	place, _, ok := n.pagePlace(id)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("Handwritten page %d of the notebook %q.", place, n.Name()), true
}

// pagePlace is the page whose id is id and its place among Pages, counted from
// one.
func (n *Notebook) pagePlace(id string) (int, SieveBlock, bool) {
	for i, at := range n.pages {
		if n.entries[at].ID == id {
			return i + 1, n.entries[at], true
		}
	}
	return 0, SieveBlock{}, false
}

// Entries are every page entry the notebook holds, in order, those Pages leaves
// out included: what its content file is written with. The slice is a copy; each
// entry shares its attrs with the notebook's.
func (n *Notebook) Entries() []SieveBlock { return append([]SieveBlock(nil), n.entries...) }

// EditPage applies edit to the page whose id is id, in place, so what edit
// writes is what the notebook holds; the page keeps its id whatever edit does.
// It reports whether the notebook holds the page; a page it does not hold is not
// edited. The change is local until NotebookService.Save.
func (n *Notebook) EditPage(id string, edit func(*SieveBlock)) bool {
	at, ok := n.pageAt(id)
	if !ok {
		return false
	}
	edit(&n.entries[at])
	n.entries[at].Kind = PageKind
	n.entries[at].Reidentify(id)
	return true
}

// Rebuild makes pages, in order, the notebook's whole list of page entries. The
// notebook keeps pages' slice as a copy, and shares their attrs. The change is
// local until NotebookService.Save.
func (n *Notebook) Rebuild(pages []SieveBlock) {
	n.entries = append([]SieveBlock(nil), pages...)
	n.pages = n.pages[:0]
	seen := make(map[string]bool, len(n.entries))
	for i, entry := range n.entries {
		if !ident.Valid(entry.ID) || entry.ID == notebookNilPage || seen[entry.ID] {
			logger.Warn("notebook: a page entry is not one of its pages", "notebook", n.UUID(), "index", i, "id", entry.ID)
			continue
		}
		seen[entry.ID] = true
		n.pages = append(n.pages, i)
	}
}

// PageCounts are the .meta values read off the notebook's page entries, written
// with its content file so a listing need not parse it: note_pages, how many
// page entries it holds, and note_whiteboard, whether one is
// PageBoundsUnbounded.
func (n *Notebook) PageCounts() map[string]string {
	whiteboard := false
	for _, entry := range n.entries {
		if entry.Attrs["bounds"] == PageBoundsUnbounded {
			whiteboard = true
		}
	}
	return map[string]string{
		metaKeyNotePages:      strconv.Itoa(len(n.entries)),
		metaKeyNoteWhiteboard: strconv.FormatBool(whiteboard),
	}
}

// Version is the store's version of the notebook's last save.
func (n *Notebook) Version() int { return metaInt(n.meta, "version") }

// Modified is when the notebook was last saved; zero when its .meta does not say.
func (n *Notebook) Modified() time.Time { return metaTime(n.meta, "modified") }

// Storable returns the underlying MetaStorable for direct Store operations; nil
// for a notebook not yet stored.
func (n *Notebook) Storable() store.MetaStorable { return n.storable }

// Assets lists the files kept beside the notebook: its tablet's log, its page
// images and what its transcripts drew.
func (n *Notebook) Assets() []store.Storable {
	if n.storable == nil {
		return nil
	}
	return n.storable.Owns()
}

// HeldAssets are the keys of the assets the notebook holds itself rather than
// through a page: its source, the tablet's log its .meta addresses
// (NotebookMeta.SourceAsset), in any spelling ResolveAssetReference reads. None
// when it names no source, or one in another container.
func (n *Notebook) HeldAssets() []string {
	self := NewContainerAddress(n.UUID())
	addr, err := ResolveAssetReference(strings.TrimSpace(NotebookMeta(n.meta).SourceAsset()), self)
	if err != nil || addr.Container != self.Container || addr.Leaf == "" {
		return nil
	}
	return []string{addr.Leaf}
}

// pageAt is the index in entries of the page whose id is id.
func (n *Notebook) pageAt(id string) (int, bool) {
	for _, at := range n.pages {
		if n.entries[at].ID == id {
			return at, true
		}
	}
	return 0, false
}
