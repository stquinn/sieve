package store

// ChangedPart is what of a storable a change on disk touched.
type ChangedPart string

const (
	// ChangedContent is a container's content file written.
	ChangedContent ChangedPart = "content"
	// ChangedMeta is a container's .meta written, or its directory moved.
	ChangedMeta ChangedPart = "meta"
	// ChangedAsset is a file kept beside a container added, written or removed.
	ChangedAsset ChangedPart = "asset"
	// ChangedCreated is a container the store did not hold, now on disk.
	ChangedCreated ChangedPart = "created"
	// ChangedRemoved is a container the store held, gone from disk.
	ChangedRemoved ChangedPart = "removed"
	// ChangedFolder is a folder made, removed, moved or its .meta written.
	ChangedFolder ChangedPart = "folder"
)

// Change is what a path that changed on disk is to the storable it belongs to,
// as the store that lays storables out on disk reads it.
type Change struct {
	// UUID is the container's; "" for a folder.
	UUID string
	Part ChangedPart
	// Was is the container as the store held it before it went, for
	// ChangedRemoved; nil otherwise.
	Was MetaStorable
}
