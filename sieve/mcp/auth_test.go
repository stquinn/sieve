package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sieve/sieve/domain"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// authProbe posts to the server's ServeHTTP with the given Authorization header
// and returns the status code.
func authProbe(t *testing.T, s *Server, auth string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Code
}

func TestAuth_RejectsWithoutToken(t *testing.T) {
	s := newTestServer(t)

	if code := authProbe(t, s, ""); code != http.StatusUnauthorized {
		t.Errorf("no Authorization header: status = %d, want 401", code)
	}
	if code := authProbe(t, s, "Bearer deadbeef"); code != http.StatusUnauthorized {
		t.Errorf("unregistered token: status = %d, want 401", code)
	}
}

// A well-formed 64-hex credential this server never issued opens nothing,
// because membership of THIS server's set is the only thing that passes; any
// non-member is equivalent by construction.
func TestAuth_RejectsAForeignToken(t *testing.T) {
	s := newTestServer(t)

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	if code := authProbe(t, s, "Bearer "+hex.EncodeToString(buf)); code != http.StatusUnauthorized {
		t.Errorf("foreign 64-hex token: status = %d, want 401", code)
	}
}

func TestAuth_AcceptsIssuedToken(t *testing.T) {
	s := newTestServer(t)
	s.SetBaseURL("http://127.0.0.1:34115")

	url, token, _, _ := s.EndpointFor(domain.Exchange{}, false)
	if url != "http://127.0.0.1:34115/mcp" {
		t.Fatalf("Endpoint url = %q", url)
	}
	if token == "" {
		t.Fatal("Endpoint returned empty token")
	}

	// A registered token passes auth (the streamable handler then responds; any
	// non-401 status proves the auth gate let it through).
	if code := authProbe(t, s, "Bearer "+token); code == http.StatusUnauthorized {
		t.Errorf("issued token rejected: status = %d, want != 401", code)
	}
}

