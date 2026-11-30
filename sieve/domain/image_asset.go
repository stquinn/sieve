package domain

import "sieve/store"

// ImageAsset is a binary asset (image, voice note) stored in the Store.
// It wraps an AssetStorable returned by the Store — never constructed directly.
type ImageAsset struct {
	S store.AssetStorable
}

// Key is the asset's key within its owner: the leaf of its Address.
func (a *ImageAsset) Key() string { return a.S.Key() }

// Encoding is the inferred encoding of the asset bytes (Raw, Base64, etc).
// Inferred by the Store from magic bytes at Create time.
func (a *ImageAsset) Encoding() store.Encoding { return a.S.Encoding() }

// Storable returns the underlying AssetStorable for Store operations.
func (a *ImageAsset) Storable() store.AssetStorable { return a.S }
