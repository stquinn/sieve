package protocol

// The typed HTTP surface is small on purpose: an operation on a container is a
// bound call, and one on the workspace's world is a command; what is left here
// is hypermedia and byte serving.

// AssetDeleteRequest deletes one asset of a document, irreversibly: {uuid} is
// the document and {key} the asset's key, path-escaped. An asset a block of the
// document still holds is refused with 409, judged against the blocks the editor
// holds now; deleting the block that holds it is the way to free it. A deleted
// asset is announced as an invalidate of the assets topic. The request has no body.
type AssetDeleteRequest struct{}

// NotePatchRequest changes a note's properties.
type NotePatchRequest struct {
	Name string `json:"name" doc:"the new display name"`
}

// FolderPatchRequest changes a folder's properties. Both fields are POINTERS
// because this is a patch: absent must be distinguishable from empty-or-false, or
// renaming a folder would silently collapse it.
type FolderPatchRequest struct {
	Name *string `json:"name,omitempty" doc:"the new display name; absent leaves it alone"`
	// Open is the folder's expanded state in the tree. It is a folder property,
	// which is why it is patched here rather than hidden in a sidebar query
	// parameter.
	Open *bool `json:"open,omitempty" doc:"whether the folder is expanded in the tree; absent leaves it alone"`
}

// FolderCreateRequest makes a new folder.
type FolderCreateRequest struct {
	Name string `json:"name"`
}
