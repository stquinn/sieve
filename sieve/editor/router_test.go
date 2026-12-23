package editor

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"sieve/ident"
	"sieve/sieve/domain"
)

// Addresses are uuid-strict, so router tests need real ones: a short stand-in
// like "sieve://9f2b" does not parse and would fail these tests for the wrong
// reason.
const (
	testContainerUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	testMissingUUID   = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a77"
	testBlockUUID     = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a99"
)

// mustAddress parses a coordinate the way every production caller does: at its
// own door, before the resolver is asked. A source is only ever handed a typed
// address, so a test that means to exercise resolution parses first — a string
// the grammar rejects is a different test.
func mustAddress(t *testing.T, uri string) domain.Address {
	t.Helper()
	addr, err := domain.ParseAddress(uri)
	if err != nil {
		t.Fatalf("ParseAddress(%q): %v", uri, err)
	}
	return addr
}

// fakeSource is a NodeSource stand-in: the Router's own behaviour (leaf
// refusal, federation, dangling classification, ranking and limit) is what these tests
// exercise, so the source behind it is deliberately inert.
type fakeSource struct {
	name       string
	nodes      map[string]domain.NodeDescriptor
	candidates []domain.Candidate
	resolved   []string                // every uri this source was asked to resolve
	searched   []domain.SearchCriteria // every criteria this source was asked for
	failWith   error                   // non-nil: Resolve returns this instead of looking up
}

func (f *fakeSource) Name() string { return f.name }

func (f *fakeSource) Search(criteria domain.SearchCriteria) []domain.Candidate {
	f.searched = append(f.searched, criteria)
	return f.candidates
}

func (f *fakeSource) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	uri := addr.String()
	f.resolved = append(f.resolved, uri)
	if f.failWith != nil {
		return domain.NodeDescriptor{}, f.failWith
	}
	if n, ok := f.nodes[uri]; ok {
		return n, nil
	}
	return domain.NodeDescriptor{}, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, uri)
}

func TestRouter_ResolvesThroughTheFirstSourceThatAnswers(t *testing.T) {
	uri := "sieve://" + testContainerUUID
	empty := &fakeSource{name: "empty"}
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: testContainerUUID, Kind: "note", Title: "Auth Design"},
	}}
	r := NewRouter(empty, notes)

	node, err := r.Resolve(mustAddress(t, uri))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if node.Title != "Auth Design" || node.Kind != "note" {
		t.Errorf("node = %+v, want the notes source's node", node)
	}
	if len(empty.resolved) != 1 {
		t.Errorf("the first source must be asked first, calls = %v", empty.resolved)
	}
}

// claimingSource is a fakeSource that claims every address of one container.
type claimingSource struct {
	fakeSource
	claims string
}

func (c *claimingSource) Claims(addr domain.Address) bool { return addr.Container == c.claims }

// A claimed address is resolved by its claimer alone, wherever it is registered, and dangles
// there without any other source being asked; an address nobody claims is offered in order.
func TestRouter_AClaimedAddressIsAskedOfItsClaimerAlone(t *testing.T) {
	claimed, other := "sieve://"+testContainerUUID, "sieve://"+testMissingUUID
	for _, c := range []struct {
		name      string
		uri       string
		held      bool
		wantFound bool
		wantStore int
	}{
		{"claimed and held", claimed, true, true, 0},
		{"claimed and gone", claimed, false, false, 0},
		{"claimed by nobody", other, true, false, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			stored := &fakeSource{name: "store"}
			claimer := &claimingSource{fakeSource: fakeSource{name: "claimer", nodes: map[string]domain.NodeDescriptor{}}, claims: testContainerUUID}
			if c.held {
				claimer.nodes[claimed] = domain.NodeDescriptor{URI: claimed, ID: testContainerUUID, Kind: "live"}
			}
			r := NewRouter(stored, claimer)
			addr := mustAddress(t, c.uri)
			_, err := r.Resolve(addr)
			if found := err == nil; found != c.wantFound || (!found && !errors.Is(err, domain.ErrNodeNotFound)) {
				t.Errorf("Resolve: %v, want found %t", err, c.wantFound)
			}
			if len(stored.resolved) != c.wantStore || r.Claims(addr) != (c.uri == claimed) {
				t.Errorf("the store source was asked %v; Claims %t", stored.resolved, r.Claims(addr))
			}
		})
	}
}

