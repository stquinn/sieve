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

// NotebookKind is a notebook's noun: the kind its .meta records, its content
// file's kind line names, and a search hit and a resolved node report.
const NotebookKind = "digital-note"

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

// NamedBy is who gives a notebook the name it is called by, as its .meta
// MetaKeyNamedBy holds it: the namer, from its pages, unless a person or its
// tablet does.
type NamedBy string

const (
	// NamedByNamer is a notebook the namer names, its name the display_name of
	// its description.
	NamedByNamer NamedBy = ""
	// NamedByHand is a notebook a person named, its name their display_name.
	NamedByHand NamedBy = MetaNamedByHand
	// NamedByTablet is a notebook called by the title its tablet wrote, which has
	// no display_name.
	NamedByTablet NamedBy = "tablet"
)

// Kept is whether the namer keeps the notebook's name and describes only the rest.
func (n NamedBy) Kept() bool { return n != NamedByNamer }

// Renamable is whether a person may name the notebook.
func (n NamedBy) Renamable() bool { return n != NamedByTablet }

// NotebookMeta is a notebook as its .meta alone shows it, read without parsing
// its content file: what it is called, who named it, its description and how far
// it has been sent to its tablet. The tablet's title it falls back on is the face
// key note_title. It is read-only: the map is the .meta it was given.
type NotebookMeta map[string]string

// Name is what the notebook is called wherever it is shown: the name Sieve gave
// it, when there is one, otherwise the title its tablet wrote.
func (m NotebookMeta) Name() string { return m.name(m["note_title"]) }

// Called is Name, or UntitledNotebook when that is blank.
func (m NotebookMeta) Called() string { return m.called(m["note_title"]) }

