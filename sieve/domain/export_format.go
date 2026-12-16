package domain

// ExportFormat is a format a document is exported in. The zero ExportFormat
// is read as ExportFormatMarkdown.
type ExportFormat string

const (
	// ExportFormatMarkdown is each block's markdown representation.
	ExportFormatMarkdown ExportFormat = "markdown"
	// ExportFormatConfluence is Confluence Server storage format.
	ExportFormatConfluence ExportFormat = "confluence"
	// ExportFormatConfluenceCloud is Confluence Cloud storage format.
	ExportFormatConfluenceCloud ExportFormat = "confluence-cloud"
)
