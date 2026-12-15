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

// InkPageExport is one page of a Digital Note as the ink renderer takes it: the note's header,
// the page itself, and the page's strokes in the order they were added.
type InkPageExport struct {
	Note    InkExportNote     `json:"note"`
	Page    InkExportPage     `json:"page"`
	Strokes []InkExportStroke `json:"strokes"`
}

// InkExportPage is the page an export is of.
type InkExportPage struct {
	ID         string              `json:"id" doc:"the companion's page id"`
	Properties map[string][]string `json:"properties" doc:"the page's properties, each key to its values; {} when it has none"`
}

// InkExportNote is the header of the note a page belongs to.
type InkExportNote struct {
	ID         string              `json:"id" doc:"the companion's note id"`
	Created    string              `json:"created" doc:"RFC 3339 in UTC"`
	Title      string              `json:"title"`
	PageAspect float32             `json:"pageAspect" doc:"page width over page height"`
	Template   *InkExportTemplate  `json:"template" doc:"the note's default page template; null when it has none"`
	Device     InkExportDevice     `json:"device"`
	Properties map[string][]string `json:"properties" doc:"the note's properties, each key to its values; {} when it has none"`
}

// InkExportTemplate is a page template: its id and its parameters by name.
type InkExportTemplate struct {
	ID     string             `json:"id"`
	Params map[string]float64 `json:"params"`
}

// InkExportDevice is the tablet the note was written on.
type InkExportDevice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Model string `json:"model"`
}

// InkExportStroke is one stroke on the page.
type InkExportStroke struct {
	ID          string           `json:"id"`
	Tool        string           `json:"tool"`
	WidthClass  uint8            `json:"widthClass"`
	StartMillis uint64           `json:"startMillis" doc:"milliseconds since the note's created"`
	Points      []InkExportPoint `json:"points"`
}

// InkExportPoint is one sampled pen point, in page units.
type InkExportPoint struct {
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	Pressure float32 `json:"pressure" doc:"0 to 1"`
	TMillis  uint32  `json:"tMillis" doc:"milliseconds from the stroke's first point"`
	TiltX    int8    `json:"tiltX"`
	TiltY    int8    `json:"tiltY"`
	Size     float32 `json:"size" doc:"always 0 in an export"`
}
