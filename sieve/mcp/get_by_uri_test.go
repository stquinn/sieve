package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/services"
	"sieve/store"
)

// recordingAuditor stands in for the log so the body-read audit — the evidence
// behind "bulk-read is visible at a single Sieve-owned boundary" — is asserted
// rather than assumed.
type recordingAuditor struct{ reads []bodyRead }

func (r *recordingAuditor) record(b bodyRead) { r.reads = append(r.reads, b) }

// auditing swaps the server's auditor for a recorder and hands both back.
func auditing(s *Server) *recordingAuditor {
	rec := &recordingAuditor{}
	s.audit = rec
	return rec
}

// uriOf is the coordinate of a seeded note, spelled the one way the grammar
// spells it — the same string an attachment persists and a manifest emits.
func uriOf(uuid string) string { return domain.NewContainerAddress(uuid).String() }

// get_by_uri is the Router exposed as a tool: it takes the coordinate exactly as
// persisted and returns what that address names, body included.
func TestGetByURI_ResolvesAContainerAddressAndReturnsItsContent(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design",
		[]string{"auth"}, "how tokens rotate", "# Auth Design\n\nTokens rotate hourly.")

	_, node, err := s.getByURI(context.Background(), nil, URIInput{URI: uriOf(uuid)})
	if err != nil {
		t.Fatalf("get_by_uri: %v", err)
	}
	if node.Title != "Auth Design" {
		t.Errorf("title = %q", node.Title)
	}
	if node.URI != uriOf(uuid) {
		t.Errorf("node names the wrong target: uri=%q, want %q", node.URI, uriOf(uuid))
	}
	if node.Kind != string(domain.KindNote) {
		t.Errorf("kind = %q, want the source's own noun", node.Kind)
	}
	if !strings.Contains(node.Body, "Tokens rotate hourly") {
		t.Errorf("body = %q, want the markdown body", node.Body)
	}
}

// A body left Sieve, so the audit line that makes that visible must exist —
// naming the verb, the target and how much was read.
func TestGetByURI_LogsTheBodyReadAudit(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	rec := auditing(s)
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "", "# Auth Design\n\nbody")

	if _, _, err := s.getByURI(context.Background(), nil, URIInput{URI: uriOf(uuid)}); err != nil {
		t.Fatalf("get_by_uri: %v", err)
	}
	if len(rec.reads) != 1 {
		t.Fatalf("body reads recorded = %d, want exactly 1: %+v", len(rec.reads), rec.reads)
	}
	read := rec.reads[0]
	if read.verb != "get_by_uri" || read.title != "Auth Design" || read.uri != uriOf(uuid) || read.id != uuid {
		t.Fatalf("audit record = %+v", read)
	}
	if read.container != uuid {
		t.Errorf("container = %q, want the document uuid", read.container)
	}
	if read.bytes == 0 {
		t.Errorf("the audit must carry the byte count: %+v", read)
	}
	if !strings.Contains(read.message(), "(body read)") || !strings.Contains(read.message(), "get_by_uri") {
		t.Errorf("audit message = %q", read.message())
	}
}

// BOTH body-bearing verbs record the same audit shape. There are two doors out
// of the knowledge base now; they must both be visible in the same way, or the
// containment story stops being checkable by looking for one line.
func TestBodyRead_BothBodyBearingVerbsAuditIdentically(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	rec := auditing(s)
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "", "# Auth Design\n\nbody")

	if _, _, err := s.getNote(context.Background(), nil, URIInput{URI: uriOf(uuid)}); err != nil {
		t.Fatalf("get_note: %v", err)
	}
	if _, _, err := s.getByURI(context.Background(), nil, URIInput{URI: uriOf(uuid)}); err != nil {
		t.Fatalf("get_by_uri: %v", err)
	}
	if len(rec.reads) != 2 {
		t.Fatalf("body reads recorded = %d, want one per verb: %+v", len(rec.reads), rec.reads)
	}
	byNote, byURI := rec.reads[0], rec.reads[1]
	if byNote.verb != "get_note" || byURI.verb != "get_by_uri" {
		t.Fatalf("verbs = %q, %q", byNote.verb, byURI.verb)
	}
	// Same target, same evidence: only the verb differs.
	byNote.verb, byURI.verb = "", ""
	if byNote != byURI {
		t.Fatalf("the two body-read audits disagree about the same read:\n%+v\n%+v", byNote, byURI)
	}
}

