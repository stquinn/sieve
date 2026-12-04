package block

import (
	"fmt"
	"maps"

	"sieve/sieve/domain"
	"sieve/sieve/fencedblock"
)

// The keys of a notebook's content file that are not facts of its own.
const (
	notebookKindKey  = "kind"
	notebookNoteKey  = "note"
	notebookPagesKey = "pages"
)

// NotebookCodec reads and writes a notebook's content file. The file is a kind
// line, `kind: digital-note`, then one YAML map: the notebook's own facts, with
// its page entries in order as the list under note.pages, each the map of one
// page, its transcript a list of elements. The map is written and read by the
// YAML writer and reader the fenced form uses (fencedblock.SerializeYaml,
// fencedblock.DeserializeYaml), so a file read and written again unchanged is
// the same bytes.
//
//	kind: digital-note
//	id: 019a0000-…
//	note:
//	    created: "2023-11-14T22:13:20Z"
//	    pageAspect: 0.75
//	    pages:
//	        - bounds: fixed
//	          id: 019a0000-…
//	          template: null
//	    template: null
//	note_synced_seq: 4
//	title: Kitchen
type NotebookCodec struct{}

// NewNotebookCodec builds the codec.
func NewNotebookCodec() *NotebookCodec { return &NotebookCodec{} }

// Encode writes facts and pages, in order, as a notebook's content file: each
// page's attrs are its entry under note.pages, the list written empty when there
// are no pages. A fact named kind, a page that is not of domain.PageKind, and
// pages beside a note fact that is not a map are refused, and nothing is
// written. facts and pages are not changed.
func (c *NotebookCodec) Encode(facts map[string]interface{}, pages []domain.SieveBlock) ([]byte, error) {
	if _, clash := facts[notebookKindKey]; clash {
		return nil, fmt.Errorf("notebook codec: fact %q is reserved", notebookKindKey)
	}
	entries := make([]interface{}, 0, len(pages))
	for _, page := range pages {
		if page.Kind != domain.PageKind {
			return nil, fmt.Errorf("notebook codec: page %s is a %q, not an %s", page.ID, page.Kind, domain.PageKind)
		}
		entry := page.Attrs
		if entry == nil {
			entry = map[string]interface{}{}
		}
		entries = append(entries, entry)
	}
	whole := maps.Clone(facts)
	if whole == nil {
		whole = map[string]interface{}{}
	}
	held, present := whole[notebookNoteKey]
	note, isMap := held.(map[string]interface{})
	switch {
	case isMap:
		note = maps.Clone(note)
	case present && len(entries) > 0:
		return nil, fmt.Errorf("notebook codec: fact %q is not a map, and %d pages go in it", notebookNoteKey, len(entries))
	case !present:
		note = map[string]interface{}{}
	}
	if note != nil {
		note[notebookPagesKey] = entries
		whole[notebookNoteKey] = note
	}
	written, err := fencedblock.SerializeYaml(whole)
	if err != nil {
		return nil, fmt.Errorf("notebook codec: serialize: %w", err)
	}
	return []byte(notebookKindKey + ": " + domain.NotebookKind + "\n" + written + "\n"), nil
}

// Decode reads a notebook's content file into its own facts, without the kind
// line and without note.pages, and its page entries in order, each a block of
// domain.PageKind holding its entry's map as its attrs and the entry's id, as
// written, as its ID. A body that will not parse, one whose kind is not
// domain.NotebookKind, pages that are not a list and an entry that is not a map
// are each refused.
func (c *NotebookCodec) Decode(body []byte) (map[string]interface{}, []domain.SieveBlock, error) {
	whole, err := fencedblock.DeserializeYaml(string(body))
	if err != nil {
		return nil, nil, fmt.Errorf("notebook codec: parse: %w", err)
	}
	if kind, _ := whole[notebookKindKey].(string); kind != domain.NotebookKind {
		return nil, nil, fmt.Errorf("notebook codec: body names kind %q, not %s", kind, domain.NotebookKind)
	}
	delete(whole, notebookKindKey)
	note, ok := whole[notebookNoteKey].(map[string]interface{})
	if !ok {
		return whole, nil, nil
	}
	held := note[notebookPagesKey]
	note = maps.Clone(note)
	delete(note, notebookPagesKey)
	whole[notebookNoteKey] = note
	if held == nil {
		return whole, nil, nil
	}
	list, ok := held.([]interface{})
	if !ok {
		return nil, nil, fmt.Errorf("notebook codec: %s.%s is not a list", notebookNoteKey, notebookPagesKey)
	}
	pages := make([]domain.SieveBlock, 0, len(list))
	for i, item := range list {
		entry, ok := item.(map[string]interface{})
		if !ok {
			return nil, nil, fmt.Errorf("notebook codec: page entry %d is not a map", i)
		}
		id, _ := entry["id"].(string)
		pages = append(pages, domain.SieveBlock{ID: id, Kind: domain.PageKind, Attrs: entry})
	}
	return whole, pages, nil
}
