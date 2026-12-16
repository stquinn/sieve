package domain

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// NodeKindAsset is the Kind of a node that is an asset, in place of the block
// kind a block reports.
const NodeKindAsset = "asset"

// NodeDescriptor is what an address resolves to. It is a projection, not the
// storable itself: every source flattens its own storage into this one shape, so
// a consumer never learns which service answered.
type NodeDescriptor struct {
	URI string // the address it was resolved from
	// HeldBy is the address of the block that holds this one, in URI's
	// container and at URI's pin, when the target is a block held by another
	// (a child); empty for a top-level block and for anything that is no block.
	HeldBy  string
	ID      string // the target's identity: a document uuid, a block id or an asset key
	Kind    string // the source's own noun: "note", "buffer", a block kind, "asset"
	Title   string
	Summary string
	// Body is the resolved content; MCP get_by_uri returns it, and commands that
	// read content fetch it directly when no selection or inline text is given. Empty
	// for an asset, whose bytes are at Path.
	Body string
	// Path is where an asset's bytes are, relative to the library root; empty for
	// anything else.
	Path string
	// Root is the location enclosing the container the node is or is inside,
	// and everything that container holds (store.Storable.Root), relative to the
	// library root: the same for a container and every node in it. Empty for a
	// node no store holds.
	Root string
	// Bytes is an asset's size; zero for anything else.
	Bytes int
	// Attrs is the block's YAML map when the target is a block; nil otherwise. It
	// is shared with the source's copy of the block, so a consumer must not mutate
	// it.
	Attrs map[string]interface{}
	// Assets is every asset the container owns now, ordered by key, when the
	// address names a whole container; when it names a block, those of them the
	// block holds, its children's included; nil for an asset and for a block
	// holding none. A pin does not narrow it: assets are immutable.
	Assets []NodeAsset
}

// NodeAsset is one asset a container owns, as a node lists it. URI
// resolves to the asset itself.
type NodeAsset struct {
	URI   string `json:"uri"`   // sieve://{container}/{key}
	Key   string `json:"key"`   // the asset's file name, extension included
	Path  string `json:"path"`  // where its bytes are, relative to the library root
	Bytes int    `json:"bytes"` // its size
}

// Block is the node as the one block a session over it holds: of the node's kind,
// with its id, carrying a copy of its attrs.
func (n NodeDescriptor) Block() SieveBlock {
	return NewSieveBlock(n.Kind, n.ID, n.Attrs).Clone()
}

// NodeResolver dereferences a Sieve coordinate: address in, NodeDescriptor out.
// editor.Router implements it; every consumer that resolves addresses takes it
// by injection. ErrNodeNotFound is the dangling case.
type NodeResolver interface {
	Resolve(addr Address) (NodeDescriptor, error)
}

// NodeClaimer knows, from an address alone and without reading any store, the
// addresses only it answers. A claimed address resolves through its claimer or
// not at all.
type NodeClaimer interface {
	Claims(addr Address) bool
}

// OpenTarget is where a coordinate NAVIGATES: the container to bring up and,
// when the address qualifies one, the block to reveal inside it.
//
// It exists so that no consumer takes an address apart itself — the frontend
// holds coordinates as opaque strings and asks for one of these, leaving the
// scheme, the pin rule and the container/leaf split decided in Go.
type OpenTarget struct {
	URI     string `json:"uri"`     // the address it was derived from
	UUID    string `json:"uuid"`    // the container to open
	BlockID string `json:"blockId"` // the block to reveal inside it; empty for a whole container
	Kind    string `json:"kind"`    // the container's own noun: "note", "buffer", a block kind
	Title   string `json:"title"`
}

// Opened is what came of the desktop opening an address. Tab is the session's
// active tab when the address named a container, or a leaf inside one, and that
// container's tab was opened; nil when the address was handed to the system (a
// web page to the browser, an asset's file to its handler). Leaf is the block
// uuid or alias, as the address spelled it, for the container's lens to reveal;
// "" for the whole container.
type Opened struct {
	Tab  *Tab   `json:"tab"`
	Leaf string `json:"leaf"`
}