// A leaf coordinate is dereferenced by the SAME verb a container one is — no new
// tool, no new input shape. That is what the address grammar bought: a model
// handed sieve://{container}/{block} reads that block and nothing else.
func TestGetByURI_DereferencesABlockAddress(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	const blockUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c01"
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "how tokens rotate",
		"Tokens rotate hourly.\n\n<!--s:"+blockUUID+"-->\nRefresh needs the rotation window.\n<!--/s:"+blockUUID+"-->\n")

	uri := domain.NewLeafAddress(uuid, blockUUID).String()
	_, node, err := s.getByURI(context.Background(), nil, URIInput{URI: uri})
	if err != nil {
		t.Fatalf("get_by_uri: %v", err)
	}
	if node.URI != uri {
		t.Errorf("node names the wrong target: uri=%q, want %q", node.URI, uri)
	}
	if !strings.Contains(node.Body, "Refresh needs the rotation window.") {
		t.Errorf("body = %q, want the block's markdown", node.Body)
	}
	if strings.Contains(node.Body, "Tokens rotate hourly") {
		t.Errorf("body = %q, want ONLY the block the address named", node.Body)
	}
}

// A block held by another is named by its own id, as any block is, and its
// answer names the block holding it by that block's address; a top-level block
// names none.
func TestGetByURI_AChildIsNamedByItsOwnIDAndNamesItsHolder(t *testing.T) {
	reg := newTestRegistry()
	s, ds := newTestServerWithDocs(t, reg)
	reg.Register(processors.NewAIBlockProcessor(block.BlockServices{}, reg))
	const (
		hostID  = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c11"
		childID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c12"
	)
	host := domain.NewSieveBlock(block.KindAIBlock, hostID, map[string]interface{}{"status": string(domain.BlockStatusComplete)})
	host.SetElements(block.AnswerAttr, domain.Elements{
		domain.NewSieveBlock(block.KindProse, childID, map[string]interface{}{"content": "Rotation is hourly."}),
	})
	body, err := block.NewDocumentCodec(reg).Serialize([]domain.SieveBlock{host})
	if err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "how tokens rotate", body)

	_, node, err := s.getByURI(context.Background(), nil, URIInput{URI: domain.NewLeafAddress(uuid, childID).String()})
	if err != nil {
		t.Fatalf("get_by_uri: %v", err)
	}
	if node.Kind != block.KindProse || node.Body != "Rotation is hourly." || node.HeldBy != domain.NewLeafAddress(uuid, hostID).String() {
		t.Errorf("the child answers %+v, want its own words, held by %s", node, hostID)
	}
	if wire, _ := json.Marshal(node); !strings.Contains(string(wire), `"held_by":"`+node.HeldBy+`"`) {
		t.Errorf("the answer reads %s, without held_by", wire)
	}
	if _, top, err := s.getByURI(context.Background(), nil, URIInput{URI: domain.NewLeafAddress(uuid, hostID).String()}); err != nil || top.HeldBy != "" {
		t.Errorf("the top-level block answers %+v, %v; want no holder", top, err)
	}
}

