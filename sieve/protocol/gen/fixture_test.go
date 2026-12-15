package gen

import (
	"reflect"

	"sieve/sieve/protocol"
)

// The types below are the emitters' FIXTURE CONTRACT: a contract small enough to
// read a whole golden file of, exercising each shape the real one contains — an
// embedded payload, a slice, a map, a pointer, a doc: tag, a query: tag.
//
// They live in this package so the godoc walk finds them exactly the way it
// finds the real declarations, which is also what lets the missing-comment rule
// be tested with a type that genuinely has no comment.

// FixtureContent is the body a fixture patch answers with.
type FixtureContent struct {
	Body  string            `json:"body"`
	Marks map[string]string `json:"marks,omitempty" doc:"an open bag of annotations"`
}

// FixturePatchRequest changes a fixture thing's name.
type FixturePatchRequest struct {
	Owner   string   `json:"owner" query:"owner" doc:"who is asking; a query parameter, not a body field"`
	Name    string   `json:"name" doc:"the new name"`
	Details []string `json:"details,omitempty" doc:"lines the client may show"`
	Silent  *bool    `json:"silent,omitempty" doc:"absent leaves the client's own preference alone"`
}

// FixtureCreateRequest makes a fixture thing. Every field travels in the body,
// so this type's own component IS the request body the operation references —
// which FixturePatchRequest, split across the query string, deliberately is not.
type FixtureCreateRequest struct {
	Name string `json:"name" doc:"what to call it"`
}

// FixturePatchResponse reports the version the patch produced. It EMBEDS the
// content, so the content's fields sit at the response's top level.
type FixturePatchResponse struct {
	FixtureContent
	Version int `json:"version"`
}

type FixtureUndocumentedRequest struct {
	Name string `json:"name"`
}

// fixtureContract is the small contract the emitter goldens are rendered from. It
// declares no home package, so the goldens carry the fixture's own prose and
// nothing quoted out of sieve/protocol — an edit to the real package's godoc
// must not fail an emitter's unit test.
func fixtureContract() Contract {
	return Contract{
		Endpoints: []protocol.EndpointEntry{
			{
				Method: "PATCH", Path: "/api/thing/{id}",
				Request:      reflect.TypeOf(FixturePatchRequest{}),
				Response:     reflect.TypeOf(FixturePatchResponse{}),
				ResponseKind: protocol.ResponseJSON,
			},
			{
				Method: "POST", Path: "/api/thing",
				Request:      reflect.TypeOf(FixtureCreateRequest{}),
				ResponseKind: protocol.ResponseFragment,
				AcceptsForm:  true,
			},
		},
		Features: []string{"fixture-check"},
		Routes: []Route{
			{Method: "GET", Pattern: "/ui/views/thing"},
			{Method: "PATCH", Pattern: "/api/thing/{id}"},
			{Method: "POST", Pattern: "/api/thing"},
		},
		Commands: []CommandWord{
			{Family: "fixture", Name: "do-a-thing", Description: "Do the fixture thing"},
			{Family: "fixture", Name: "undo-a-thing", Description: "Undo the fixture thing"},
			{Family: "other", Name: "elsewhere", Description: "A verb in a second family"},
		},
		AssetURLPrefix: "/ui/assets/",
	}
}
