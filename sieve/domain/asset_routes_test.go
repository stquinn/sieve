package domain

import "testing"

// A real minted-shape uuid: AssetRoutes reads a route only when its segment
// passes ident.Valid, so every fixture route must carry one.
const testAssetUUID = "0197b1f4-2c3d-7a8b-9c0d-1e2f3a4b5c6d"

func TestAssetRoutes_Contains(t *testing.T) {
	cases := []struct {
		name string
		s    string
		want bool
	}{
		{"served route", "/ui/assets/" + testAssetUUID + "/im.png", true},
		{"legacy route", "/sieve/" + testAssetUUID + "/im.png", true},
		{"neither", "https://example.com/im.png", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (AssetRoutes{}).Contains(c.s); got != c.want {
				t.Errorf("Contains(%q) = %v, want %v", c.s, got, c.want)
			}
		})
	}
}

// RewriteLegacy moves a legacy route forward and leaves every "/sieve/" that is
// not one byte-identical: the migrator flushes synchronously, so a rewrite of a
// Go import path, a repository URL or a filesystem path would reach disk.
func TestAssetRoutes_RewriteLegacy(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"a legacy route", "/sieve/" + testAssetUUID + "/im-1.png", "/ui/assets/" + testAssetUUID + "/im-1.png"},
		{"a served route", "/ui/assets/" + testAssetUUID + "/im-1.png", "/ui/assets/" + testAssetUUID + "/im-1.png"},
		{"Go import paths",
			"package x\n\nimport (\n\t\"sieve/sieve/block\"\n\t\"sieve/sieve/editor\"\n)\n",
			"package x\n\nimport (\n\t\"sieve/sieve/block\"\n\t\"sieve/sieve/editor\"\n)\n"},
		{"a repository URL",
			"tracked at https://git.stephenquinn.ie/stephen/sieve/issues/19 — see the thread",
			"tracked at https://git.stephenquinn.ie/stephen/sieve/issues/19 — see the thread"},
		{"a filesystem path",
			"open /home/stephen/Development/projects/sieve/sieve/editor/x.go",
			"open /home/stephen/Development/projects/sieve/sieve/editor/x.go"},
		{"only the route in mixed prose",
			"from sieve/sieve/block, see ![shot](/sieve/" + testAssetUUID + "/img.png) and https://git.stephenquinn.ie/stephen/sieve/issues/19",
			"from sieve/sieve/block, see ![shot](/ui/assets/" + testAssetUUID + "/img.png) and https://git.stephenquinn.ie/stephen/sieve/issues/19"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (AssetRoutes{}).RewriteLegacy(c.in); got != c.want {
				t.Errorf("RewriteLegacy(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
		})
	}
}

func TestAssetRoutes_Parse(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantFile string
		wantOK   bool
	}{
		{"served route", "/ui/assets/" + testAssetUUID + "/diagram.png", "diagram.png", true},
		{"served route with query string", "/ui/assets/" + testAssetUUID + "/diagram.png?t=12345", "diagram.png", true},
		{"legacy route", "/sieve/" + testAssetUUID + "/flow.svg", "flow.svg", true},
		{"legacy route with query string", "/sieve/" + testAssetUUID + "/flow.svg?v=1", "flow.svg", true},
		{"a route under an absolute origin", "wails://wails/ui/assets/" + testAssetUUID + "/diagram.png", "diagram.png", true},
		{"a container segment that is not a uuid", "/ui/assets/doc-uuid-1/diagram.png", "", false},
		{"a legacy-prefixed path that is not a route", "/sieve/img/logo.png", "", false},
		{"no filename in route", "/ui/assets/" + testAssetUUID + "/", "", false},
		{"not an asset route", "https://example.com/images/diagram.png", "", false},
		{"empty string", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := (AssetRoutes{}).Parse(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("Parse(%q) ok = %v, want %v", tc.input, ok, tc.wantOK)
			}
			if want := NewLeafAddress(testAssetUUID, tc.wantFile); tc.wantOK && !got.Equal(want) {
				t.Errorf("Parse(%q) = %v, want %v", tc.input, got, want)
			}
		})
	}
}

// ToAddresses rewrites each served route, origin and all, to its address and
// leaves the rest of the text alone.
func TestAssetRoutes_ToAddresses(t *testing.T) {
	in := "![a](wails://wails/ui/assets/" + testAssetUUID + "/a.png) and ![b](/ui/assets/" + testAssetUUID + "/b.png) and https://example.com/c.png"
	got := (AssetRoutes{}).ToAddresses(in)
	want := "![a](sieve://" + testAssetUUID + "/a.png) and ![b](sieve://" + testAssetUUID + "/b.png) and https://example.com/c.png"
	if got != want {
		t.Errorf("ToAddresses\n got %q\nwant %q", got, want)
	}
}

func TestAssetRoutes_URL_BuildsTheServedRoute(t *testing.T) {
	got := (AssetRoutes{}).URL(NewLeafAddress(testAssetUUID, "im-1.png"))
	if want := "/ui/assets/" + testAssetUUID + "/im-1.png"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// A served route that reaches persisted content (a prose embed, a pasted
// render) is read back by Parse, with or without the origin the browser puts
// in front.
func TestAssetRoutes_URL_IsReadBackAsItsAddress(t *testing.T) {
	addr := NewLeafAddress(testAssetUUID, "im-1.png")
	for _, route := range []string{(AssetRoutes{}).URL(addr), "wails://wails" + (AssetRoutes{}).URL(addr)} {
		if got, ok := (AssetRoutes{}).Parse(route); !ok || !got.Equal(addr) {
			t.Errorf("Parse(%q) = %v, %v; want %v", route, got, ok, addr)
		}
	}
}
