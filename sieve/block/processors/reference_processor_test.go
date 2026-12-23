package processors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// fakeNodes stands in for editor.Router. The port is one method, so the whole
// resolver is a map plus the two refusals the contract names.
type fakeNodes struct {
	nodes map[string]domain.NodeDescriptor
	err   error
}

func (f fakeNodes) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	if f.err != nil {
		return domain.NodeDescriptor{}, f.err
	}
	n, ok := f.nodes[addr.String()]
	if !ok {
		return domain.NodeDescriptor{}, domain.ErrNodeNotFound
	}
	return n, nil
}

// fakeAssets stands in for AssetService. Only the read half is exercised — the
// reference kind never writes an asset through this port (the drop path saves it
// before the block is created, exactly as smart-image's does).
type fakeAssets struct {
	files map[string][]byte
}

func (f fakeAssets) Save(string, string, []byte) (*domain.ImageAsset, error) {
	return nil, errors.New("fakeAssets: Save is not part of this kind's job")
}

func (f fakeAssets) Mint(string, string, []byte) (string, error) {
	return "", errors.New("fakeAssets: Mint is not part of this kind's job")
}

func (f fakeAssets) OwnedKeys(string) ([]string, error) { return nil, nil }

func (f fakeAssets) Delete(string, string) error { return nil }

func (f fakeAssets) PageAssetAddress(string, string) string { return "" }

func (f fakeAssets) ServeAssetData(docUUID, filename string) ([]byte, error) {
	if b, ok := f.files[docUUID+"/"+filename]; ok {
		return b, nil
	}
	return nil, fmt.Errorf("asset not found: %s/%s", docUUID, filename)
}

func TestReferenceProcessor_InitAttrs_defaults(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	attrs := p.InitAttrs("at-0001", nil)

	if attrs["id"] != "at-0001" {
		t.Errorf("id: got %v, want at-0001", attrs["id"])
	}
	// No address ⇒ no job ⇒ born COMPLETE (mirrors DescribeJob==nil).
	if attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status: got %v, want COMPLETE for an addressless block", attrs["status"])
	}
	for _, field := range []string{
		"uri", "rel", "displayAs",
		"status", "error", "createdAt", "completedAt", "supportsEmbedding",
	} {
		if _, ok := attrs[field]; !ok {
			t.Errorf("InitAttrs must declare field %q", field)
		}
	}
	// The face lives under `cache`, never at root: root attrs describe the
	// POINTING, the cache describes the POINTED-AT.
	for _, field := range []string{"title", "summary", "bytes", "mime"} {
		if _, ok := attrs[field]; ok {
			t.Errorf("face attr %q must not exist at root — it belongs under cache", field)
		}
	}
	// An empty face is an ABSENT cache, not an empty map: nothing serialises noise.
	if _, ok := attrs["cache"]; ok {
		t.Error("a faceless block must not carry a cache key")
	}
	// src is GONE: a held file's location is its uri like everything else's.
	if _, ok := attrs["src"]; ok {
		t.Error("a reference has ONE address attr; src must not exist")
	}
	// targetKind is GONE: it was MediaType(mime).Family(), stored a second time.
	if _, ok := attrs["targetKind"]; ok {
		t.Error("targetKind must not exist — the noun is derived from mime")
	}
	if attrs["createdAt"] == "" || attrs["createdAt"] == nil {
		t.Error("createdAt must be set")
	}
}

func TestReferenceProcessor_InitAttrs_idNotOverridable(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	attrs := p.InitAttrs("at-0002", map[string]interface{}{"id": "injected"})
	if attrs["id"] != "at-0002" {
		t.Error("id must not be overridable")
	}
}

// A bare coordinate is all a paste of an address carries, so there IS work to do
// and the block is born PENDING.
func TestReferenceProcessor_InitAttrs_unfacedAddressMeansPending(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	attrs := p.InitAttrs(ident.New(), map[string]interface{}{"uri": "sieve://" + ident.New()})
	if attrs["status"] != string(domain.BlockStatusPending) {
		t.Errorf("status: got %v, want PENDING", attrs["status"])
	}
}

// refFace digs the cache map out of a block's attrs, failing the test when the
// block has none.
func refFace(t *testing.T, attrs map[string]interface{}) map[string]interface{} {
	t.Helper()
	face, ok := attrs["cache"].(map[string]interface{})
	if !ok {
		t.Fatalf("attrs carry no cache map: %#v", attrs)
	}
	return face
}

