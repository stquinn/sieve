package protocol

import (
	"reflect"
	"testing"
)

// The channel razor moved these operations onto a wire. Leaving the endpoint
// registered would keep generating a contract for a route nobody serves, which is
// how a deleted endpoint comes back as documentation.
func TestRegistry_RazoredEndpointsAreAbsent(t *testing.T) {
	r := NewRegistry()
	for _, e := range []struct{ method, path string }{
		{"GET", "/api/document/export"},
		{"POST", "/api/document/paste"},
		{"POST", "/api/document/detect-extractions"},
		{"GET", "/api/jobs"},
		{"POST", "/api/jobs/{kind}/{id}"},
		{"GET", "/api/document/load"},
		{"POST", "/api/document/save"},
	} {
		if _, ok := r.Endpoint(e.method, e.path); ok {
			t.Errorf("%s %s is still registered", e.method, e.path)
		}
	}
}

func TestRegistry_DuplicateEndpointPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("registering an endpoint twice was accepted")
		}
	}()
	r := NewRegistry()
	r.addEndpoint(EndpointEntry{Method: "PATCH", Path: "/api/note/{id}", ResponseKind: ResponseFragment})
}

// An endpoint earns a registry entry by having typed data in some direction —
// that type is where its documentation lives. One with neither has nowhere to be
// documented and belongs in the route inventory instead.
func TestRegistry_EveryEndpointCarriesATypedContract(t *testing.T) {
	for _, e := range NewRegistry().Endpoints() {
		if e.Request == nil && e.Response == nil {
			t.Errorf("%s %s has neither a request nor a response type", e.Method, e.Path)
		}
		if e.ResponseKind == ResponseJSON && e.Response == nil {
			t.Errorf("%s %s answers json but names no response type", e.Method, e.Path)
		}
		if e.ResponseKind != ResponseJSON && e.Response != nil {
			t.Errorf("%s %s names a response type but answers %s", e.Method, e.Path, e.ResponseKind)
		}
	}
}

// AcceptsForm is what the generated spec advertises a second request encoding
// off, so the flag has to match which handlers actually read a urlencoded body
// (requesthandlers' requestBody). An endpoint that grows form-reading and does
// not declare it here ships a spec saying only JSON is accepted.
func TestRegistry_EndpointsDeclareTheEncodingsTheyAccept(t *testing.T) {
	form := map[string]bool{
		"PATCH /api/note/{id}":   true,
		"POST /api/folder":       true,
		"PATCH /api/folder/{id}": true,
	}
	for _, e := range NewRegistry().Endpoints() {
		key := e.Method + " " + e.Path
		if e.AcceptsForm != form[key] {
			t.Errorf("%s AcceptsForm = %v, want %v", key, e.AcceptsForm, form[key])
		}
	}
}

func TestRegistry_EndpointLookup(t *testing.T) {
	r := NewRegistry()
	entry, ok := r.Endpoint("DELETE", "/api/document/{uuid}/asset/{key}")
	if !ok {
		t.Fatal("asset delete is not registered")
	}
	if entry.Request != reflect.TypeOf(AssetDeleteRequest{}) {
		t.Errorf("asset delete request type is %v", entry.Request)
	}
	if entry.ResponseKind != ResponseNone {
		t.Errorf("asset delete answers %s", entry.ResponseKind)
	}
	if entry, ok := r.Endpoint("POST", "/api/nothing"); ok || entry != (EndpointEntry{}) {
		t.Errorf("unknown endpoint answered %#v, %v", entry, ok)
	}
	// The key is the route PATTERN, not a filled-in path.
	if _, ok := r.Endpoint("PATCH", "/api/note/9f2b"); ok {
		t.Error("a concrete path matched a parameterised pattern")
	}
}

// The contract cannot be edited through what a lookup hands back.
func TestRegistry_ExposesCopies(t *testing.T) {
	r := NewRegistry()
	endpoints := r.Endpoints()
	endpoints[0].Path = "/mutated"
	if r.Endpoints()[0].Path == "/mutated" {
		t.Error("editing a returned endpoint changed the registry")
	}
}
