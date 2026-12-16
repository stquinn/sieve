package block

import "sieve/sieve/domain"

// ExportGenerator renders one block of a document export into a target format.
// It is handed the block and that block's MarkdownRepresentation, and returns the
// block's text in the target format; an empty result drops the block from the
// export.
type ExportGenerator interface {
	RenderBlock(b domain.SieveBlock, markdown string) string
}

// MarkdownGenerator exports each block as its MarkdownRepresentation, unchanged.
type MarkdownGenerator struct{}

// RenderBlock returns markdown as given.
func (MarkdownGenerator) RenderBlock(_ domain.SieveBlock, markdown string) string { return markdown }

// ExportGenerators resolves an export format word to the generator that
// produces it.
type ExportGenerators struct{}

// Lookup returns a fresh generator for format, or false when no generator
// produces that format.
func (ExportGenerators) Lookup(format domain.ExportFormat) (ExportGenerator, bool) {
	switch format {
	case domain.ExportFormatMarkdown:
		return MarkdownGenerator{}, true
	case domain.ExportFormatConfluence:
		return NewConfluenceGenerator(), true
	case domain.ExportFormatConfluenceCloud:
		return NewConfluenceCloudGenerator(), true
	}
	return nil, false
}
