package domain

import (
	"reflect"
	"testing"
)

// The identity invariant is TWO-SIDED: a block's minted/given id must live on the
// ID field AND be mirrored into Attrs["id"]. Both the WYSIWYG wire
// (buildSieveBlockHTML reads Attrs["id"] — a missing one makes the block vanish on
// load) and the fenced serializer (SerializeYaml(Attrs) writes `id:` FROM Attrs)
// read the id out of Attrs, never the ID field. A minted id that lived only on ID
// disappeared on both load and save — the id-less-code-block bug.

func TestNewSieveBlock_mirrorsMintedIDIntoAttrs(t *testing.T) {
	b := NewSieveBlock("code", "", map[string]interface{}{"source": "x := 1"})
	if b.ID == "" {
		t.Fatal("expected a minted id on the ID field")
	}
	if got, _ := b.Attrs["id"].(string); got != b.ID {
		t.Fatalf("Attrs[\"id\"] = %q, want it mirrored to ID %q", got, b.ID)
	}
}

func TestNewSieveBlock_mirrorsGivenIDIntoAttrs(t *testing.T) {
	b := NewSieveBlock("code", "co-abc", map[string]interface{}{"source": "x"})
	if got, _ := b.Attrs["id"].(string); got != "co-abc" {
		t.Fatalf("Attrs[\"id\"] = %q, want the given id co-abc", got)
	}
}

func TestNewSieveBlock_nilAttrsGetsID(t *testing.T) {
	b := NewSieveBlock("code", "co-1", nil)
	if got, _ := b.Attrs["id"].(string); got != "co-1" {
		t.Fatalf("Attrs[\"id\"] = %q, want co-1 (fresh map)", got)
	}
}

// Copy-on-write: the prose processor builds throwaway blocks from LIVE attrs maps
// (prose_processor.go), so writing the id must never mutate the caller's map.
func TestNewSieveBlock_doesNotMutateCallerAttrs(t *testing.T) {
	caller := map[string]interface{}{"source": "x"}
	NewSieveBlock("code", "", caller)
	if _, present := caller["id"]; present {
		t.Fatal("NewSieveBlock mutated the caller's attrs map (must copy-on-write)")
	}
}

// Typed attr accessors (spec #5): kind-agnostic storage, typed reads — so a
// typo or shape change is a compile error / empty string, not a silent panic.
// They front the single Attrs payload bag that every kind shares.
func TestSieveBlock_TypedAccessors(t *testing.T) {
	b := SieveBlock{
		ID:   "co-1",
		Kind: "code",
		Attrs: map[string]interface{}{
			"source":   "fmt.Println()",
			"status":   "complete",
			"ref":      "pr-1,pr-2",
			"language": "go",
		},
	}

	if got := b.Source(); got != "fmt.Println()" {
		t.Errorf("Source() = %q, want %q", got, "fmt.Println()")
	}
	if got := b.Status(); got != "complete" {
		t.Errorf("Status() = %q, want %q", got, "complete")
	}
	if got := b.Ref(); got != "pr-1,pr-2" {
		t.Errorf("Ref() = %q, want %q", got, "pr-1,pr-2")
	}
	if got := b.StringAttr("language"); got != "go" {
		t.Errorf("StringAttr(language) = %q, want %q", got, "go")
	}

	pr := SieveBlock{ID: "pr-1", Kind: "prose", Attrs: map[string]interface{}{"content": "verbatim prose body"}}
	if got := pr.Content(); got != "verbatim prose body" {
		t.Errorf("Content() = %q, want %q", got, "verbatim prose body")
	}
}

// Missing/nil/wrong-type attrs return "" rather than panicking — the whole point
// of the typed accessor over a raw b.Attrs["x"].(string) cast.
func TestSieveBlock_TypedAccessors_SafeOnMissing(t *testing.T) {
	var b SieveBlock // nil Attrs
	if got := b.Source(); got != "" {
		t.Errorf("Source() on nil attrs = %q, want empty", got)
	}

	b2 := SieveBlock{Attrs: map[string]interface{}{"status": 42}} // wrong type
	if got := b2.Status(); got != "" {
		t.Errorf("Status() on non-string = %q, want empty", got)
	}
	if got := b2.StringAttr("nope"); got != "" {
		t.Errorf("StringAttr(missing) = %q, want empty", got)
	}
}

// Clone shares no map or slice with the block at any depth, whatever shape the
// attrs take: a write anywhere in the copy leaves the block as it was.
func TestSieveBlock_CloneSharesNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value func() any
		write func(v any)
	}{
		{"a nested map", func() any {
			return map[string]interface{}{"face": map[string]interface{}{"title": "t"}}
		}, func(v any) {
			v.(map[string]interface{})["face"].(map[string]interface{})["title"] = "changed"
		}},
		{"stored elements", func() any {
			return []interface{}{map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"id": "e", "content": "c"}}}
		}, func(v any) {
			v.([]interface{})[0].(map[string]interface{})["attrs"].(map[string]interface{})["content"] = "changed"
		}},
		{"typed elements", func() any {
			return Elements{{ID: "e", Kind: "prose", Attrs: map[string]interface{}{"id": "e", "tags": []string{"a"}}}}
		}, func(v any) {
			v.(Elements)[0].Attrs["tags"].([]string)[0] = "changed"
		}},
		{"a typed map", func() any { return map[string]string{"k": "v"} }, func(v any) {
			v.(map[string]string)["k"] = "changed"
		}},
		{"a slice of maps", func() any { return []map[string]interface{}{{"k": "v"}} }, func(v any) {
			v.([]map[string]interface{})[0]["k"] = "changed"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := SieveBlock{ID: "b", Kind: "k", Attrs: map[string]interface{}{"v": tc.value()}, Aliases: []string{"a"}}
			want := SieveBlock{ID: "b", Kind: "k", Attrs: map[string]interface{}{"v": tc.value()}, Aliases: []string{"a"}}

			cp := orig.Clone()
			if !reflect.DeepEqual(cp, want) {
				t.Fatalf("Clone = %#v, want %#v", cp, want)
			}
			tc.write(cp.Attrs["v"])
			cp.Aliases[0] = "changed"
			if !reflect.DeepEqual(orig, want) {
				t.Errorf("a write to the copy reached the block: %#v", orig)
			}
		})
	}
}

// Clone keeps a nil map or slice nil and shares a scalar.
func TestSieveBlock_CloneKeepsNilAndScalars(t *testing.T) {
	attrs := map[string]interface{}{"nilMap": map[string]interface{}(nil), "nilList": []interface{}(nil), "nil": nil, "n": 3, "s": "x"}
	if got := (SieveBlock{Attrs: attrs}).Clone().Attrs; !reflect.DeepEqual(got, attrs) {
		t.Errorf("Clone attrs = %#v, want %#v", got, attrs)
	}
}
