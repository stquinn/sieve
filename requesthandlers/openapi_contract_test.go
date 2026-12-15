package requesthandlers

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"sieve/sieve/protocol"
)

// openAPIContract is the committed docs/openapi.yaml as a test reads it. The
// generated spec is what other programs are told to expect; these tests answer
// the question generation alone cannot — whether the running handlers agree with
// it. Generation is checked against the registry in sieve/protocol/gen; this is
// checked against real responses.
type openAPIContract struct {
	Paths      map[string]map[string]openAPIOperation `yaml:"paths"`
	Components struct {
		Schemas map[string]map[string]interface{} `yaml:"schemas"`
	} `yaml:"components"`
}

type openAPIOperation struct {
	Responses map[string]struct {
		Content map[string]struct {
			Schema map[string]interface{} `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"responses"`
}

func loadOpenAPIContract(t *testing.T) openAPIContract {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "docs", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read the committed spec: %v", err)
	}
	var contract openAPIContract
	if err := yaml.Unmarshal(raw, &contract); err != nil {
		t.Fatalf("the committed spec is not YAML: %v", err)
	}
	if len(contract.Paths) == 0 {
		t.Fatal("the committed spec describes no operations")
	}
	return contract
}

// mediaTypes is every content type the spec says a 200 can arrive in.
func (c openAPIContract) mediaTypes(t *testing.T, method, path string) []string {
	t.Helper()
	operation, ok := c.Paths[path][strings.ToLower(method)]
	if !ok {
		t.Fatalf("the spec describes no %s on %s", method, path)
	}
	media := []string{}
	for name := range operation.Responses["200"].Content {
		media = append(media, name)
	}
	return media
}

// answer sends one request and returns what a client would see: status, the
// media type it arrived in, and the body.
func answer(t *testing.T, method, url, contentType, body string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(raw)
}

// The note and folder operations answer HYPERMEDIA, and their entries say so.
// The check is the one a client would make: the spec publishes text/html for
// them, and the running handler really answers in it — a JSON body arriving
// where the spec promised a fragment would break every HTMX swap that consumes
// it while the spec still read as correct.
func TestOpenAPI_FragmentOperationsAnswerTheMediaTypeTheyPublish(t *testing.T) {
	contract := loadOpenAPIContract(t)
	srv, sp := newItemServer(t)

	doc := newBuffer(t, sp.Documents)
	doc, err := sp.Documents.Save(doc)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if status, _, body := answer(t, http.MethodPost, srv.URL+"/api/folder", "application/json", `{"name":"Ideas"}`); status != http.StatusOK {
		t.Fatalf("folder create status %d: %s", status, body)
	}
	folder := folderID(t, sp, "Ideas")
	if folder == "" {
		t.Fatal("the created folder is not in the tree")
	}

	for _, call := range []struct {
		method, pattern, url, contentType, body string
	}{
		{http.MethodPatch, "/api/note/{id}", srv.URL + "/api/note/" + doc.UUID(), "application/json", `{"name":"Renamed"}`},
		{http.MethodPost, "/api/folder", srv.URL + "/api/folder", "application/x-www-form-urlencoded", "name=From+Form"},
		{http.MethodPatch, "/api/folder/{id}", srv.URL + "/api/folder/" + folder, "application/json", `{"name":"Later"}`},
	} {
		t.Run(call.method+" "+call.pattern, func(t *testing.T) {
			entry, registered := protocol.NewRegistry().Endpoint(call.method, call.pattern)
			if !registered {
				t.Fatalf("%s %s is not in the registry", call.method, call.pattern)
			}
			if entry.ResponseKind != protocol.ResponseFragment {
				t.Fatalf("%s %s is registered as %s, not a fragment", call.method, call.pattern, entry.ResponseKind)
			}
			if media := contract.mediaTypes(t, call.method, call.pattern); len(media) != 1 || media[0] != "text/html" {
				t.Fatalf("the spec publishes %v for %s %s, want only text/html", media, call.method, call.pattern)
			}

			status, media, body := answer(t, call.method, call.url, call.contentType, call.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d (%s)", status, body)
			}
			if !strings.HasPrefix(media, "text/html") {
				t.Errorf("content type = %q, want the text/html the spec publishes", media)
			}
		})
	}
}

// Whichever kind an endpoint's answer IS, the spec must publish that kind for
// it: a registered endpoint the spec describes in another media type would send
// a client to the wrong parser.
func TestOpenAPI_PublishesEveryRegisteredEndpointInItsDeclaredKind(t *testing.T) {
	contract := loadOpenAPIContract(t)
	want := map[protocol.ResponseKind]string{
		protocol.ResponseJSON:     "application/json",
		protocol.ResponseFragment: "text/html",
	}
	for _, entry := range protocol.NewRegistry().Endpoints() {
		media, published := want[entry.ResponseKind]
		if !published {
			continue // a 204 or an unread body has no shape to publish
		}
		if got := contract.mediaTypes(t, entry.Method, entry.Path); len(got) != 1 || got[0] != media {
			t.Errorf("%s %s answers %s, but the spec publishes %v",
				entry.Method, entry.Path, entry.ResponseKind, got)
		}
	}
}
