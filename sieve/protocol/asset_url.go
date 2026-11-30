package protocol

import "sieve/sieve/domain"

// AssetURLPrefix is the route prefix the app serves a container's assets under:
// an asset is at AssetURLPrefix + {container} + "/" + {key}, routed by
// requesthandlers/asset_handler.go. The generated protocol.js publishes it as
// ASSET_URL_PREFIX.
const AssetURLPrefix = "/ui/assets/"

// AssetURL is the served route of one asset. Only a running app answers it, so
// nothing persists one: a document names an asset by its domain.Address.
type AssetURL string

// NewAssetURL is the served route of the asset addr names. addr must name a
// leaf; its key is written as it is stored.
func NewAssetURL(addr domain.Address) AssetURL {
	return AssetURL(AssetURLPrefix + addr.Container + "/" + addr.Leaf)
}