// The gestures that already KNOW what they are naming — a drop, an accepted @
// mention — seed the face at mint, and a block whose face is filled has nothing
// to resolve. cache.mime is what says so: every reference ends up carrying one.
func TestReferenceProcessor_InitAttrs_aSeededFaceIsBornComplete(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	for _, tc := range []struct {
		name     string
		override map[string]interface{}
	}{
		{"a mentioned note", map[string]interface{}{
			"uri":   "sieve://" + ident.New(),
			"cache": map[string]interface{}{"title": "Auth Design", "mime": "sieve/note"},
		}},
		{"a dropped file", map[string]interface{}{
			"uri":   domain.NewLeafAddress(ident.New(), "swagger.yml").String(),
			"cache": map[string]interface{}{"title": "swagger.yml", "mime": "text/yaml", "bytes": "42"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs := p.InitAttrs(ident.New(), tc.override)
			if attrs["status"] != string(domain.BlockStatusComplete) {
				t.Errorf("status: got %v, want COMPLETE — the face is already filled", attrs["status"])
			}
			// A COMPLETE block with no completedAt is self-contradictory on disk.
			if ts, _ := attrs["completedAt"].(string); ts == "" {
				t.Error("a born-COMPLETE block must be stamped with completedAt")
			}
			// A face seeded at mint is dated at mint.
			if ts, _ := refFace(t, attrs)["cachedAt"].(string); ts == "" {
				t.Error("a seeded face must be stamped with cachedAt")
			}
		})
	}
}

// The face is filled ONCE and never re-armed: a copied reference pastes what it
// already knew rather than resolving afresh.
func TestReferenceProcessor_InitAttrs_pastedFaceIsNotReArmed(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	attrs := p.InitAttrs(ident.New(), map[string]interface{}{
		"uri":   "sieve://" + ident.New(),
		"cache": map[string]interface{}{"title": "Auth Design", "mime": "sieve/note"},
	})
	if attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status: got %v, want COMPLETE", attrs["status"])
	}
	if refFace(t, attrs)["title"] != "Auth Design" {
		t.Errorf("the cached face still seeds the block; got %v", attrs["cache"])
	}
}

// The legacy wire shape — face attrs at root — folds under cache at the same
// gate. A caller that has not learned the cache shape still mints a correct
// block, and the fold is what keeps root attrs meaning THE POINTING.
func TestReferenceProcessor_InitAttrs_foldsLegacyFaceOverrides(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	attrs := p.InitAttrs(ident.New(), map[string]interface{}{
		"uri":   "sieve://" + ident.New(),
		"title": "Auth Design", "mime": "sieve/note", "summary": "Token rotation",
	})
	face := refFace(t, attrs)
	if face["title"] != "Auth Design" || face["mime"] != "sieve/note" || face["summary"] != "Token rotation" {
		t.Errorf("legacy face overrides must fold under cache; got %#v", face)
	}
	for _, field := range []string{"title", "summary", "mime"} {
		if _, ok := attrs[field]; ok {
			t.Errorf("folded attr %q must leave the root", field)
		}
	}
	if attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("a legacy-seeded face is still born COMPLETE; got %v", attrs["status"])
	}
}

func TestReferenceProcessor_Mode(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	if p.Mode() != block.BlockModeBlock {
		t.Errorf("Mode: got %v, want block", p.Mode())
	}
}

