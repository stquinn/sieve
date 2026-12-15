package protocol

import (
	"fmt"
	"reflect"

	"sieve/sieve/domain"
)

// ResponseKind is what an endpoint's answer IS, which is not the same question as
// what the endpoint does: a mutation that answers with an HTML fragment is still
// an operation and still lives under /api.
type ResponseKind string

const (
	ResponseJSON     ResponseKind = "json"     // a typed body, described by the entry's Response type
	ResponseFragment ResponseKind = "fragment" // HTML for HTMX to swap in; the template is its contract
	ResponseNone     ResponseKind = "none"     // 204, or a body no caller reads
)

// EndpointEntry is one HTTP operation whose contract is typed data. Request
// describes every parameter the operation takes, whichever way they arrive — a
// field that is not a body property carries a query:"…" tag saying so — and is
// nil when the operation takes none.
type EndpointEntry struct {
	Method       string
	Path         string
	Request      reflect.Type
	Response     reflect.Type
	ResponseKind ResponseKind
	// AcceptsForm records that the operation also reads its parameters from an
	// application/x-www-form-urlencoded body under the same field names — one
	// contract in two encodings, which is how a single route serves both a typed
	// client and an HTMX dialog form. The generated spec advertises both request
	// content types for such an operation, so a client that posts a form is not
	// reading a spec that says only JSON is accepted.
	AcceptsForm bool
}

type endpointKey struct {
	method string
	path   string
}

// Registry is the typed HTTP contract itself: every typed endpoint, and the
// words the page names a feature or an ability with. Generation reflects over
// it rather than scraping handler source.
type Registry struct {
	endpoints     []EndpointEntry
	endpointIndex map[endpointKey]int
}

// NewRegistry builds the contract. It panics on a duplicate registration: the
// table is static, so a collision is a programming error.
func NewRegistry() *Registry {
	r := &Registry{endpointIndex: map[endpointKey]int{}}
	r.registerEndpoints()
	return r
}

func (r *Registry) registerEndpoints() {
	// The note/folder family is reached from HTMX dialogs as well as from typed
	// callers, so each of these reads a urlencoded body too (requesthandlers'
	// requestBody is the one door both encodings come through).
	r.addEndpoint(EndpointEntry{
		Method: "PATCH", Path: "/api/note/{id}",
		Request: reflect.TypeOf(NotePatchRequest{}), ResponseKind: ResponseFragment,
		AcceptsForm: true,
	})
	r.addEndpoint(EndpointEntry{
		Method: "POST", Path: "/api/folder",
		Request: reflect.TypeOf(FolderCreateRequest{}), ResponseKind: ResponseFragment,
		AcceptsForm: true,
	})
	r.addEndpoint(EndpointEntry{
		Method: "PATCH", Path: "/api/folder/{id}",
		Request: reflect.TypeOf(FolderPatchRequest{}), ResponseKind: ResponseFragment,
		AcceptsForm: true,
	})
	r.addEndpoint(EndpointEntry{
		Method: "DELETE", Path: "/api/document/{uuid}/asset/{key}",
		Request: reflect.TypeOf(AssetDeleteRequest{}), ResponseKind: ResponseNone,
	})
}

func (r *Registry) addEndpoint(e EndpointEntry) {
	key := endpointKey{method: e.Method, path: e.Path}
	if _, exists := r.endpointIndex[key]; exists {
		panic(fmt.Sprintf("protocol: endpoint %s %s registered twice", e.Method, e.Path))
	}
	r.endpointIndex[key] = len(r.endpoints)
	r.endpoints = append(r.endpoints, e)
}

// Endpoint looks an endpoint up by method and route pattern (the chi pattern,
// with its parameters, not a filled-in path).
func (r *Registry) Endpoint(method, path string) (EndpointEntry, bool) {
	i, ok := r.endpointIndex[endpointKey{method: method, path: path}]
	if !ok {
		return EndpointEntry{}, false
	}
	return r.endpoints[i], true
}

// Endpoints returns every typed endpoint in registration order, as a copy.
func (r *Registry) Endpoints() []EndpointEntry {
	return append([]EndpointEntry(nil), r.endpoints...)
}

// Features returns every text-service feature word — the BROWSER-FACING
// vocabulary, published so the client has a constant to name a producer with
// instead of a string literal. It gates nothing: what a control frame is allowed
// to switch is decided by what registered an inspector, and a word here that
// nothing registers is refused on arrival like any other unknown feature.
//
// The registry owns the list because a feature is DATA on a bound call, so this
// is the only place the two halves of the app can agree on which words exist.
func (r *Registry) Features() []string {
	return []string{domain.FeatureSpellCheck, domain.FeatureFind}
}

// Abilities returns every ability word: what a load answer's abilities may name.
// The feature words are abilities too, each governing its own producer's run.
func (r *Registry) Abilities() []string {
	return []string{domain.FeatureFind, domain.AbilityReplace, domain.FeatureSpellCheck, domain.AbilityTranscribe, domain.AbilityDescribe}
}