// Candidate is one hit of a search, and the one hit type every consumer reads:
// what the picker, the sidebar, the quick switcher and MCP show, and what an
// accepted mention persists. A source may only offer what it can also
// dereference.
//
// Summary and Detail are different sentences and neither substitutes for the
// other: Detail disambiguates (folder · match snippet) and is discarded once a
// candidate is picked, while Summary is the target's own description and is what
// an accepted mention persists into the block it mints.
type Candidate struct {
	URI     string `json:"uri"`     // sieve://{container}
	Title   string `json:"title"`   // what the picker shows / the @token echoes
	Kind    string `json:"kind"`    // the source's own noun: "note", "buffer", a block kind; what a consumer picks an icon from
	Detail  string `json:"detail"`  // folder / snippet — how duplicate titles are told apart
	Summary string `json:"summary"` // the target's own one-liner; seeds a minted reference's face
	// Type is what the target is within its kind when its source says: a Digital Note's type
	// property, diary for a chunk of a diary. Empty when its source says nothing.
	Type string `json:"type,omitempty"`
	// Folder is the folder the target is filed in; empty at the library root and
	// for anything not filed.
	Folder string `json:"folder,omitempty"`
	// Tags are the target's tags or keywords.
	Tags []string `json:"tags,omitempty"`
	// Modified is when the target last changed, RFC 3339; empty when its source
	// does not know.
	Modified string `json:"modified,omitempty"`
	// Matched is the fields the search's terms were found in; empty when the
	// search had no terms.
	Matched SearchFields `json:"matched,omitempty"`
	// At is the address of the place inside the target where the search's terms
	// were found, such as a notebook's page; empty when the hit is the target as
	// a whole. URI stays the target's.
	At string `json:"at,omitempty"`
}

// Container is the uuid of the container the candidate's address names, or
// empty when the address does not parse.
func (c Candidate) Container() string {
	addr, err := ParseAddress(c.URI)
	if err != nil {
		return ""
	}
	return addr.Container
}

// SearchField is one face of a thing that a search's terms are matched against.
type SearchField string

const (
	SearchName    SearchField = "NAME"    // what the thing is called
	SearchSummary SearchField = "SUMMARY" // its own one-line description
	SearchTags    SearchField = "TAGS"    // its tags or keywords
	SearchContent SearchField = "CONTENT" // what it holds
)

// searchFieldOrder is the order a hit's Matched lists its fields in.
var searchFieldOrder = [...]SearchField{SearchName, SearchSummary, SearchTags, SearchContent}

// SearchFields is a set of SearchField.
type SearchFields []SearchField

// Has reports whether field is in the set.
func (f SearchFields) Has(field SearchField) bool {
	for _, have := range f {
		if have == field {
			return true
		}
	}
	return false
}

// BlockText is the searchable text of one top-level block of a container: a
// document's block, a chat's exchange or a notebook's page. Block is its id;
// Text is the reading of every block it is or holds, joined by newlines.
type BlockText struct {
	Block string
	Text  string
}

// SearchCriteria is what one search asks for. A source answers for the fields
// its kind has and ignores the rest.
type SearchCriteria struct {
	// Terms is the free text, matched case-insensitively as one substring. Blank
	// asks for everything a source holds, still subject to every filter below.
	Terms string
	// Fields is what Terms are matched against. With Terms given and no field
	// named, nothing matches.
	Fields SearchFields
	// Kinds names the source nouns to include ("note", "buffer", a block kind);
	// none named includes every kind.
	Kinds []string
	// DurableOnly leaves out anything that has not proven durable. Whether a hit
	// is durable is a fact its source knows about it.
	DurableOnly bool
	// Folder keeps only what is filed in that folder or beneath it, compared
	// case-insensitively; anything with no folder is left out when one is given.
	Folder string
	// Limit caps the hits in total, across every source, applied after Rank; zero
	// or less is no cap. A source ignores it and offers every hit.
	Limit int
}