// A pasted coordinate is claimed as a TRANSFORM, mirroring how web-clip claims a
// pasted link. Recognition goes through domain.ParseAddress — never a prefix test
// — so only the forms the grammar actually produces are claimed, and only the
// container grain, which is all the picker offers. A leaf address of a non-image
// asset is claimed for a placement only, so a pasted one stays text.
func TestReferenceProcessor_IsSupportedContent(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	uuid := ident.New()
	cases := []struct {
		name    string
		entries []block.ContentEntry
		want    []block.Action
	}{
		{
			name:    "container coordinate",
			entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "sieve://" + uuid}},
			want:    []block.Action{block.ActionTransform},
		},
		{
			name:    "surrounding whitespace does not disqualify it",
			entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "  sieve://" + uuid + "\n"}},
			want:    []block.Action{block.ActionTransform},
		},
		{
			name:    "leaf coordinate: placed, never pasted",
			entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "sieve://" + uuid + "/" + ident.New()}},
			want:    []block.Action{block.ActionPlace},
		},
		{
			name:    "a file's address: placed, never pasted",
			entries: []block.ContentEntry{{MIMEType: "text/uri-list", Content: "sieve://" + uuid + "/plan.pdf"}},
			want:    []block.Action{block.ActionPlace},
		},
		{
			// smart-image claims image addresses; claiming them here too would make
			// which kind wins a matter of registration order.
			name:    "an image's address belongs to smart-image",
			entries: []block.ContentEntry{{MIMEType: "text/uri-list", Content: "sieve://" + uuid + "/holiday.png"}},
			want:    nil,
		},
		{
			name:    "a non-uuid authority is not a coordinate",
			entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "sieve://auth-design"}},
			want:    nil,
		},
		{
			// The reference kind is sieve-only, and a pasted link is web-clip's: claiming
			// it here would make which kind wins a matter of registration order.
			name:    "a pasted link belongs to web-clip",
			entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "https://example.com"}},
			want:    nil,
		},
		{
			name:    "plain prose",
			entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "no coordinate here"}},
			want:    nil,
		},
		{
			name:    "copied reference round-trips",
			entries: []block.ContentEntry{{MIMEType: "sieve/reference", Content: `{"uri":"sieve://` + uuid + `"}`}},
			want:    []block.Action{block.ActionPaste, block.ActionExtract},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := p.IsSupportedContent(tc.entries)
			for _, a := range []block.Action{block.ActionPaste, block.ActionPlace, block.ActionExtract, block.ActionTransform} {
				want := false
				for _, w := range tc.want {
					want = want || w == a
				}
				if got.Has(a) != want {
					t.Errorf("action %q: got %v, want %v (offer %+v)", a, got.Has(a), want, got.Actions)
				}
			}
		})
	}
}

// Transform stores the CANONICAL spelling of the address, not the pasted string:
// the parse is the only reader of the grammar, so a stray newline never becomes
// half of an attr that later fails to resolve.
func TestReferenceProcessor_Transform_canonicalisesTheCoordinate(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	uuid := ident.New()
	overrides := p.Transform(
		[]block.ContentEntry{{MIMEType: "text/plain", Content: " sieve://" + uuid + " \n"}},
		"doc-uuid", "at-1", block.ActionTransform)
	if overrides == nil {
		t.Fatal("Transform declined a container coordinate")
	}
	if overrides["uri"] != "sieve://"+uuid {
		t.Errorf("uri: got %v, want sieve://%s", overrides["uri"], uuid)
	}
	// Nothing has read the target yet, so nothing may claim to know what it is.
	if overrides["cache"] != nil {
		t.Errorf("a bare coordinate seeds no face; got cache %v", overrides["cache"])
	}
}

func TestReferenceProcessor_Transform_declinesNonCoordinates(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	if o := p.Transform([]block.ContentEntry{{MIMEType: "text/plain", Content: "https://example.com"}}, "u", "at-1", block.ActionTransform); o != nil {
		t.Errorf("Transform must decline a plain link; got %v", o)
	}
}

// ── DescribeJob: one path, no scheme knowledge ───────────────────────────────

func TestReferenceProcessor_DescribeJob_noAddressNoJob(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{}, Assets: fakeAssets{}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri": "", "status": string(domain.BlockStatusComplete),
	}}
	if job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "u", Block: blk}); job != nil {
		t.Errorf("an addressless reference must return a nil job, got %+v", job)
	}
}

// The describes-a-job predicate and the complete-vs-pending predicate are the
// same method, so a block born COMPLETE never describes work nothing dispatches.
func TestReferenceProcessor_DescribeJob_aFilledFaceDescribesNoJob(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: p.InitAttrs("at-1", map[string]interface{}{
		"uri":   "sieve://" + ident.New(),
		"cache": map[string]interface{}{"title": "Auth Design", "mime": "sieve/note"},
	})}
	if job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "u", Block: blk}); job != nil {
		t.Errorf("a block born COMPLETE must describe no job; got %+v", job)
	}
}

