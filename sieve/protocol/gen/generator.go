// Package gen turns the typed HTTP contract into the artifacts that publish it:
// the human-readable reference, the OpenAPI spec, and the JavaScript constants
// the browser half spells the contract's words with.
//
// It has THREE sources and invents nothing outside them:
//
//   - protocol.Registry, by reflection — the endpoints, the words and the payload shapes.
//   - The source itself, by go/doc — every description, because the registry
//     deliberately holds no prose. A registered type with no godoc comment fails
//     generation, naming itself.
//   - The assembled chi router, by chi.Walk — the route inventory, so the
//     documented surface is the served one.
//
// Every ordering is explicit and nothing timestamped is written, so regenerating
// without changing the contract produces byte-identical files — which is what
// lets a test assert the committed artifacts are current.
package gen

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// Artifact paths, relative to the directory Generate writes into.
const (
	APIMarkdownPath = "docs/API.md"
	OpenAPIPath     = "docs/openapi.yaml"
	ProtocolJSPath  = "frontend/src/static/generated/protocol.js"
)

// generatedBy is stamped at the top of every artifact. It names the command
// rather than a time or a toolchain: those would make two runs differ and turn
// the currency test into a false alarm.
const generatedBy = "tools/protocolgen"

// Generator renders the contract. Each artifact is a method, so an emitter can
// be exercised on its own against a small fixture contract.
type Generator struct {
	contract Contract
	docs     *DocIndex
	schemas  *SchemaSet
}

// New builds the generator over a checkout: it gathers the live contract, opens
// the module's source for godoc, and resolves every registered payload type to a
// schema — which is where an undocumented type is caught, before a single byte
// is written.
func New(m Module) (*Generator, error) {
	contract, err := NewContract()
	if err != nil {
		return nil, err
	}
	return NewFor(m, contract)
}

// NewFor builds the generator over a contract supplied by the caller. It is how
// the emitters are tested: a fixture contract with a handful of endpoints renders
// through exactly the code the real one does.
func NewFor(m Module, contract Contract) (*Generator, error) {
	docs := NewDocIndex(m)
	g := &Generator{
		contract: contract,
		docs:     docs,
		schemas:  NewSchemaSet(docs),
	}
	if err := g.resolve(); err != nil {
		return nil, err
	}
	return g, nil
}

// resolve walks every registered payload into the schema set. It runs once, up
// front, so a contract naming a type nothing documents fails before any artifact
// exists — a half-written docs/API.md is worse than none.
func (g *Generator) resolve() error {
	if g.contract.DeclaredIn != "" {
		if _, err := g.docs.Load(g.contract.DeclaredIn); err != nil {
			return err
		}
	}
	for _, e := range g.contract.Endpoints {
		for _, t := range []reflect.Type{e.Request, e.Response} {
			if t == nil {
				continue
			}
			if _, err := g.schemas.Add(t); err != nil {
				return fmt.Errorf("endpoint %s %s: %w", e.Method, e.Path, err)
			}
		}
	}

	if missing := g.schemas.Undocumented(); len(missing) > 0 {
		return fmt.Errorf(
			"the wire contract is not self-documenting — these registered types carry no godoc comment, "+
				"and the registry holds no prose to fall back on:\n  %s",
			strings.Join(missing, "\n  "))
	}
	return nil
}

// Generate writes all three artifacts under dir, creating directories as needed.
// It is the whole surface a caller needs: the command runs it against the
// checkout, and the currency test runs it against a temporary directory and
// diffs.
func (g *Generator) Generate(dir string) error {
	artifacts := []struct {
		path   string
		render func() ([]byte, error)
	}{
		{APIMarkdownPath, g.APIMarkdown},
		{OpenAPIPath, g.OpenAPI},
		{ProtocolJSPath, g.ProtocolJS},
	}
	for _, a := range artifacts {
		body, err := a.render()
		if err != nil {
			return fmt.Errorf("%s: %w", a.path, err)
		}
		full := filepath.Join(dir, filepath.FromSlash(a.path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (g *Generator) typeDoc(t reflect.Type) string {
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return g.docs.Type(t.PkgPath(), t.Name())
}