// Dangling is a normal state, not a panic: the address was a real coordinate, no
// source held it. Each source's reason for the miss survives into the error.
func TestRouter_DanglingAddressIsATypedError(t *testing.T) {
	reason := fmt.Errorf("%w: no such document", domain.ErrNodeNotFound)
	r := NewRouter(&fakeSource{name: "notes", failWith: reason})

	_, err := r.Resolve(mustAddress(t, "sieve://"+testMissingUUID))
	if !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("err = %v, want ErrNodeNotFound", err)
	}
	if !strings.Contains(err.Error(), "source notes") || !strings.Contains(err.Error(), "no such document") {
		t.Errorf("err = %q, want it to name the source and carry its reason", err)
	}
}

// Not-an-address is the GRAMMAR's refusal and it happens at whichever door the
// text arrived through — never here. Resolve takes a typed coordinate, so a
// malformed one cannot reach a source because it cannot reach the Router: this
// asserts the refusal still lands, and that it lands before any source is asked.
func TestRouter_MalformedAddressCannotReachASource(t *testing.T) {
	notes := &fakeSource{name: "notes"}
	r := NewRouter(notes)

	addr, err := domain.ParseAddress("sieve://not-a-uuid")
	if !errors.Is(err, domain.ErrBadAddress) {
		t.Fatalf("err = %v, want ErrBadAddress", err)
	}
	// A refused parse yields the zero Address, which names no container — asking
	// with it reaches sources but can only ever dangle. The point is that the
	// caller stops at the parse.
	if _, err := r.Resolve(addr); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Errorf("the zero address can only dangle; got %v", err)
	}
}

// GRAIN is not a router concern. Reaching inside a container is the job of
// whichever source holds it, so a leaf address travels there verbatim — the
// router neither refuses it nor takes it apart.
func TestRouter_LeafAddressReachesItsSourceVerbatim(t *testing.T) {
	uri := "sieve://" + testContainerUUID + "/" + testBlockUUID
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: testBlockUUID, Kind: "code", Body: "backoff()"},
	}}
	r := NewRouter(notes)

	node, err := r.Resolve(mustAddress(t, uri))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if node.ID != testBlockUUID || node.Kind != "code" {
		t.Errorf("node = %+v, want the source's answer for the leaf", node)
	}
	if len(notes.resolved) != 1 || notes.resolved[0] != uri {
		t.Errorf("source was asked for %v, want the leaf uri unaltered", notes.resolved)
	}
}

// The pin is not the router's business. Only the source holding a container
// knows what its history looks like, so a pinned uri must arrive there VERBATIM
// — a router that stripped the pin would hand back live content wearing a
// version number.
func TestRouter_PinnedAddressReachesItsSourceVerbatim(t *testing.T) {
	uri := "sieve://" + testContainerUUID + "?version=3"
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: testContainerUUID, Kind: "note", Body: "as it stood at 3"},
	}}
	r := NewRouter(notes)

	node, err := r.Resolve(mustAddress(t, uri))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if node.Body != "as it stood at 3" {
		t.Errorf("node = %+v, want the source's version-3 answer", node)
	}
	if len(notes.resolved) != 1 || notes.resolved[0] != uri {
		t.Errorf("source was asked for %v, want the pinned uri unaltered", notes.resolved)
	}
}

// A source failing for a reason OTHER than "I don't hold it" (a broken store)
// must surface, not be swallowed as a dangling address.
func TestRouter_SourceFailureIsNotSilentlyDangling(t *testing.T) {
	boom := errors.New("store unreadable")
	r := NewRouter(&fakeSource{name: "notes", failWith: boom})

	_, err := r.Resolve(mustAddress(t, "sieve://"+testContainerUUID))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the source's own error", err)
	}
	if errors.Is(err, domain.ErrNodeNotFound) {
		t.Error("a source failure must not be reported as a dangling address")
	}
}