func TestReferenceProcessor_DescribeJob_resolvesACoordinate(t *testing.T) {
	uuid := ident.New()
	uri := "sieve://" + uuid
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: uuid, Kind: "note", Title: "Auth Design", Summary: "Token rotation and session binding"},
	}}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri": uri, "status": string(domain.BlockStatusPending),
	}}

	job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "doc", Block: blk})
	if job == nil {
		t.Fatal("an unfaced uri must produce a resolve job")
	}
	if job.Category != block.CategoryDefault {
		t.Errorf("category: got %q, want %q — resolving is not AI work", job.Category, block.CategoryDefault)
	}
	if job.Label == "" {
		t.Error("a returned job MUST carry a non-empty label")
	}
	res, err := job.Job.Run()
	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	job.Apply(res, blk)

	face := refFace(t, blk.Attrs)
	if face["title"] != "Auth Design" {
		t.Errorf("cache.title: got %v, want Auth Design", face["title"])
	}
	// A pointer's mime names Sieve's own space: this block points at a note, it
	// does not hold one.
	if face["mime"] != "sieve/note" {
		t.Errorf("cache.mime: got %v, want sieve/note", face["mime"])
	}
	if face["summary"] != "Token rotation and session binding" {
		t.Errorf("cache.summary: got %v", face["summary"])
	}
	// The cache is STAMPED: what was taken from the target says when it was taken.
	if ts, _ := face["cachedAt"].(string); ts == "" {
		t.Error("a resolve must stamp cachedAt into the cache")
	}
	// The fold's whole point: nothing the resolve learned lands at root.
	for _, field := range []string{"title", "summary", "mime"} {
		if _, ok := blk.Attrs[field]; ok {
			t.Errorf("resolve wrote face attr %q to root — it belongs under cache", field)
		}
	}
	if blk.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status: got %v, want COMPLETE", blk.Attrs["status"])
	}
	if blk.Attrs["completedAt"] == "" || blk.Attrs["completedAt"] == nil {
		t.Error("completedAt must be set on success")
	}
	if blk.Attrs["error"] != "" {
		t.Errorf("a resolved reference carries no error; got %v", blk.Attrs["error"])
	}
}

// A uri that is not a Sieve coordinate DANGLES rather than failing: no retry can
// make it parse, so the block settles and says so on its own face instead of
// sitting in ERROR forever. The reference kind is sieve-only — an https uri here
// is a malformed reference, and web pages belong to web-clip.
func TestReferenceProcessor_DescribeJob_aNonCoordinateDangles(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri":    "https://example.com/spec",
		"cache":  map[string]interface{}{"title": "The Spec"},
		"status": string(domain.BlockStatusPending),
	}}
	job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "doc", Block: blk})
	if job == nil {
		t.Fatal("an unfaced uri must produce a resolve job whatever it says")
	}
	res, err := job.Job.Run()
	if err != nil {
		t.Fatalf("a malformed address must not fail the job; got %v", err)
	}
	job.Apply(res, blk)

	if blk.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status: got %v, want COMPLETE", blk.Attrs["status"])
	}
	if e, _ := blk.Attrs["error"].(string); !strings.Contains(e, "not a Sieve coordinate") {
		t.Errorf("error must say the uri is not a coordinate; got %q", e)
	}
	if refFace(t, blk.Attrs)["title"] != "The Spec" {
		t.Errorf("the cached face survives; got %v", blk.Attrs["cache"])
	}
}

// Dangling is a NORMAL state, not a job failure: the resolve completed and what
// it found was nothing. The block settles COMPLETE, keeps the cached face, and
// records the dangling fact in `error` — the pair the chip's --missing modifier
// reads. ERROR stays reserved for "the job broke".
func TestReferenceProcessor_DescribeJob_danglingIsNotAFailure(t *testing.T) {
	uri := "sieve://" + ident.New()
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{nodes: map[string]domain.NodeDescriptor{}}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri":    uri,
		"cache":  map[string]interface{}{"title": "Deleted Note"},
		"status": string(domain.BlockStatusPending),
	}}
	job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "doc", Block: blk})
	res, err := job.Job.Run()
	if err != nil {
		t.Fatalf("a dangling address must not fail the job; got %v", err)
	}
	job.Apply(res, blk)

	if blk.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status: got %v, want COMPLETE for a dangling reference", blk.Attrs["status"])
	}
	if e, _ := blk.Attrs["error"].(string); e == "" {
		t.Error("a dangling reference must record why it is missing")
	}
	if refFace(t, blk.Attrs)["title"] != "Deleted Note" {
		t.Errorf("the cached face survives a dangling resolve; got %v", blk.Attrs["cache"])
	}
}

