// Package protocol is the single source of truth for Sieve's typed HTTP
// contract: the typed bodies of the JSON endpoints, the served-asset route, and
// the feature and ability words the page names producers with.
//
// Prose lives at the DECLARATION SITE, never in the Registry. Every endpoint
// type carries a godoc comment — that comment is the documentation of record,
// rendered by `go doc sieve/sieve/protocol` and extracted verbatim by
// tools/protocolgen via go/doc — and every field whose meaning is not obvious
// from its name carries a doc:"…" tag beside its json:"…" tag. The Registry
// carries wire metadata only (method, path, request and response types,
// response kind), so there is exactly one place a contract can be described and
// it is next to the code that implements it.
//
// Two rules bound the package:
//
//   - Position in the DAG — protocol imports nothing from the tree but domain/.
//     requesthandlers and the root wire themselves to it, and block/processors
//     renders asset routes through NewAssetURL; nothing below it may import it.
//     A payload type owned by domain/ is REFERENCED, never re-declared here.
//   - What earns a Registry entry — an endpoint does when its contract is typed
//     data in either direction (a request body or parameter set, or a typed
//     response). Endpoints with neither are hypermedia: their contract is the
//     template, and they appear in the route inventory that chi.Walk produces,
//     not here. An operation on a container is a bound call and what the app
//     tells the page is a Wails event; neither is declared here.
//
// Changing anything here means regenerating what publishes it:
//
//	go generate ./sieve/protocol
package protocol

//go:generate go run -tags purego sieve/tools/protocolgen
