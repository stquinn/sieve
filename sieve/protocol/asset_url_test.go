package protocol

import (
	"testing"

	"sieve/sieve/domain"
)

const testAssetUUID = "0197b1f4-2c3d-7a8b-9c0d-1e2f3a4b5c6d"

func TestNewAssetURL_BuildsTheServedRoute(t *testing.T) {
	got := NewAssetURL(domain.NewLeafAddress(testAssetUUID, "im-1.png"))
	if want := AssetURL("/ui/assets/" + testAssetUUID + "/im-1.png"); got != want {
		t.Errorf("NewAssetURL = %q, want %q", got, want)
	}
}

// A served route that reaches persisted content (a prose embed, a pasted
// render) is read back by domain.AssetRoutes; the route this package builds
// must be one it reads, with or without the origin the browser puts in front.
func TestNewAssetURL_IsReadBackAsItsAddress(t *testing.T) {
	addr := domain.NewLeafAddress(testAssetUUID, "im-1.png")
	for _, route := range []string{string(NewAssetURL(addr)), "wails://wails" + string(NewAssetURL(addr))} {
		if got, ok := (domain.AssetRoutes{}).Parse(route); !ok || !got.Equal(addr) {
			t.Errorf("AssetRoutes.Parse(%q) = %v, %v; want %v", route, got, ok, addr)
		}
	}
}