func TestEndpoint_EmptyWhenNoBaseURL(t *testing.T) {
	s := newTestServer(t)
	url, token, verbs, _ := s.EndpointFor(domain.Exchange{}, true)
	if url != "" || token != "" || verbs != nil {
		t.Errorf("no base URL: Endpoint = (%q, %q, %v), want empty", url, token, verbs)
	}
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func TestAuth_EndpointForBindsDocumentOverHTTP(t *testing.T) {
	pageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!DOCTYPE html><html><head><title>Scoped Page</title></head><body><article><p>Article body over HTTP transport.</p></article></body></html>`))
	}))
	defer pageSrv.Close()

	s, ds := newTestServerWithDocs(t, newTestRegistry())
	buf := newBuffer(t, ds)
	doc, err := ds.Save(buf)
	if err != nil {
		t.Fatalf("Save buffer: %v", err)
	}

	mcpSrv := httptest.NewServer(s)
	defer mcpSrv.Close()
	s.SetBaseURL(mcpSrv.URL)

	mcpURL, token, _, _ := s.EndpointFor(domain.Exchange{Container: doc.UUID()}, false)
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-cli", Version: "v1"}, nil)
	session, err := client.Connect(context.Background(), &mcpsdk.StreamableClientTransport{
		Endpoint: mcpURL,
		HTTPClient: &http.Client{
			Transport: bearerRoundTripper{token: token, base: http.DefaultTransport},
		},
	}, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{
		Name:      "fetch_page",
		Arguments: map[string]any{"url": pageSrv.URL + "/article"},
	})
	if err != nil {
		t.Fatalf("CallTool(fetch_page): %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(fetch_page) returned tool error: %+v", res.Content)
	}
	reloaded, _ := ds.LoadByUUID(doc.UUID())
	if len(reloaded.Storable().Owns()) != 1 {
		t.Fatalf("document owns %d assets after HTTP fetch_page, want 1", len(reloaded.Storable().Owns()))
	}
}

// Over the real transport, add_to_answer writes into the exchange the bearer
// token was issued for: the call names no target. The verbs EndpointFor names
// are the tools the server lists, the write verbs left out for a run that may
// not write. Once the run has ended, its token is refused as unauthorised.
func TestAuth_EndpointForBindsTheExchangeOverHTTP(t *testing.T) {
	ex := domain.Exchange{Container: "0198c1a0-0001-7000-8000-000000000001", Block: "0198c1a0-0001-7000-8000-000000000020"}
	s, w, _ := newAnswerServer(t, newTestRegistry(), domain.Exchange{}, true)
	mcpSrv := httptest.NewServer(s)
	defer mcpSrv.Close()
	s.SetBaseURL(mcpSrv.URL)

	mcpURL, token, verbs, _ := s.EndpointFor(ex, true)
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-cli", Version: "v1"}, nil)
	session, err := client.Connect(context.Background(), &mcpsdk.StreamableClientTransport{
		Endpoint:   mcpURL,
		HTTPClient: &http.Client{Transport: bearerRoundTripper{token: token, base: http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer session.Close()

	listed, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if got := slices.Sorted(slices.Values(verbs)); !slices.Equal(got, names) {
		t.Errorf("EndpointFor names the verbs %v, want the listed tools %v", verbs, names)
	}
	_, dataToken, dataVerbs, _ := s.EndpointFor(ex, false)
	s.EndRun(dataToken)
	want := slices.DeleteFunc(names, func(n string) bool { return n == "add_to_answer" || n == "describe_answer" || n == "add_asset" })
	if got := slices.Sorted(slices.Values(dataVerbs)); !slices.Equal(got, want) {
		t.Errorf("a run that may not write is named %v, want %v", dataVerbs, want)
	}

	res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{
		Name:      "add_to_answer",
		Arguments: map[string]any{"content_type": "sieve/prose", "attrs": map[string]any{"content": "Go compiles."}},
	})
	if err != nil || res.IsError {
		t.Fatalf("CallTool(add_to_answer) = %+v, %v", res, err)
	}
	if len(w.calls) != 1 || w.calls[0].ex != ex {
		t.Errorf("appends = %+v, want one into %+v", w.calls, ex)
	}

	if written := s.EndRun(token); written != 1 {
		t.Errorf("EndRun = %d written, want 1", written)
	}
	req, _ := http.NewRequest(http.MethodPost, mcpURL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST after EndRun: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a request bearing an ended run's token got %d, want 401", resp.StatusCode)
	}
}

// A run that writes into a container gets a scratch directory of its own under
// sieve/{container}/, recorded with its symlinks resolved; another run on the
// same container gets another, a run that may not write or names no container
// gets none, and EndRun removes the run's directory and then the container's
// once it is empty.
func TestEndpoint_ScratchDirectoryLifecycle(t *testing.T) {
	const container = "0198c1a0-0001-7000-8000-000000000001"
	s, _, _ := newAnswerServer(t, newTestRegistry(), domain.Exchange{}, true)
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	s.scratch = scratchSpace{root: filepath.Join(link, "sieve")}
	ex := domain.Exchange{Container: container}

	_, one, _, dirOne := s.EndpointFor(ex, true)
	_, two, _, dirTwo := s.EndpointFor(ex, true)
	if want := filepath.Join(real, "sieve", container); filepath.Dir(dirOne) != want || filepath.Dir(dirTwo) != want {
		t.Fatalf("scratch dirs %q and %q, want resolved directories under %q", dirOne, dirTwo, want)
	}
	if dirOne == dirTwo {
		t.Fatalf("two runs share the scratch directory %q", dirOne)
	}
	if info, err := os.Stat(dirOne); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("scratch dir: %v, %v; want a 0700 directory", info, err)
	}
	if g, _ := s.grantOf(one); g.scratch != dirOne {
		t.Errorf("the grant records %q, want %q", g.scratch, dirOne)
	}
	for _, tc := range []struct {
		ex     domain.Exchange
		writes bool
	}{{ex, false}, {domain.Exchange{}, true}} {
		if _, tok, _, dir := s.EndpointFor(tc.ex, tc.writes); dir != "" {
			t.Errorf("EndpointFor(%+v, writes %v) gave the scratch directory %q, want none", tc.ex, tc.writes, dir)
		} else {
			s.EndRun(tok)
		}
	}

	s.EndRun(one)
	if _, err := os.Stat(dirOne); !os.IsNotExist(err) {
		t.Errorf("EndRun left %q (%v)", dirOne, err)
	}
	if _, err := os.Stat(dirTwo); err != nil {
		t.Errorf("ending one run removed another's directory: %v", err)
	}
	s.EndRun(two)
	if _, err := os.Stat(filepath.Dir(dirTwo)); !os.IsNotExist(err) {
		t.Errorf("the container directory outlived its last run (%v)", err)
	}
}

// EndJob ends at once every run issued for an exchange naming the job, and no other run; a job of
// "" ends nothing.
func TestAuth_EndJobEndsTheRunsOfThatJob(t *testing.T) {
	s, _, _ := newAnswerServer(t, newTestRegistry(), domain.Exchange{}, true)
	s.SetBaseURL("http://127.0.0.1:1")
	const doc = "0198c1a0-0001-7000-8000-000000000001"
	runs := map[string]domain.Exchange{
		"first of j1":  {Container: doc, Block: "0198c1a0-0001-7000-8000-000000000021", Job: "j1"},
		"second of j1": {Container: doc, Block: "0198c1a0-0001-7000-8000-000000000022", Job: "j1"},
		"of j2":        {Container: doc, Block: "0198c1a0-0001-7000-8000-000000000023", Job: "j2"},
		"of no job":    {Container: doc, Block: "0198c1a0-0001-7000-8000-000000000024"},
	}
	tokens := map[string]string{}
	for name, ex := range runs {
		_, tok, _, _ := s.EndpointFor(ex, false)
		if tok == "" {
			t.Fatalf("no token for the run %s", name)
		}
		tokens[name] = tok
	}
	s.EndJob("")
	s.EndJob("j1")
	for name, tok := range tokens {
		_, live := s.grantOf(tok)
		if want := runs[name].Job != "j1"; live != want {
			t.Errorf("the run %s is live %v, want %v", name, live, want)
		}
		s.EndRun(tok)
	}
}

// A symlink where sieve/ or sieve/{container}/ should be is refused, since the
// temp directory is shared; the run gets no scratch directory.
func TestEndpoint_ScratchRefusesASymlinkedParent(t *testing.T) {
	const container = "0198c1a0-0001-7000-8000-000000000001"
	s, _, _ := newAnswerServer(t, newTestRegistry(), domain.Exchange{}, true)
	for _, linked := range []string{"sieve", filepath.Join("sieve", container)} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "sieve"), 0o700); err != nil {
			t.Fatal(err)
		}
		if linked == "sieve" {
			_ = os.Remove(filepath.Join(root, "sieve"))
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(root, linked)); err != nil {
			t.Fatal(err)
		}
		s.scratch = scratchSpace{root: filepath.Join(root, "sieve")}
		if _, _, _, dir := s.EndpointFor(domain.Exchange{Container: container}, true); dir != "" {
			t.Errorf("%s as a symlink: scratch dir %q, want none", linked, dir)
		}
	}
}

// The startup sweep removes a run directory older than the longest run and
// keeps a younger one, which may be a live run of another instance; however
// short the longest run, nothing younger than the floor goes.
func TestSweepScratch_RemovesOnlyStaleRuns(t *testing.T) {
	s, _, _ := newAnswerServer(t, newTestRegistry(), domain.Exchange{}, true)
	ex := domain.Exchange{Container: "0198c1a0-0001-7000-8000-000000000001"}
	_, _, _, stale := s.EndpointFor(ex, true)
	_, _, _, fresh := s.EndpointFor(ex, true)
	old := time.Now().Add(-scratchSweepFloor - time.Minute)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	s.SweepScratch(time.Second)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the sweep kept the stale %q (%v)", stale, err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("the sweep removed the fresh %q: %v", fresh, err)
	}
}