// A resolver that BREAKS is a real job failure — an unreadable library may well
// answer on a retry, and the framework's error path is what says so. Only the two
// "nothing is there" cases dangle.
func TestReferenceProcessor_DescribeJob_aBrokenResolverFailsTheJob(t *testing.T) {
	boom := errors.New("library is unreadable")
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{err: boom}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri": "sieve://" + ident.New(), "status": string(domain.BlockStatusPending),
	}}
	job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "doc", Block: blk})
	if _, err := job.Job.Run(); !errors.Is(err, boom) {
		t.Errorf("Work must surface a broken resolver as a job error; got %v", err)
	}
}

// ── BuildContext ──────────────────────────────────────────────────────────────

// A held file is named by its BARE KEY and addressed by the coordinate it
// already carries.
func TestReferenceProcessor_BuildContext_heldFile(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	docUUID := ident.New()
	uri := domain.NewLeafAddress(docUUID, "at-1.yml").String()
	blk := domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri": uri,
		"cache": map[string]interface{}{
			"mime": "text/yaml", "bytes": "421888", "summary": "openapi: 3.0.0",
		},
	}}
	ctx := p.BuildContext(blk, block.NewDocView(docUUID, nil, newTestRegistry()), map[string]bool{})
	if ctx.IsEmpty() {
		t.Fatal("a held file must contribute context")
	}
	got := ctx.String()
	for _, want := range []string{
		"Reference: at-1.yml",
		uri,
		"yaml · 412 KB",
		"openapi: 3.0.0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("context must state %q; got:\n%s", want, got)
		}
	}
}

// The File tag is the path that OPENS, listed first, and every case turns on two
// questions: does a file exist behind this reference at all (the face answers,
// never the address), and is it in the asking document's own directory.
//
// A blank is an ABSENT tag, not an empty one (AIContext.String drops it), which
// is the right answer whenever no openable path can be stated.
func TestReferenceProcessor_BuildContext_fileTag(t *testing.T) {
	askingUUID := ident.New()
	const blockLeaf = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c02"

	cases := []struct {
		name  string
		attrs map[string]interface{}
		want  string // "" = no File tag at all
	}{
		{
			name: "its own container's file is the bare key, never the dropped filename",
			attrs: map[string]interface{}{
				"uri":   domain.NewLeafAddress(askingUUID, "at-1.yml").String(),
				"cache": map[string]interface{}{"title": "swagger.yml", "mime": "text/yaml"},
			},
			want: "at-1.yml",
		},
		{
			name: "another container's file names nothing",
			attrs: map[string]interface{}{
				"uri":   domain.NewLeafAddress(ident.New(), "at-1.yml").String(),
				"cache": map[string]interface{}{"mime": "text/yaml"},
			},
		},
		{
			name: "a pointer has no file behind it",
			attrs: map[string]interface{}{
				"uri":   "sieve://" + ident.New(),
				"cache": map[string]interface{}{"title": "Auth Design", "mime": "sieve/note"},
			},
		},
		{
			// A pointer at a leaf spells its address exactly as a held file does, so
			// the face is the only thing that may decide there is a file to name — a
			// block id is not a filename.
			name: "a pointer at a leaf has no file behind it either",
			attrs: map[string]interface{}{
				"uri":   domain.NewLeafAddress(ident.New(), blockLeaf).String(),
				"cache": map[string]interface{}{"title": "The retry loop", "mime": "sieve/code"},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			blk := domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: c.attrs}
			got := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry()).BuildContext(blk, block.NewDocView(askingUUID, nil, newTestRegistry()), map[string]bool{}).String()
			if c.want == "" {
				if strings.Contains(got, "File:") {
					t.Errorf("no openable path exists, so no File tag may appear; got:\n%s", got)
				}
				return
			}
			file := strings.Index(got, `File: "`+c.want+`"`)
			if file < 0 {
				t.Fatalf("File tag must state %q; got:\n%s", c.want, got)
			}
			if addr := strings.Index(got, "Address:"); addr < file {
				t.Errorf("File tag must precede Address; got:\n%s", got)
			}
		})
	}
}