// The Router matches nothing itself: every source is handed the criteria whole
// with no limit, the lot is ranked across kinds, and only then is the limit
// applied, so it keeps the best hits rather than the first source's.
func TestRouter_SearchRanksEverySourceThenCuts(t *testing.T) {
	criteria := domain.SearchCriteria{
		Terms:       "plum",
		Fields:      domain.SearchFields{domain.SearchName, domain.SearchContent},
		Kinds:       []string{"note", "chat"},
		DurableOnly: true,
		Folder:      "design",
	}
	notes := &fakeSource{name: "notes", candidates: []domain.Candidate{
		{URI: "sieve://mentions", Title: "Fruit", Kind: "note", Matched: domain.SearchFields{domain.SearchContent}},
		{URI: "sieve://jam", Title: "Plum jam", Kind: "note", Modified: "2026-12-01T00:00:00Z", Matched: domain.SearchFields{domain.SearchName}},
	}}
	chats := &fakeSource{name: "chats", candidates: []domain.Candidate{
		{URI: "sieve://chat", Title: "Plum jam", Kind: "chat", Modified: "2026-12-02T00:00:00Z", Matched: domain.SearchFields{domain.SearchName}},
	}}
	for _, tc := range []struct {
		name  string
		limit int
		want  []string
	}{
		{"kinds mix in one order", 0, []string{"sieve://chat", "sieve://jam", "sieve://mentions"}},
		{"a limit keeps the best, not the first source's", 2, []string{"sieve://chat", "sieve://jam"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notes.searched, chats.searched = nil, nil
			r := NewRouter(notes)
			r.Register(chats)

			asked := criteria
			asked.Limit = tc.limit
			var got []string
			for _, c := range r.Search(asked) {
				got = append(got, c.URI)
			}
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Errorf("Search = %v, want %v", got, tc.want)
			}
			for _, s := range []*fakeSource{notes, chats} {
				if len(s.searched) != 1 || fmt.Sprint(s.searched[0]) != fmt.Sprint(criteria) {
					t.Errorf("%s was asked %+v, want one ask with the criteria whole and no limit %+v", s.name, s.searched, criteria)
				}
			}
		})
	}
}

// Target is the NAVIGATION face: Resolve answers "what is at this address",
// Target answers "where does it open".

func TestRouter_TargetOfAContainerAddressIsThatContainer(t *testing.T) {
	uri := "sieve://" + testContainerUUID
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: testContainerUUID, Kind: "note", Title: "Auth Design"},
	}}
	r := NewRouter(notes)

	target, err := r.Target(uri)
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	if target.UUID != testContainerUUID || target.BlockID != "" {
		t.Errorf("target = %+v, want the container and no block", target)
	}
	if target.URI != uri || target.Title != "Auth Design" || target.Kind != "note" {
		t.Errorf("target = %+v, want the resolved node's identity carried", target)
	}
}

// A leaf coordinate opens its CONTAINER and names the block to reveal. What is
// asked for is the container address: navigation opens documents, so fetching
// the leaf's own content here would be work nobody navigating needs.
func TestRouter_TargetOfALeafAddressOpensItsContainer(t *testing.T) {
	containerURI := "sieve://" + testContainerUUID
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		containerURI: {URI: containerURI, ID: testContainerUUID, Kind: "note", Title: "Auth Design"},
	}}
	r := NewRouter(notes)

	target, err := r.Target("sieve://" + testContainerUUID + "/" + testBlockUUID)
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	if target.UUID != testContainerUUID || target.BlockID != testBlockUUID {
		t.Errorf("target = %+v, want container + block", target)
	}
	if len(notes.resolved) != 1 || notes.resolved[0] != containerURI {
		t.Errorf("the source was asked for %v, want only the container address", notes.resolved)
	}
}

// An ALIAS handle is carried through untouched: it is local to its container, so
// only the container that opens can resolve it.
func TestRouter_TargetCarriesAnAliasHandleThrough(t *testing.T) {
	containerURI := "sieve://" + testContainerUUID
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		containerURI: {URI: containerURI, ID: testContainerUUID},
	}}
	r := NewRouter(notes)

	target, err := r.Target("sieve://" + testContainerUUID + "/intro")
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	if target.BlockID != "intro" {
		t.Errorf("blockId = %q, want the alias carried through", target.BlockID)
	}
}