// NamedBy is who gives the notebook its name.
func (m NotebookMeta) NamedBy() NamedBy { return NamedBy(m[MetaKeyNamedBy]) }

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
// notebook or handed naming back.
func (m NotebookMeta) Unsent() bool {
	_, seq, ok := m.Description()
	_, sent := m[MetaKeySentSeq]
	return ok && (!sent || seq > m.SentSeq())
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

// Created is when the notebook's note-header says it was created, its face's
// note_created; zero when that is not an RFC 3339 time.
func (m NotebookMeta) Created() time.Time {
	t, err := time.Parse(time.RFC3339, m["note_created"])
	if err != nil {
		return time.Time{}
	}
	return t
}

// SyncedSeq is the seq of the tablet's log the face says the notebook is synced
// to, its note_synced_seq; 0 when it says none.
func (m NotebookMeta) SyncedSeq() uint32 { return m.seq("note_synced_seq") }

// Titled is m as it shows a notebook whose tablet's title is title: a copy whose
// note_title is title, so Name and Called fall back on it.
func (m NotebookMeta) Titled(title string) NotebookMeta {
	titled := maps.Clone(m)
	if titled == nil {
		titled = NotebookMeta{}
	}
	titled["note_title"] = title
	return titled
}

// Lifted is m with note_whiteboard read from the notebook load gives when m lacks
// it: a face saved before that key was written. m itself is returned when it has
// note_whiteboard, and when load fails.
func (m NotebookMeta) Lifted(load func() (*Notebook, error)) NotebookMeta {
	if _, ok := m["note_whiteboard"]; ok {
		return m
	}
	nb, err := load()
	if err != nil {
		return m
	}
	lifted := maps.Clone(m)
	lifted["note_whiteboard"] = nb.Face()["note_whiteboard"]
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
// none or the notebook is NamedByTablet.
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

// Notebook is a notebook of Digital Ink: its own facts and its pages, each a
// block of PageKind, in order. Its facts are the map its content file holds
// beside its pages: the tablet's title, the note's header without its pages
// (note), the device, the companion, the source and how far it is synced. A page
// holds its entry's map as its attrs, its transcript among them as elements
// (SieveBlock.Elements).
//
// A notebook is a container, not a block: a sibling of Chat and Document over
// store.MetaStorable, written by its service alone, whose content file is a
// notebook's own YAML (block.NotebookCodec). It holds every page entry as
// stored, so each is written back; one whose id is not a valid UUID, is the nil
// UUID or repeats an earlier one's is not one of its Pages.
//
// Every store mutation returns a new Notebook: a Notebook is stale once it has
// been passed to NotebookService.Save.
type Notebook struct {
	storable store.MetaStorable
	facts    map[string]interface{}
	// entries are the page entries as stored, in order.
	entries []SieveBlock
	// pages are the indexes in entries of the pages.
	pages []int
}

// NewNotebook pairs a notebook's storable with its facts and its page entries,
// in order, already parsed out of its body. The facts' id is pinned to the
// storable's key. ms may be nil for a notebook not yet stored: it then has no
// uuid, .meta, version or assets, and answers its facts, pages and face.
func NewNotebook(ms store.MetaStorable, facts map[string]interface{}, pages []SieveBlock) *Notebook {
	n := &Notebook{storable: ms}
	n.Rebuild(facts, pages)
	return n
}

// UUID is the notebook's identity, and the id its facts hold; "" for a notebook
// not yet stored.
func (n *Notebook) UUID() string {
	if n.storable == nil {
		return ""
	}
	return n.storable.Key()
}

// Kind is NotebookKind.
func (n *Notebook) Kind() string { return NotebookKind }

// Title is the title the notebook's tablet wrote, its title fact; "" when it
// wrote none.
func (n *Notebook) Title() string { return n.fact("title") }

// Meta is the notebook as its .meta shows it.
func (n *Notebook) Meta() NotebookMeta {
	if n.storable == nil {
		return nil
	}
	return NotebookMeta(n.storable.Meta())
}

// Name is what the notebook is called: the name Sieve gave it, otherwise its
// Title, otherwise UntitledNotebook.
func (n *Notebook) Name() string { return n.Meta().called(n.Title()) }

// PlainName is Name without its fallback: the name Sieve gave the notebook,
// otherwise its Title, "" when it has neither (NotebookMeta.Name).
func (n *Notebook) PlainName() string { return n.Meta().name(n.Title()) }

// AIAbilities are the ability words of what an AI can do with a notebook:
// transcribe its pages, and name and summarise it.
func (n *Notebook) AIAbilities() []string { return []string{AbilityTranscribe, AbilityDescribe} }

// Summary is its description's summary (NotebookMeta.Summary).
func (n *Notebook) Summary() string { return n.Meta().Summary() }

// NamedBy is who gives the notebook its name (NotebookMeta.NamedBy).
func (n *Notebook) NamedBy() NamedBy { return n.Meta().NamedBy() }

// Description is the description its .meta holds (NotebookMeta.Description).
func (n *Notebook) Description() (NoteMetadata, uint32, bool) { return n.Meta().Description() }

// DescribedSeq is the seq its description is of (NotebookMeta.DescribedSeq).
func (n *Notebook) DescribedSeq() uint32 { return n.Meta().DescribedSeq() }

// SentSeq is the seq last sent to its tablet (NotebookMeta.SentSeq).
func (n *Notebook) SentSeq() uint32 { return n.Meta().SentSeq() }

// Unsent is whether its description is unsent (NotebookMeta.Unsent).
func (n *Notebook) Unsent() bool { return n.Meta().Unsent() }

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

// Entries are every page entry the notebook holds, in order, those Pages leaves
// out included: what its content file is written with. The slice is a copy; each
// entry shares its attrs with the notebook's.
func (n *Notebook) Entries() []SieveBlock { return append([]SieveBlock(nil), n.entries...) }

// Facts are the notebook's own facts, without its pages, as a copy of the top
// level. Its id is its uuid.
func (n *Notebook) Facts() map[string]interface{} { return maps.Clone(n.facts) }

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

// Rebuild makes facts the notebook's own facts, its id pinned to its uuid, and
// pages, in order, its whole list of page entries. facts must not hold the
// pages. The notebook keeps facts' top level and pages' slice as copies, and
// shares their values. The change is local until NotebookService.Save.
func (n *Notebook) Rebuild(facts map[string]interface{}, pages []SieveBlock) {
	n.facts = maps.Clone(facts)
	if n.facts == nil {
		n.facts = map[string]interface{}{}
	}
	if n.storable != nil {
		n.facts["id"] = n.storable.Key()
	}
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

// Face is what the notebook shows in its .meta, so a listing reads it without
// its content file: note_title, its Title; note_created, the header's created
// time (RFC 3339, "" before any header); note_pages, how many page entries it
// holds; note_whiteboard, whether one is PageBoundsUnbounded; note_device and
// note_device_id, the device's name and id; note_source, "strokes";
// note_source_id, note_companion and note_synced_seq, its provenance;
// note_type, its type property, and note_period, its period property when that
// is a YYYY-MM month, each "" otherwise; note_properties, all its properties as
// one JSON object, keys ascending, {} for none. Every one of those keys is
// written for every notebook, so a property removed leaves no stale value. A
// diary also carries MetaKeyNamedBy NamedByTablet; no other notebook carries
// MetaKeyNamedBy in its face, so the face never replaces who named it.
func (n *Notebook) Face() map[string]string {
	note, _ := n.facts["note"].(map[string]interface{})
	device, _ := n.facts["note_device"].(map[string]interface{})
	deviceName, _ := device["name"].(string)
	deviceID, _ := device["id"].(string)
	created, _ := note["created"].(string)
	props := n.properties(note)
	propsJSON, _ := json.Marshal(props)
	whiteboard := false
	for _, entry := range n.entries {
		if entry.Attrs["bounds"] == PageBoundsUnbounded {
			whiteboard = true
		}
	}
	face := map[string]string{
		"note_title":      n.Title(),
		"note_created":    created,
		"note_pages":      strconv.Itoa(len(n.entries)),
		"note_device":     deviceName,
		"note_source":     "strokes",
		"note_source_id":  n.fact("note_source_id"),
		"note_companion":  n.fact("note_companion"),
		"note_synced_seq": fmt.Sprint(n.facts["note_synced_seq"]),
		"note_whiteboard": strconv.FormatBool(whiteboard),
		"note_device_id":  deviceID,
		"note_type":       n.property(props, "type"),
		"note_period":     n.period(props),
		"note_properties": string(propsJSON),
	}
	if n.property(props, "type") == notebookDiaryType {
		face[MetaKeyNamedBy] = string(NamedByTablet)
	}
	return face
}

// Version is the store's version of the notebook's last save.
func (n *Notebook) Version() int { return metaInt(n.Meta(), "version") }

// Modified is when the notebook was last saved; zero when its .meta does not say.
func (n *Notebook) Modified() time.Time { return metaTime(n.Meta(), "modified") }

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
// through a page: its source, the tablet's log its source fact addresses, in any
// spelling ResolveAssetReference reads. None when it names no source, or one in
// another container.
func (n *Notebook) HeldAssets() []string {
	self := NewContainerAddress(n.UUID())
	addr, err := ResolveAssetReference(strings.TrimSpace(n.fact("source")), self)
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

// fact is the string fact under key; "" when it is absent or not a string.
func (n *Notebook) fact(key string) string {
	s, _ := n.facts[key].(string)
	return s
}

// properties are the note's properties as note holds them, each key with its
// string values; empty, never nil, when it holds none.
func (n *Notebook) properties(note map[string]interface{}) map[string][]string {
	held, _ := note["properties"].(map[string]interface{})
	props := map[string][]string{}
	for key, v := range held {
		list, _ := v.([]interface{})
		for _, value := range list {
			if text, ok := value.(string); ok {
				props[key] = append(props[key], text)
			}
		}
	}
	return props
}

// property is key's value in props when it holds exactly one, otherwise "".
func (n *Notebook) property(props map[string][]string, key string) string {
	if values := props[key]; len(values) == 1 {
		return values[0]
	}
	return ""
}

// period is props' period when it is a YYYY-MM month, otherwise "".
func (n *Notebook) period(props map[string][]string) string {
	period := n.property(props, "period")
	if _, err := time.Parse("2006-01", period); err != nil {
		return ""
	}
	return period
}