// An asset leaf is a SUCCESS that says where the file is. No verb reads bytes,
// so the answer carries the library-root-relative path and the size instead —
// whether the asset's document is a filed note or an unfiled buffer. The
// container's own answer lists that asset under "assets" by the uri that
// reaches it, and so does the answer for the block holding it; the asset leaf's
// answer lists nothing.
func TestGetByURI_AnAssetIsListedByItsContainerAndStatesWhereItsBytesAre(t *testing.T) {
	const pdf = "%PDF-1.4 not really a pdf"
	const holder = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c09"
	held := "\n```smart-image\nid: " + holder + "\nsrc: /spec.pdf\n```\n"
	cases := []struct {
		name     string
		category store.Category
		seed     func(t *testing.T, ds *services.DocumentService) string
	}{
		{"in a filed note", domain.LibraryCategory, func(t *testing.T, ds *services.DocumentService) string {
			return seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "", "# Auth Design\n"+held)
		}},
		{"in an unfiled buffer", domain.WorkingCopy, func(t *testing.T, ds *services.DocumentService) string {
			buf := newBuffer(t, ds)
			buf.SetBody([]byte("Scratch thoughts.\n" + held))
			if _, err := ds.Save(buf); err != nil {
				t.Fatalf("Save buffer: %v", err)
			}
			return buf.UUID()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, ds, fs := newTestServerWithStore(t, newTestRegistry(processors.NewSmartImageProcessor(block.BlockServices{})))
			uuid := tc.seed(t, ds)
			if _, err := fs.CreateAsset(tc.category, uuid, "spec.pdf", []byte(pdf)); err != nil {
				t.Fatalf("CreateAsset: %v", err)
			}
			if _, err := fs.Load(tc.category, uuid); err != nil {
				t.Fatalf("re-scan after attaching the asset: %v", err)
			}
			doc, err := ds.LoadByUUID(uuid)
			if err != nil {
				t.Fatalf("reload after attaching the asset: %v", err)
			}

			assetURI := domain.NewLeafAddress(uuid, "spec.pdf").String()
			wantPath := path.Join(doc.Storable().ExternalRef(), "spec.pdf")

			_, container, err := s.getByURI(context.Background(), nil, URIInput{URI: uriOf(uuid)})
			if err != nil {
				t.Fatalf("get_by_uri on the container: %v", err)
			}
			want := []domain.NodeAsset{{URI: assetURI, Key: "spec.pdf", Path: wantPath, Bytes: len(pdf)}}
			if !reflect.DeepEqual(container.Assets, want) {
				t.Errorf("container assets = %+v, want %+v", container.Assets, want)
			}
			wire, err := json.Marshal(container)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if !strings.Contains(string(wire), `"assets":[{"uri":"`+assetURI+`","key":"spec.pdf"`) {
				t.Errorf("wire = %s, want the asset listed under \"assets\"", wire)
			}

			_, holding, err := s.getByURI(context.Background(), nil, URIInput{URI: domain.NewLeafAddress(uuid, holder).String()})
			if err != nil {
				t.Fatalf("get_by_uri on the block holding the asset: %v", err)
			}
			if !reflect.DeepEqual(holding.Assets, want) {
				t.Errorf("block assets = %+v, want %+v", holding.Assets, want)
			}

			_, node, err := s.getByURI(context.Background(), nil, URIInput{URI: assetURI})
			if err != nil {
				t.Fatalf("get_by_uri on an asset leaf must succeed: %v", err)
			}
			if node.Assets != nil {
				t.Errorf("asset leaf assets = %+v, want none", node.Assets)
			}
			if node.Kind != "asset" || node.URI != assetURI || node.Path != wantPath || node.Bytes != len(pdf) {
				t.Errorf("node = %+v, want kind asset, uri %s, path %q, %d bytes", node, assetURI, wantPath, len(pdf))
			}
			if node.Body != "" {
				t.Errorf("body = %q, want none: an asset's bytes are read from Path", node.Body)
			}
			if node.Summary == "" {
				t.Error("an asset leaf must say what it is, or an answer with no content reads as an empty file")
			}
		})
	}
}

// A leaf read is still greppable BY DOCUMENT. The audit's id names what was
// actually read — a block id, or an asset filename — so the container is recorded
// beside it, or the document a leaf read came out of survives nowhere but inside
// the uri string.
func TestGetByURI_AuditNamesTheContainerOfALeafRead(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	rec := auditing(s)
	const blockUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c02"
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "",
		"<!--s:"+blockUUID+"-->\nRefresh needs the rotation window.\n<!--/s:"+blockUUID+"-->\n")

	if _, _, err := s.getByURI(context.Background(), nil,
		URIInput{URI: domain.NewLeafAddress(uuid, blockUUID).String()}); err != nil {
		t.Fatalf("get_by_uri: %v", err)
	}
	read := rec.reads[0]
	if read.container != uuid {
		t.Errorf("container = %q, want the document the block came out of", read.container)
	}
	if read.id != blockUUID {
		t.Errorf("uuid = %q, want the identity of what was actually read", read.id)
	}
}

