package domain

import (
	"reflect"
	"strings"

	"sieve/ident"
)

// SieveBlock is a node in the unified, ordered block tree. EVERY kind — prose
// included — carries its payload in the single Attrs bag, addressed by id; kind
// is consulted only at render/serialise time. There is no per-kind payload
// field: prose's body is Attrs["content"], code's is Attrs["source"], an
// ai-block's is the element lists under Attrs["question"] and Attrs["answer"].
//
// There is no Children field: a block holds child blocks only inside its attrs,
// as Elements its kind reads (block.BlockParent), and each child is a block in
// its own right, addressed by its own id.
type SieveBlock struct {
	ID    string                 `json:"id"`
	Kind  string                 `json:"kind"`
	Attrs map[string]interface{} `json:"attrs"`
	// Aliases are additional handles this block answers to, accumulated when other
	// blocks merge into it. ID is the primary handle; a ref resolves against ID or
	// any alias.
	Aliases []string `json:"aliases,omitempty"`
}

// NewSieveBlock is the sole sanctioned way to construct a block: a block is
// GIVEN an id or it GENERATES one and never exists id-less. Pass id="" to mint
// (ident.New — ids are opaque and carry no kind); pass a known id to keep it.
// DocumentCodec.Serialize carries the runtime backstop for any path that
// bypasses this factory.
func NewSieveBlock(kind, id string, attrs map[string]interface{}) SieveBlock {
	if id == "" {
		id = ident.New()
	}
	// The invariant is TWO-SIDED: the id is mirrored into Attrs["id"]. The WYSIWYG
	// wire and the fenced serializer both read the id out of Attrs and never off
	// the ID field, so an id written to only one side drops the block on load and
	// on save. Copy-on-write, because callers pass live attrs maps.
	if attrs == nil {
		attrs = map[string]interface{}{"id": id}
	} else if existing, _ := attrs["id"].(string); existing != id {
		cloned := make(map[string]interface{}, len(attrs)+1)
		for k, v := range attrs {
			cloned[k] = v
		}
		cloned["id"] = id
		attrs = cloned
	}
	return SieveBlock{ID: id, Kind: kind, Attrs: attrs}
}

// Content is the block's authored text payload (Attrs["content"]) — a prose
// block's verbatim markdown, a web-clip's clipped text. "" when absent.
func (b SieveBlock) Content() string { return b.StringAttr("content") }

// Merge applies a patch onto this block: attrs merge additively, so a partial
// patch keeps existing keys, and aliases REPLACE the current set when the patch
// carries them (nil leaves them untouched).
func (b *SieveBlock) Merge(patch SieveBlock) {
	if b.Attrs == nil {
		b.Attrs = make(map[string]interface{}, len(patch.Attrs))
	}
	for k, v := range patch.Attrs {
		b.Attrs[k] = v
	}
	if patch.Aliases != nil {
		b.Aliases = patch.Aliases
	}
}

// StringAttr reads a string-valued attr, returning "" when the key is absent,
// nil, or not a string. It is the safe primitive the named accessors below are
// built on.
func (b SieveBlock) StringAttr(key string) string {
	s, _ := b.Attrs[key].(string)
	return s
}

// Source is the code/log/diagram authored payload (Attrs["source"]).
func (b SieveBlock) Source() string { return b.StringAttr("source") }

// Ref is the AI-chain reference list (Attrs["ref"]), comma-separated block ids.
func (b SieveBlock) Ref() string { return b.StringAttr("ref") }

// Status is the job lifecycle state (Attrs["status"]): PENDING/DISPATCHED/…
func (b SieveBlock) Status() BlockStatus { return BlockStatus(b.StringAttr("status")) }

// FaceAttr is the attrs-bag key a block's FACE lives under — the facts cached
// from whatever the block points at (title, summary, mime, bytes, cachedAt).
// Root attrs mean the POINTING; everything taken from the target sits one level
// deeper, under this key.
const FaceAttr = "cache"

// FaceString reads one fact off this block's face. "" when the block has no
// face, or nothing under key.
func (b SieveBlock) FaceString(key string) string {
	face, _ := b.Attrs[FaceAttr].(map[string]interface{})
	s, _ := face[key].(string)
	return s
}

// Attachments is this block's attachment list.
//
// An attachment is a per-turn MANIFEST ENTRY, not a block: it records one
// document an ai-block turn was handed and lives only in that turn's attrs.
func (b SieveBlock) Attachments() Attachments {
	return DecodeAttachments(b.Attrs[AttachmentsAttr])
}

// SetAttachments writes the list in canonical form. An empty list REMOVES the
// key: absent is the empty case.
func (b *SieveBlock) SetAttachments(a Attachments) {
	if b.Attrs == nil && len(a) > 0 {
		b.Attrs = map[string]interface{}{}
	}
	a.StampAttrs(b.Attrs) // a nil bag with nothing to write is a no-op
}

// assetAttrs are the attrs a block names a stored asset under, whatever its kind.
var assetAttrs = [...]string{"src", "svgAsset", "page", "asset", "uri", "image", "parsedAssetRef"}

// absoluteAssetAttrs are the attrs a block names a stored asset under only as an
// absolute sieve:// address: a code or log block keeps verbatim text in source,
// which must never read as an asset key, and a notebook page's drawing and log
// are only ever written absolute.
var absoluteAssetAttrs = [...]string{"source", "drawing", "strokes"}

