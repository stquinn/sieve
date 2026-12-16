package domain

import (
	"regexp"
	"strings"

	"sieve/ident"
)

// AssetRoutes reads an asset written as the route the app serves it at rather
// than as an Address: /ui/assets/{uuid}/{key}, or the older /sieve/{uuid}/{key},
// either with an origin in front (wails://wails/…, http://localhost:34115/…) or
// without. These are spellings persisted content and rendered markup may carry.
// It builds the route the app serves today (URL), and Parse reads every route
// it builds.
type AssetRoutes struct{}

// AssetRoute is a route prefix the app serves files under.
type AssetRoute string

// AssetURLPrefix is the route prefix the app serves a container's assets under:
// an asset is at AssetURLPrefix + {container} + "/" + {key}, routed by
// requesthandlers/asset_handler.go.
const AssetURLPrefix AssetRoute = "/ui/assets/"

// The two route prefixes an asset route is spelled with.
const (
	servedAssetRoutePrefix = string(AssetURLPrefix)
	legacyAssetRoutePrefix = "/sieve/"
)

// URL is the served route of the asset addr names. addr must name a leaf; its
// key is written as it is stored. Only a running app answers it, so nothing
// persists one: a document names an asset by its Address.
func (AssetRoutes) URL(addr Address) string {
	return servedAssetRoutePrefix + addr.Container + "/" + addr.Leaf
}

// legacyAssetRoute matches the legacy route's whole shape (prefix, uuid
// segment, slash), never the bare prefix: "/sieve/" alone occurs in Go import
// paths (sieve/sieve/block), in repository URLs and in filesystem paths. The
// 36-character class is a pre-filter; ident.Valid is the gate.
var legacyAssetRoute = regexp.MustCompile(regexp.QuoteMeta(legacyAssetRoutePrefix) + `([0-9a-fA-F-]{36})/`)

// servedAssetRoute matches a served route with its uuid segment and key, and any
// origin in front of it.
var servedAssetRoute = regexp.MustCompile(`(?:[A-Za-z][A-Za-z0-9+.-]*://[^/\s"'<>()]*)?` +
	regexp.QuoteMeta(servedAssetRoutePrefix) + `[0-9a-fA-F-]{36}/[^\s"'<>()?#]+`)

// Contains reports whether s embeds either route prefix. It is a cheap
// pre-filter: Parse decides whether a route is really there.
func (AssetRoutes) Contains(s string) bool {
	return strings.Contains(s, servedAssetRoutePrefix) || strings.Contains(s, legacyAssetRoutePrefix)
}

// Parse finds an asset route anywhere in s, so one under any origin parses, and
// returns the leaf Address it names, query dropped. ok is false unless the
// container segment is one Sieve could have minted (ident.Valid) and a key
// follows it.
func (AssetRoutes) Parse(s string) (Address, bool) {
	for _, prefix := range [...]string{servedAssetRoutePrefix, legacyAssetRoutePrefix} {
		idx := strings.Index(s, prefix)
		if idx == -1 {
			continue
		}
		u, key, hasSlash := strings.Cut(s[idx+len(prefix):], "/")
		if !hasSlash || !ident.Valid(u) {
			continue
		}
		key, _, _ = strings.Cut(key, "?")
		if key != "" {
			return NewLeafAddress(u, key), true
		}
	}
	return Address{}, false
}

// RewriteLegacy rewrites every legacy route in s to the served one and leaves
// everything else byte-identical, including a "/sieve/" in an import path, a
// URL or a filesystem path. A candidate is rewritten only when its uuid segment
// is one Sieve could have minted (ident.Valid).
func (AssetRoutes) RewriteLegacy(s string) string {
	if !strings.Contains(s, legacyAssetRoutePrefix) {
		return s
	}
	return legacyAssetRoute.ReplaceAllStringFunc(s, func(match string) string {
		uuid := match[len(legacyAssetRoutePrefix) : len(match)-1]
		if !ident.Valid(uuid) {
			return match
		}
		return servedAssetRoutePrefix + uuid + "/"
	})
}

// ToAddresses rewrites every served route in s, with any origin in front of it,
// to the absolute Address it names, and leaves everything else as it is.
func (r AssetRoutes) ToAddresses(s string) string {
	if !strings.Contains(s, servedAssetRoutePrefix) {
		return s
	}
	return servedAssetRoute.ReplaceAllStringFunc(s, func(route string) string {
		addr, ok := r.Parse(route)
		if !ok {
			return route
		}
		return addr.String()
	})
}