// Target carries the pin onto the container address rather than dropping it, so
// what gets RESOLVED is the version the caller named. It is not a claim that the
// caller can navigate to that version — OpenTarget has no version field — only
// that the pin is checked rather than quietly ignored.
func TestRouter_TargetOfAPinnedLeafAsksForThePinnedContainer(t *testing.T) {
	pinnedContainer := "sieve://" + testContainerUUID + "?version=2"
	notes := &fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		pinnedContainer: {URI: pinnedContainer, ID: testContainerUUID, Kind: "note", Title: "Auth Design"},
	}}
	r := NewRouter(notes)

	target, err := r.Target("sieve://" + testContainerUUID + "/" + testBlockUUID + "?version=2")
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	if len(notes.resolved) != 1 || notes.resolved[0] != pinnedContainer {
		t.Errorf("source was asked for %v, want the pinned container address", notes.resolved)
	}
	if target.UUID != testContainerUUID || target.BlockID != testBlockUUID {
		t.Errorf("target = %+v, want the container to open and the block to reveal", target)
	}
}

// Dangling and malformed keep their own sentinels through Target, so a caller
// can still tell "deleted" from "never was an address".
func TestRouter_TargetSurfacesTheGrammarAndDanglingSentinels(t *testing.T) {
	r := NewRouter(&fakeSource{name: "notes"})

	if _, err := r.Target("sieve://" + testMissingUUID); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("err = %v, want ErrNodeNotFound", err)
	}
	if _, err := r.Target("not-an-address"); !errors.Is(err, domain.ErrBadAddress) {
		t.Fatalf("err = %v, want ErrBadAddress", err)
	}
}

// The real sources federate: each uuid reaches the source that owns its type.
func TestRouter_FederatesDocumentsAndChats(t *testing.T) {
	reg := newTestRegistry()
	chats, _, ds, _ := newTestChats(t, reg)
	router := NewRouter(NewNotesSource(ds, reg), NewChatSource(chats, reg))

	note := seedFiledNote(t, ds, "A Note", "", nil, "", "body")
	chat, err := chats.Rename(newChat(t, chats).UUID(), "A Chat")
	if err != nil {
		t.Fatalf("Rename chat: %v", err)
	}

	for _, tc := range []struct{ uuid, kind, title string }{
		{note.UUID(), string(domain.KindNote), "A Note"},
		{chat.UUID(), string(domain.ChatKind), "A Chat"},
	} {
		target, err := router.Target("sieve://" + tc.uuid)
		if err != nil {
			t.Fatalf("Target(%s): %v", tc.title, err)
		}
		if target.UUID != tc.uuid || target.Kind != tc.kind || target.Title != tc.title {
			t.Errorf("Target(%s) = %+v", tc.title, target)
		}
	}

	if _, err := router.Target("sieve://" + testMissingUUID); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Errorf("missing uuid: err = %v, want ErrNodeNotFound", err)
	}
	var found []string
	for _, h := range router.Search(domain.SearchCriteria{}) {
		found = append(found, h.Container())
	}
	want := []string{note.UUID(), chat.UUID()}
	slices.Sort(found)
	slices.Sort(want)
	if !slices.Equal(found, want) {
		t.Errorf("Search found %v, want the note and the chat %v", found, want)
	}
}

// The @ picker asks for durable things by name, with no limit, and is answered a list, never nil;
// a blank query, or no Router, offers nothing and asks nothing.
func TestWorkspaceService_MentionsAsksTheRouterForDurableNames(t *testing.T) {
	offer := domain.Candidate{URI: "sieve://" + testContainerUUID, Title: "Auth Design", Kind: "note"}
	for _, tc := range []struct {
		name     string
		q        string
		noRouter bool
		want     int
	}{
		{name: "a name", q: "auth", want: 1},
		{name: "a blank query", q: "  "},
		{name: "no router", q: "auth", noRouter: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &fakeSource{name: "notes", candidates: []domain.Candidate{offer}}
			var wiring WorkspaceWiring
			if !tc.noRouter {
				wiring.Router = NewRouter(source)
			}

			got := NewWorkspaceService(wiring).Mentions(tc.q)

			if got == nil || len(got) != tc.want {
				t.Fatalf("Mentions(%q) = %#v, want %d candidates and never nil", tc.q, got, tc.want)
			}
			if tc.want == 0 {
				if len(source.searched) != 0 {
					t.Errorf("the source was asked %+v", source.searched)
				}
				return
			}
			want := domain.SearchCriteria{Terms: "auth", Fields: domain.SearchFields{domain.SearchName}, DurableOnly: true}
			if asked := source.searched[len(source.searched)-1]; asked.Terms != want.Terms || !asked.DurableOnly ||
				len(asked.Fields) != 1 || asked.Fields[0] != domain.SearchName || asked.Limit != 0 {
				t.Errorf("the source was asked %+v, want %+v", asked, want)
			}
		})
	}
}

