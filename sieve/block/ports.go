package block

import (
	"time"

	"sieve/sieve/domain"
)

// Port interfaces are the contract block processors depend on. Concrete services
// implement them; the composition root wires them into BlockServices, so no
// processor imports a concrete service.

// DocumentsPort is the document load/save surface processors use.
type DocumentsPort interface {
	LoadByUUID(uuid string) (domain.Document, error)
	Save(d domain.Document) (domain.Document, error)
}

// AssetsPort is the binary-asset surface processors use. It carries both halves
// of an asset's life: a kind that holds a file also has to read the bytes back to
// hand them on.
//
// A file is kept for its owner, named by uuid, in whatever category the store
// holds that owner; no caller chooses one.
type AssetsPort interface {
	// Save keeps data as the asset assetKey of the container ownerUUID.
	Save(ownerUUID, assetKey string, data []byte) (*domain.ImageAsset, error)
	// Mint saves data as a NEW asset of the container ownerUUID, keyed from
	// preferredName and made unique within the container, and returns the key it
	// was kept under, which always has an extension.
	Mint(ownerUUID, preferredName string, data []byte) (key string, err error)
	// OwnedKeys returns the key of every asset the container ownerUUID holds.
	OwnedKeys(ownerUUID string) ([]string, error)
	// PageAssetAddress returns the absolute sieve://{uuid}/{key} address of the
	// page asset fetched for rawURL when container ownerUUID holds one, else empty.
	PageAssetAddress(ownerUUID, rawURL string) string
	ServeAssetData(docUUID, filename string) ([]byte, error)
	// Delete removes the asset filename of the container ownerUUID, irreversibly,
	// whether or not a block holds it.
	Delete(ownerUUID, filename string) error
}

// NodesPort is the address-resolution surface processors use: one method,
// coordinate -> NodeDescriptor. editor.Router implements it and the composition
// root injects it.
//
// It takes a TYPED coordinate: a reference's uri arrives off disk as text, so the
// processor parses it at its own door, and a uri that is not a Sieve coordinate
// is a malformed reference the block reports rather than something the resolver
// is asked about.
//
// domain.ErrNodeNotFound — a well-formed address nothing holds — is DANGLING, a
// normal state a block renders as a cached face with a missing marker, never a
// failure it reports.
type NodesPort = domain.NodeResolver

// StatePort is the settings-read surface processors use.
type StatePort interface {
	LoadSettings() domain.Settings
	// ActiveThemeVars returns the effective variables of the currently configured
	// theme (store-local override first, then embedded builtins, with
	// LookAndFeel.Overrides() applied on top). Processors that theme their output
	// (e.g. the diagram render job's PlantUML preamble) read it.
	ActiveThemeVars() domain.ThemeVars
}

// LinkPreviewPort is the URL-metadata surface processors use. FetchTitle's
// deadline is the caller's to set: a background job can wait for a slow site, a
// paste blocking in front of the caret cannot.
type LinkPreviewPort interface {
	FetchTitle(targetURL string, timeout time.Duration) string
	FetchFull(targetURL string) domain.LinkPreviewResult
}

// PlantumlPort is the PlantUML rendering surface processors use: Render takes
// PlantUML source and returns SVG bytes.
type PlantumlPort interface {
	Render(source string) ([]byte, error)
}

// HoldersPort finds the blocks of a document that hold one of its assets.
type HoldersPort interface {
	// AssetHolders are the blocks of document uuid, at any depth and in
	// document order, whose own attrs hold asset key
	// (domain.SieveBlock.OwnHeldAssets). None when no block holds it. An open
	// document is read as the editor holds it now, not as it was last saved.
	AssetHolders(uuid, key string) []domain.SieveBlock
}