// Includes reports whether a thing of kind, durable or not, is one this search
// asks for.
func (c SearchCriteria) Includes(kind string, durable bool) bool {
	if c.DurableOnly && !durable {
		return false
	}
	if len(c.Kinds) == 0 {
		return true
	}
	for _, k := range c.Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// InFolder reports whether a thing filed in folder ("" for none) passes the
// folder filter.
func (c SearchCriteria) InFolder(folder string) bool {
	want := strings.ToLower(strings.Trim(strings.TrimSpace(c.Folder), "/"))
	if want == "" {
		return true
	}
	have := strings.ToLower(strings.Trim(folder, "/"))
	return have == want || strings.HasPrefix(have, want+"/")
}

// FirstHolding returns the first of texts whose text holds Terms, compared
// case-insensitively; false when none does or Terms are blank.
func (c SearchCriteria) FirstHolding(texts []BlockText) (BlockText, bool) {
	terms := strings.ToLower(strings.TrimSpace(c.Terms))
	if terms == "" {
		return BlockText{}, false
	}
	for _, text := range texts {
		if strings.Contains(strings.ToLower(text.Text), terms) {
			return text, true
		}
	}
	return BlockText{}, false
}

// Rank orders hits best first, whatever their kind. A hit ranks by the best
// field its terms matched: a name that is the terms, then one that starts with
// them, then one that holds them; then content; then summary; then tags. Within
// a rank the most recently modified is first and a hit with no Modified is
// last. Hits modified in the same second keep a fixed order, the greater URI
// first, which for a uuid Sieve mints (UUIDv7) is the one minted later. A hit
// that matched nothing (blank terms) ranks by recency alone. The name
// comparison reads Title, compared case-insensitively.
func (c SearchCriteria) Rank(hits []Candidate) {
	type ranked struct {
		hit      Candidate
		rank     int
		modified time.Time // zero when unknown, which sorts last
	}
	keyed := make([]ranked, len(hits))
	for i, h := range hits {
		modified, _ := time.Parse(time.RFC3339, h.Modified)
		keyed[i] = ranked{hit: h, rank: c.rank(h), modified: modified}
	}
	slices.SortStableFunc(keyed, func(a, b ranked) int {
		if d := cmp.Compare(a.rank, b.rank); d != 0 {
			return d
		}
		if d := b.modified.Compare(a.modified); d != 0 {
			return d
		}
		return cmp.Compare(b.hit.URI, a.hit.URI)
	})
	for i, k := range keyed {
		hits[i] = k.hit
	}
}

// rank is h's place in Rank's order of fields, lowest best.
func (c SearchCriteria) rank(h Candidate) int {
	switch {
	case h.Matched.Has(SearchName):
		terms := strings.ToLower(strings.TrimSpace(c.Terms))
		name := strings.ToLower(strings.TrimSpace(h.Title))
		switch {
		case name == terms:
			return 0
		case strings.HasPrefix(name, terms):
			return 1
		}
		return 2
	case h.Matched.Has(SearchContent):
		return 3
	case h.Matched.Has(SearchSummary):
		return 4
	case h.Matched.Has(SearchTags):
		return 5
	}
	return 6
}

// Cut is the first Limit of hits; all of them when Limit is zero or less.
func (c SearchCriteria) Cut(hits []Candidate) []Candidate {
	if c.Limit > 0 && len(hits) > c.Limit {
		return hits[:c.Limit]
	}
	return hits
}

// Match matches Terms against a thing's faces: each field the thing has, with
// the values it holds there; a field it lacks is absent from faces. It reports
// the fields the terms were found in and whether the thing is a hit. With blank
// Terms every thing is a hit and nothing is matched.
func (c SearchCriteria) Match(faces map[SearchField][]string) (SearchFields, bool) {
	terms := strings.ToLower(strings.TrimSpace(c.Terms))
	if terms == "" {
		return nil, true
	}
	var matched SearchFields
	for _, field := range searchFieldOrder {
		if !c.Fields.Has(field) {
			continue
		}
		for _, value := range faces[field] {
			if strings.Contains(strings.ToLower(value), terms) {
				matched = append(matched, field)
				break
			}
		}
	}
	return matched, len(matched) > 0
}

// Snippet is body cut to the first place Terms are found in it, with thirty bytes either side, on one
// line, and "..." where it was cut; body's start when Terms are not in it.
func (c SearchCriteria) Snippet(body string) string {
	terms := strings.ToLower(strings.TrimSpace(c.Terms))
	idx := strings.Index(strings.ToLower(body), terms)
	start := max(0, min(len(body), idx-30))
	end := min(len(body), max(idx, 0)+len(terms)+30)
	snippet := strings.ReplaceAll(body[start:end], "\n", " ")
	if start > 0 {
		snippet = "..." + snippet
	}
	if end < len(body) {
		snippet += "..."
	}
	return strings.TrimSpace(snippet)
}

// SearchService finds things: the consumer says what it wants through the
// criteria and reads every hit as a Candidate. editor.Router implements it;
// every consumer that finds things takes it by injection.
type SearchService interface {
	Search(criteria SearchCriteria) []Candidate
}

// ErrNodeNotFound is the dangling case: a well-formed address no source holds —
// deleted, a version nobody wrote, or in an address space this source does not
// answer for. Any document resolves, filed or not. Dangling is a NORMAL state,
// not a failure: callers
// render the cached title and carry on.
var ErrNodeNotFound = errors.New("node: address resolves to nothing")