// The Router's refusals ARE the tool's refusals — surfaced, never re-checked.
// Each is a clear error and no content, and none of them is a body read.
func TestGetByURI_SurfacesTheRoutersRefusals(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	live := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "", "body")
	doomed := seedNote(t, ds, "Doomed", "", "doomed", nil, "", "gone soon")
	doc, err := ds.LoadByUUID(doomed)
	if err != nil {
		t.Fatalf("load doomed: %v", err)
	}
	if err := ds.Delete(doc.UUID()); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	cases := []struct {
		name string
		uri  string
		is   error
	}{
		{"malformed", "not-an-address", domain.ErrBadAddress},
		{"unknown scheme", "thing://" + live, domain.ErrBadAddress},
		{"a web address", "https://example.com/secrets", domain.ErrBadAddress},
		{"leaf naming nothing in its container", uriOf(live) + "/intro", domain.ErrNodeNotFound},
		{"pin to a version nobody wrote", uriOf(live) + "?version=99", domain.ErrNodeNotFound},
		{"deleted target", uriOf(doomed), domain.ErrNodeNotFound},
		{"never existed", uriOf("11111111-2222-4333-8444-555555555555"), domain.ErrNodeNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := auditing(s)
			_, node, err := s.getByURI(context.Background(), nil, URIInput{URI: tc.uri})
			if err == nil {
				t.Fatalf("%q resolved to %+v; a refusal must be an error, never an empty success", tc.uri, node)
			}
			if !errors.Is(err, tc.is) {
				t.Errorf("err = %v, want it to wrap %v", err, tc.is)
			}
			if !strings.Contains(err.Error(), "get_by_uri") {
				t.Errorf("the tool error must name the verb: %v", err)
			}
			if node.Body != "" {
				t.Errorf("a refusal returned content: %+v", node)
			}
			if len(rec.reads) != 0 {
				t.Errorf("a refusal was audited as a body read: %+v", rec.reads)
			}
		})
	}
}

// CONTAINMENT, structural rather than checked: get_by_uri parses its input into a
// domain.Address at its own door, and a domain.Address can only spell a sieve://
// coordinate. Every phrasing a model might reach for is refused the same way, and
// none reaches the resolver at all.
func TestGetByURI_CannotBeUsedToFetchTheWeb(t *testing.T) {
	s, _ := newTestServerWithDocs(t, newTestRegistry())
	counting := &countingResolver{}
	s.nodes = counting

	for _, uri := range []string{
		"https://example.com/secrets",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
		"HTTPS://EXAMPLE.COM",
		"  https://example.com  ",
	} {
		t.Run(uri, func(t *testing.T) {
			_, node, err := s.getByURI(context.Background(), nil, URIInput{URI: uri})
			if err == nil {
				t.Fatalf("%q was fetched: %+v", uri, node)
			}
			if !errors.Is(err, domain.ErrBadAddress) {
				t.Errorf("err = %v, want it to wrap ErrBadAddress", err)
			}
			// The refusal must say what a coordinate looks like: the reader is a
			// model, and "malformed address" alone teaches it nothing.
			if !strings.Contains(err.Error(), "not a Sieve address") {
				t.Errorf("the refusal must be useful to a model: %v", err)
			}
		})
	}
	if counting.calls != 0 {
		t.Errorf("the resolver was asked %d times; a non-coordinate must stop at the door", counting.calls)
	}
}

// addressVerbs are the three verbs that take a sieve:// address, each reduced
// to what it returned, so one table can drive them all.
func addressVerbs(s *Server) map[string]func(arg string) (any, error) {
	ctx := context.Background()
	return map[string]func(string) (any, error){
		"get_meta": func(arg string) (any, error) {
			_, meta, err := s.getMeta(ctx, nil, URIInput{URI: arg})
			return meta, err
		},
		"get_note": func(arg string) (any, error) {
			_, note, err := s.getNote(ctx, nil, URIInput{URI: arg})
			return note, err
		},
		"get_by_uri": func(arg string) (any, error) {
			_, node, err := s.getByURI(ctx, nil, URIInput{URI: arg})
			return node, err
		},
	}
}

// requireNoIdentityField fails if a verb's result carries a uuid or an id: a
// result names its thing by uri alone.
func requireNoIdentityField(t *testing.T, result any) {
	t.Helper()
	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatalf("unmarshal %s: %v", wire, err)
	}
	if meta, ok := fields["meta"]; ok {
		requireNoIdentityField(t, meta)
	}
	for _, name := range []string{"uuid", "id"} {
		if _, ok := fields[name]; ok {
			t.Errorf("result carries a %q field: %s", name, wire)
		}
	}
}