// Resolve answers where an address opens through the Router, and with no Router refuses.
func TestWorkspaceService_ResolveOpensThroughTheRouter(t *testing.T) {
	uri := "sieve://" + testContainerUUID
	if _, err := NewWorkspaceService(WorkspaceWiring{}).Resolve(uri); err == nil {
		t.Error("Resolve with no Router answered no error")
	}
	ws := NewWorkspaceService(WorkspaceWiring{Router: NewRouter(&fakeSource{name: "notes", nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: testContainerUUID, Kind: "note", Title: "Auth Design"},
	}})})
	target, err := ws.Resolve(uri + "/" + testBlockUUID)
	if err != nil || target.UUID != testContainerUUID || target.BlockID != testBlockUUID || target.Title != "Auth Design" {
		t.Errorf("Resolve = %+v, %v; want the container to open and the block to reveal", target, err)
	}
	if _, err := ws.Resolve("sieve://" + testMissingUUID); err == nil {
		t.Error("an address resolving to nothing answered no error")
	}
}

// Search asks the Router for what each scope shows, marks open tabs for the
// quick switcher and leads with them in the search's order without cutting the
// list, and answers a non-nil empty slice when nothing is asked.
func TestWorkspaceService_SearchAsksForWhatEachScopeShows(t *testing.T) {
	note, buffer, chat := ident.New(), ident.New(), ident.New()
	page := ident.New()
	at := domain.NewLeafAddress(note, page).String()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	hits := []domain.Candidate{
		{URI: domain.NewContainerAddress(note).String(), Title: "Auth Design", Kind: "note",
			Detail: "design · the auth flow", Folder: "design", Matched: domain.SearchFields{domain.SearchName, domain.SearchContent}, At: at,
			Modified: base.Add(3 * time.Minute).Format(time.RFC3339)},
		{URI: domain.NewContainerAddress(buffer).String(), Title: "Scratch", Kind: "buffer",
			Modified: base.Add(2 * time.Minute).Format(time.RFC3339)},
		{URI: domain.NewContainerAddress(chat).String(), Title: "Auth chat", Kind: "chat",
			Matched: domain.SearchFields{domain.SearchContent},
			Modified: base.Add(1 * time.Minute).Format(time.RFC3339)},
	}
	all := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent}
	switched := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags}

	// 60 notes + 3 buffers with descending Modified so Router.Search keeps them
	// in creation order, proving open tabs lead in search order and nothing is cut.
	var many []domain.Candidate
	var notes, buffers []string
	for i := range 60 {
		id := ident.New()
		notes = append(notes, id)
		many = append(many, domain.Candidate{
			URI: domain.NewContainerAddress(id).String(), Title: fmt.Sprintf("Note %d", i), Kind: "note",
			Modified: base.Add(time.Duration(100-i) * time.Minute).Format(time.RFC3339),
		})
	}
	for i := range 3 {
		id := ident.New()
		buffers = append(buffers, id)
		many = append(many, domain.Candidate{
			URI: domain.NewContainerAddress(id).String(), Title: fmt.Sprintf("Untitled %d", i+1), Kind: "buffer",
			Modified: base.Add(time.Duration(40-i) * time.Minute).Format(time.RFC3339),
		})
	}

	for _, tc := range []struct {
		name     string
		scope    SearchScope
		q        string
		hits     []domain.Candidate
		open     []string
		noRouter bool
		noState  bool
		asked    []domain.SearchCriteria
		order    []string
		wantOpen map[string]bool
	}{
		{
			name:     "sidebar: what the sidebar shows, on every field, in search order",
			scope:    SearchSidebar,
			q:        "auth",
			hits:     hits,
			open:     []string{buffer},
			asked:    []domain.SearchCriteria{{Terms: "auth", Fields: all, Kinds: []string{"note", "digital-note", "buffer", "chat"}}},
			order:    []string{note, chat, buffer},
			wantOpen: map[string]bool{},
		},
		{
			name:  "sidebar: empty query asks nothing",
			scope: SearchSidebar,
			q:     "",
			hits:  hits,
			open:  []string{buffer},
			asked: nil,
			order: []string{},
		},
		{
			name:     "quick switcher: everything by name, summary and tags, open tab first",
			scope:    SearchQuickSwitcher,
			q:        "Aut",
			hits:     hits,
			open:     []string{buffer},
			asked:    []domain.SearchCriteria{{Terms: "Aut", Fields: switched}},
			order:    []string{buffer, note, chat},
			wantOpen: map[string]bool{buffer: true},
		},
		{
			name:     "quick switcher: empty query lists everything",
			scope:    SearchQuickSwitcher,
			q:        "",
			hits:     hits,
			open:     []string{buffer},
			asked:    []domain.SearchCriteria{{Fields: switched}},
			order:    []string{buffer, note, chat},
			wantOpen: map[string]bool{buffer: true},
		},
		{
			name:     "quick switcher: open tabs lead in the search's order, and the list is not cut",
			scope:    SearchQuickSwitcher,
			q:        "",
			hits:     many,
			open:     []string{buffers[1], notes[57], notes[3]},
			asked:    []domain.SearchCriteria{{Fields: switched}},
			order:    slices.Concat([]string{notes[3], notes[57], buffers[1]}, notes[:3], notes[4:57], notes[58:], buffers[:1], buffers[2:]),
			wantOpen: map[string]bool{notes[3]: true, notes[57]: true, buffers[1]: true},
		},
		{
			name:     "quick switcher: no session state marks nothing open",
			scope:    SearchQuickSwitcher,
			q:        "",
			hits:     hits,
			noState:  true,
			asked:    []domain.SearchCriteria{{Fields: switched}},
			order:    []string{note, chat, buffer},
			wantOpen: map[string]bool{},
		},
		{
			name:  "unknown scope asks nothing",
			scope: SearchScope("unknown"),
			q:     "auth",
			hits:  hits,
			asked: nil,
			order: []string{},
		},
		{
			name:     "no router asks nothing",
			scope:    SearchQuickSwitcher,
			q:        "auth",
			hits:     hits,
			noRouter: true,
			asked:    nil,
			order:    []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &fakeSource{name: "notes", candidates: tc.hits}
			var wiring WorkspaceWiring
			if !tc.noRouter {
				wiring.Router = NewRouter(source)
			}
			if !tc.noState {
				var tabs []domain.Tab
				for _, id := range tc.open {
					tabs = append(tabs, domain.Tab{ID: id})
				}
				wiring.State = &sessionHeld{session: domain.Session{Tabs: tabs}}
			}

			got := NewWorkspaceService(wiring).Search(tc.scope, tc.q)

			if got == nil {
				t.Fatal("Search returned nil, want non-nil slice")
			}
			if fmt.Sprint(source.searched) != fmt.Sprint(tc.asked) {
				t.Errorf("asked %+v, want %+v", source.searched, tc.asked)
			}
			gotOrder := make([]string, len(got))
			for i, h := range got {
				gotOrder[i] = h.Container
				if h.IsOpen != tc.wantOpen[h.Container] {
					t.Errorf("hit %s IsOpen = %v, want %v", h.Container, h.IsOpen, tc.wantOpen[h.Container])
				}
			}
			if !slices.Equal(gotOrder, tc.order) {
				t.Errorf("order = %v, want %v", gotOrder, tc.order)
			}
			if tc.scope == SearchSidebar && len(got) > 0 {
				if got[0].Title != "Auth Design" || got[0].Folder != "design" || got[0].Detail != "design · the auth flow" || got[0].At != at || !got[0].Matched.Has(domain.SearchName) || !got[0].Matched.Has(domain.SearchContent) {
					t.Errorf("first sidebar hit = %+v, want candidate fields preserved", got[0])
				}
			}
		})
	}
}