// A pointer contributes the SAME three facts — which is why holding and pointing
// are one kind. The noun comes off the one mime attr, not a second one.
func TestReferenceProcessor_BuildContext_pointer(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	uri := "sieve://" + ident.New()
	blk := domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
		"uri": uri,
		"cache": map[string]interface{}{
			"title": "Auth Design", "mime": "sieve/note",
			"summary": "Token rotation and session binding",
		},
	}}
	got := p.BuildContext(blk, block.NewDocView(ident.New(), nil, newTestRegistry()), map[string]bool{}).String()
	for _, want := range []string{
		"Reference: Auth Design",
		uri,
		"note",
		"Token rotation and session binding",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("context must state %q; got:\n%s", want, got)
		}
	}
}

// A quote's text is what the reader quoted, so the resolve that refreshes the
// rest of the face leaves it as it was.
func TestReferenceProcessor_DescribeJob_aResolveLeavesTheQuoteAlone(t *testing.T) {
	uri := "sieve://" + ident.New() + "/" + ident.New()
	p := NewReferenceProcessor(block.BlockServices{Nodes: fakeNodes{nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, Kind: "ai-block", Title: "Why does it panic?", Summary: "It panics because the scanner trims"},
	}}}, block.NewRegistry())
	blk := &domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: p.InitAttrs("at-1", map[string]interface{}{
		"uri": uri, "rel": block.RelTarget, "displayAs": ReferenceDisplayQuote,
		"cache": map[string]interface{}{ReferenceQuoteKey: "the scanner trims"},
	})}
	job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "doc", Block: blk})
	if job == nil {
		t.Fatal("a quote whose target is not yet resolved must produce a resolve job")
	}
	res, err := job.Job.Run()
	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	job.Apply(res, blk)
	face := refFace(t, blk.Attrs)
	if face[ReferenceQuoteKey] != "the scanner trims" {
		t.Errorf("cache.quote: got %v, want the text the reader quoted", face[ReferenceQuoteKey])
	}
	if face["title"] != "Why does it panic?" || face["mime"] != "sieve/ai-block" {
		t.Errorf("the rest of the face was not refreshed: %v", face)
	}
	if blk.Attrs["displayAs"] != ReferenceDisplayQuote {
		t.Errorf("displayAs: got %v, want it kept", blk.Attrs["displayAs"])
	}
}

// What a quote quoted is its focus: the "Specifically regarding" line the prose
// kind's highlights produce, so the two union. A reference quoting nothing says
// no such line.
func TestReferenceProcessor_BuildContext_quote(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	uri := "sieve://" + ident.New() + "/" + ident.New()
	for _, tc := range []struct {
		name  string
		cache map[string]interface{}
		want  string
	}{
		{"a quote", map[string]interface{}{ReferenceQuoteKey: "the scanner trims"}, `Specifically regarding: "the scanner trims"`},
		{"a reference quoting nothing", map[string]interface{}{"title": "Auth Design"}, ""},
		{"a blank quote", map[string]interface{}{ReferenceQuoteKey: "  "}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blk := domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{
				"uri": uri, "rel": block.RelTarget, "displayAs": ReferenceDisplayQuote, "cache": tc.cache,
			}}
			got := p.BuildContext(blk, block.NewDocView(ident.New(), nil, newTestRegistry()), map[string]bool{}).String()
			has := strings.Contains(got, block.FocusTag)
			if tc.want == "" && has {
				t.Errorf("a reference quoting nothing states a focus:\n%s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("context must state %q; got:\n%s", tc.want, got)
			}
		})
	}
}

func TestReferenceProcessor_BuildContext_addresslessIsEmpty(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	blk := domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: map[string]interface{}{}}
	if !p.BuildContext(blk, block.NewDocView(ident.New(), nil, newTestRegistry()), map[string]bool{}).IsEmpty() {
		t.Error("an addressless reference contributes nothing")
	}
}