// Every verb that takes an address takes the container address of a note and
// nothing spelled otherwise; the audit of the two body-reading verbs names the
// document read and its address; a refusal reaches no read at all.
func TestAddressVerbs_AcceptOnlyAnAddress(t *testing.T) {
	s, ds := newTestServerWithDocs(t, newTestRegistry())
	const blockUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c03"
	uuid := seedNote(t, ds, "Auth Design", "design", "auth-design", nil, "",
		"<!--s:"+blockUUID+"-->\nRefresh needs the rotation window.\n<!--/s:"+blockUUID+"-->\n")

	// refusal maps a verb to what its refusal wraps and names; a verb absent
	// from the map accepts the spelling.
	type refusal struct {
		wraps  error
		naming string
	}
	badAddress := refusal{domain.ErrBadAddress, "a bare id is not an address; an address is sieve://{container}"}
	notWhole := refusal{nil, "get_by_uri"}
	cases := []struct {
		spelling string
		arg      string
		refused  map[string]refusal
	}{
		{"a container address", uriOf(uuid), nil},
		{"a padded container address", "  " + uriOf(uuid) + "  ", nil},
		{"a bare uuid", uuid, map[string]refusal{"get_meta": badAddress, "get_note": badAddress, "get_by_uri": badAddress}},
		{"an upper-case uuid", strings.ToUpper(uuid), map[string]refusal{"get_meta": badAddress, "get_note": badAddress, "get_by_uri": badAddress}},
		{"a leaf address", domain.NewLeafAddress(uuid, blockUUID).String(), map[string]refusal{"get_meta": notWhole, "get_note": notWhole}},
		{"a pinned address", uriOf(uuid) + "?version=1", map[string]refusal{"get_meta": notWhole, "get_note": notWhole}},
		{"a web address", "https://example.com/x", map[string]refusal{"get_meta": badAddress, "get_note": badAddress, "get_by_uri": badAddress}},
		{"garbage", "not-an-address", map[string]refusal{"get_meta": badAddress, "get_note": badAddress, "get_by_uri": badAddress}},
	}
	for _, tc := range cases {
		for verb, call := range addressVerbs(s) {
			t.Run(verb+"/"+tc.spelling, func(t *testing.T) {
				rec := auditing(s)
				result, err := call(tc.arg)
				want, refused := tc.refused[verb]
				if refused {
					if err == nil {
						t.Fatalf("%s(%q) succeeded, want a refusal", verb, tc.arg)
					}
					if want.wraps != nil && !errors.Is(err, want.wraps) {
						t.Errorf("err = %v, want it to wrap %v", err, want.wraps)
					}
					if !strings.Contains(err.Error(), verb) || !strings.Contains(err.Error(), want.naming) {
						t.Errorf("err = %q, want it to name %q and %q", err, verb, want.naming)
					}
					if len(rec.reads) != 0 {
						t.Errorf("a refusal was audited as a body read: %+v", rec.reads)
					}
					return
				}
				if err != nil {
					t.Fatalf("%s(%q) = %v, want it to succeed", verb, tc.arg, err)
				}
				requireNoIdentityField(t, result)
				if verb == "get_meta" {
					if len(rec.reads) != 0 {
						t.Errorf("get_meta read no body, yet was audited: %+v", rec.reads)
					}
					return
				}
				if len(rec.reads) != 1 {
					t.Fatalf("body reads = %+v, want exactly 1", rec.reads)
				}
				if read := rec.reads[0]; read.verb != verb || read.container != uuid || read.uri != strings.TrimSpace(tc.arg) {
					t.Errorf("audit = %+v, want the document %s read as %s", read, uuid, strings.TrimSpace(tc.arg))
				}
			})
		}
	}
}

// countingResolver answers nothing and counts being asked.
type countingResolver struct{ calls int }

func (c *countingResolver) Resolve(domain.Address) (domain.NodeDescriptor, error) {
	c.calls++
	return domain.NodeDescriptor{}, domain.ErrNodeNotFound
}

// An unwired resolver is a wiring bug, not a crash inside the MCP handler.
func TestGetByURI_WithoutAResolverErrsRatherThanPanicking(t *testing.T) {
	s, _ := newTestServerWithDocs(t, newTestRegistry())
	s.nodes = nil

	if _, _, err := s.getByURI(context.Background(), nil, URIInput{URI: uriOf("11111111-2222-4333-8444-555555555555")}); err == nil {
		t.Fatal("a server with no resolver answered get_by_uri")
	}
}

// Compile-time proof the Router satisfies the resolver this package declares.
// The composition root wires the concrete one; this pins the shape so a Router
// signature change cannot silently unwire the verb.
var _ NodeResolver = (*editor.Router)(nil)