// OwnHeldAssets returns the keys of the assets of document self this block's
// own attrs hold: every asset attr, read from the attrs or else the face, in any
// spelling ResolveAssetReference reads, and every absoluteAssetAttrs attr holding
// an absolute address. An asset of another document is not held. What the block's elements hold is not counted here: only its kind knows
// whether it has any.
func (b SieveBlock) OwnHeldAssets(self Address) []string {
	var out []string
	for _, k := range assetAttrs {
		ref := strings.TrimSpace(b.StringAttr(k))
		if ref == "" {
			ref = strings.TrimSpace(b.FaceString(k))
		}
		addr, err := ResolveAssetReference(ref, self)
		if err != nil || addr.Container != self.Container || addr.Leaf == "" {
			continue
		}
		out = append(out, addr.Leaf)
	}
	for _, k := range absoluteAssetAttrs {
		addr, err := ParseAddress(strings.TrimSpace(b.StringAttr(k)))
		if err != nil || addr.IsContainer() || addr.Container != self.Container {
			continue
		}
		out = append(out, addr.Leaf)
	}
	return out
}

// AnswersTo returns every handle this block resolves to — its primary ID plus
// any aliases absorbed via merges.
func (b SieveBlock) AnswersTo() []string {
	out := make([]string, 0, 1+len(b.Aliases))
	if b.ID != "" {
		out = append(out, b.ID)
	}
	return append(out, b.Aliases...)
}

// RefTokens returns this block's `ref` attr as an ordered, whitespace-trimmed,
// non-empty slice — the tokenized form of the comma-separated Ref() string, and
// the exact inverse of WithRefs.
func (b SieveBlock) RefTokens() []string {
	ref := b.Ref()
	if ref == "" {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(ref, ",") {
		r := strings.TrimSpace(raw)
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

// Clone returns a copy of b that shares no map or slice with b, at any depth:
// its Attrs and Aliases are fresh, and so is every map and slice nested in its
// attrs, its elements' attrs included. A copy can be read, marshalled or mutated
// outside the lock that guards b while b is written under it.
func (b SieveBlock) Clone() SieveBlock {
	cp := SieveBlock{ID: b.ID, Kind: b.Kind, Attrs: make(map[string]interface{}, len(b.Attrs))}
	for k, v := range b.Attrs {
		cp.Attrs[k] = attrCopy{}.of(v)
	}
	if len(b.Aliases) > 0 {
		cp.Aliases = append([]string(nil), b.Aliases...)
	}
	return cp
}

// attrCopy is the deep copy Clone makes of one attrs value, decided by the
// value's shape and never by a block's kind: a block or a list of blocks is
// cloned; any map or slice is copied with each of its values copied in turn, a
// nil one staying nil; any other value is shared.
type attrCopy struct{}

// of returns the copy of v.
func (c attrCopy) of(v any) any {
	switch val := v.(type) {
	case nil:
		return nil
	case SieveBlock:
		return val.Clone()
	case Elements:
		return Elements(c.blocks(val))
	case []SieveBlock:
		return c.blocks(val)
	case map[string]interface{}:
		if val == nil {
			return val
		}
		out := make(map[string]interface{}, len(val))
		for k, e := range val {
			out[k] = c.of(e)
		}
		return out
	case []interface{}:
		if val == nil {
			return val
		}
		out := make([]interface{}, len(val))
		for i, e := range val {
			out[i] = c.of(e)
		}
		return out
	}
	return c.reflected(reflect.ValueOf(v)).Interface()
}

// blocks clones each of blocks, keeping a nil list nil.
func (attrCopy) blocks(blocks []SieveBlock) []SieveBlock {
	if blocks == nil {
		return nil
	}
	out := make([]SieveBlock, len(blocks))
	for i, b := range blocks {
		out[i] = b.Clone()
	}
	return out
}

// reflected copies a map or slice of any other type; any other value it returns
// as it is.
func (c attrCopy) reflected(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		for it := v.MapRange(); it.Next(); {
			out.SetMapIndex(it.Key(), c.element(it.Value(), v.Type().Elem()))
		}
		return out
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(c.element(v.Index(i), v.Type().Elem()))
		}
		return out
	}
	return v
}

// element is the copy of e, one value of a map or slice whose values are of
// type of, as a value assignable to it.
func (c attrCopy) element(e reflect.Value, of reflect.Type) reflect.Value {
	copied := c.of(e.Interface())
	if copied == nil {
		return reflect.Zero(of)
	}
	return reflect.ValueOf(copied)
}

// Reidentify gives b newID on BOTH sides of the id invariant — the ID field AND
// Attrs["id"] — and is the one way to change the id of a block that already has
// one. Writing only one side drops the block on load and on save. Aliases are
// untouched.
//
// It writes IN PLACE, into the Attrs map b holds: an element renewed through the
// pointer its parent's reader returned lands in the parent's payload. A caller
// whose block shares its Attrs with a tree it must not change renews a Clone.
func (b *SieveBlock) Reidentify(newID string) {
	if b.Attrs == nil {
		b.Attrs = map[string]interface{}{}
	}
	b.ID = newID
	b.Attrs["id"] = newID
}

// WithRefs returns a copy of b whose `ref` attr is refs, in the comma-separated
// form RefTokens reads back. It writes the attr and only the attr: a caller
// rewriting a parent's element edges goes through SetElements.
func (b SieveBlock) WithRefs(refs []string) SieveBlock {
	cp := b.Clone()
	cp.Attrs["ref"] = strings.Join(refs, ",")
	return cp
}