func TestReferenceProcessor_MarkdownRepresentation(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	docUUID := ident.New()
	held := domain.NewLeafAddress(docUUID, "at-1.yml").String()
	uri := "sieve://" + ident.New()
	cases := []struct {
		name  string
		attrs map[string]interface{}
		want  string
	}{
		{
			name: "held file links to its served asset",
			attrs: map[string]interface{}{
				"uri":   held,
				"cache": map[string]interface{}{"mime": "text/yaml", "title": "swagger.yml"},
			},
			want: "[swagger.yml](/ui/assets/" + docUUID + "/at-1.yml)",
		},
		{
			name: "held file with no title falls back to the asset key",
			attrs: map[string]interface{}{
				"uri":   held,
				"cache": map[string]interface{}{"mime": "text/yaml"},
			},
			want: "[at-1.yml](/ui/assets/" + docUUID + "/at-1.yml)",
		},
		{
			name: "pointer links to its coordinate",
			attrs: map[string]interface{}{
				"uri":   uri,
				"cache": map[string]interface{}{"mime": "sieve/note", "title": "Auth Design"},
			},
			want: "[Auth Design](" + uri + ")",
		},
		{
			name:  "addressless renders nothing",
			attrs: map[string]interface{}{},
			want:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blk := domain.SieveBlock{ID: "at-1", Kind: "reference", Attrs: tc.attrs}
			if got := p.MarkdownRepresentation(blk, docUUID); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The fenced round-trip is inherited whole from FencedSerializer/Deserializer —
// this asserts the kind is wired to them AND that the nested cache map survives
// the YAML trip intact.
// A pointer's face round-trips, and so does a held file's summary its user gave.
func TestReferenceProcessor_SerializeRoundTrip(t *testing.T) {
	for _, face := range []map[string]interface{}{
		{"title": "Auth Design", "mime": "sieve/note"},
		{"title": "board.pdf", "mime": "application/pdf", "summary": "Q3 board pack, final"},
	} {
		t.Run(face["title"].(string), func(t *testing.T) { roundTripReference(t, face) })
	}
}

func roundTripReference(t *testing.T, cache map[string]interface{}) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	id := ident.New()
	blk := domain.NewSieveBlock("reference", id, map[string]interface{}{
		"uri":   "sieve://" + ident.New(),
		"cache": cache,
	})
	md, err := p.Serialize(blk)
	if err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	if !strings.HasPrefix(md, "```reference") {
		t.Errorf("Serialize must emit the kind-tagged fence; got:\n%s", md)
	}
	region := block.Region{Kind: "reference", Body: md, Raw: md}
	if !p.Accepts(region) {
		t.Fatalf("Accepts must claim its own fenced region: %+v", region)
	}
	back, err := p.Deserialize(region)
	if err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	if len(back) != 1 {
		t.Fatalf("Deserialize: got %d blocks, want 1", len(back))
	}
	if back[0].ID != id {
		t.Errorf("id: got %q, want %q", back[0].ID, id)
	}
	if back[0].Attrs["uri"] != blk.Attrs["uri"] {
		t.Errorf("uri: got %v, want %v", back[0].Attrs["uri"], blk.Attrs["uri"])
	}
	face := refFace(t, back[0].Attrs)
	for k, want := range cache {
		if face[k] != want {
			t.Errorf("the cache map must round-trip through YAML; %s = %#v, want %q", k, face[k], want)
		}
	}
}

// OnChange keeps a held file's summary to one clipped line, refills the excerpt
// when the summary is cleared (none for a binary file), never mutates the cache
// map it was handed, and leaves a pointer alone.
func TestReferenceProcessor_OnChange(t *testing.T) {
	docUUID := ident.New()
	files := map[string][]byte{
		docUUID + "/plan.md":   []byte("# Ship it\n\nOn Friday.\n"),
		docUUID + "/board.pdf": []byte("%PDF-1.7\n"),
	}
	p := NewReferenceProcessor(block.BlockServices{Assets: fakeAssets{files: files}}, block.NewRegistry())
	long := strings.Repeat("x", referenceSummaryChars+5)
	for _, tc := range []struct {
		name, key, mime string
		summary         interface{} // nil: no summary key at all
		want            string      // "": no summary key after
	}{
		{name: "a user's summary on a text file is kept", key: "plan.md", mime: "text/markdown", summary: "  The release plan ", want: "The release plan"},
		{name: "a user's summary on a binary file is kept", key: "board.pdf", mime: "application/pdf", summary: "Q3 board pack, final", want: "Q3 board pack, final"},
		{name: "only the first line is kept", key: "board.pdf", mime: "application/pdf", summary: "Q3 pack\nsecond", want: "Q3 pack"},
		{name: "an over-long line is clipped", key: "board.pdf", mime: "application/pdf", summary: long, want: strings.Repeat("x", referenceSummaryChars) + "…"},
		{name: "cleared on a text file, the excerpt comes back", key: "plan.md", mime: "text/markdown", summary: "", want: "# Ship it"},
		{name: "missing on a text file, the excerpt comes back", key: "plan.md", mime: "text/markdown", want: "# Ship it"},
		{name: "cleared on a binary file, none", key: "board.pdf", mime: "application/pdf", summary: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handed := map[string]interface{}{"title": tc.key, "mime": tc.mime}
			if tc.summary != nil {
				handed["summary"] = tc.summary
			}
			before := fmt.Sprint(handed)
			blk := &domain.SieveBlock{ID: "r-1", Kind: "reference", Attrs: map[string]interface{}{
				"uri": domain.NewLeafAddress(docUUID, tc.key).String(), "cache": handed,
			}}
			p.OnChange(blk)
			face := refFace(t, blk.Attrs)
			got, has := face["summary"]
			if tc.want == "" && has {
				t.Errorf("summary = %q, want none", got)
			}
			if tc.want != "" && got != tc.want {
				t.Errorf("summary = %q, want %q", got, tc.want)
			}
			if face["title"] != tc.key || face["mime"] != tc.mime {
				t.Errorf("the rest of the face must be kept: %#v", face)
			}
			if fmt.Sprint(handed) != before {
				t.Errorf("OnChange mutated the cache it was handed: %v", handed)
			}
		})
	}

	t.Run("a pointer is left alone", func(t *testing.T) {
		cache := map[string]interface{}{"title": "Auth Design", "mime": "sieve/note", "summary": "a\nb"}
		blk := &domain.SieveBlock{ID: "r-2", Kind: "reference", Attrs: map[string]interface{}{"uri": "sieve://" + ident.New(), "cache": cache}}
		p.OnChange(blk)
		if face := refFace(t, blk.Attrs); face["summary"] != "a\nb" {
			t.Errorf("a pointer's face was rewritten: %#v", face)
		}
	})
}

// The legacy fold itself lives on the LOAD PATH (block.ReferenceMigrator, the
// #75 pattern — Deserialize stays a pure parse) and is tested there. What is
// owned here: the folded shape round-trips, and the fold's WIRE gate (InitAttrs,
// above).

// A ```attachment fence must still be scanned, still parse, and come back as a
// `reference` block — then re-serialise under the CANONICAL head. Without the
// alias such a fence is not a region at all: the scanner walks past it, prose
// claims the text, and the block is torn apart on save.
func TestReferenceProcessor_LegacyAttachmentFenceLoadsAsReference(t *testing.T) {
	p := NewReferenceProcessor(block.BlockServices{}, block.NewRegistry())
	id := ident.New()
	uri := "sieve://" + ident.New()
	legacy := "```attachment\nid: " + id + "\nuri: " + uri + "\ntitle: Auth Design\n```"

	region := block.Region{Kind: "attachment", Body: legacy, Raw: legacy}
	if !p.Accepts(region) {
		t.Fatal("an aliased fence must still be claimed by this kind")
	}
	back, err := p.Deserialize(region)
	if err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	if len(back) != 1 {
		t.Fatalf("got %d blocks, want 1", len(back))
	}
	if back[0].Kind != "reference" {
		t.Errorf("kind: got %q, want reference — an aliased fence canonicalises", back[0].Kind)
	}
	if back[0].ID != id || back[0].Attrs["uri"] != uri {
		t.Errorf("the parsed block lost its payload: %+v", back[0])
	}
	// The parse does NOT fold the root face — that is the load-path migrator's
	// job (Deserialize stays pure). The root title survives the parse verbatim.
	if back[0].Attrs["title"] != "Auth Design" {
		t.Errorf("Deserialize must parse the legacy shape verbatim; got %#v", back[0].Attrs)
	}

	md, err := p.Serialize(back[0])
	if err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	if !strings.HasPrefix(md, "```reference") {
		t.Errorf("a legacy block must re-serialise under the canonical head; got:\n%s", md)
	}
}
