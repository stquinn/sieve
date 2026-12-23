package requesthandlers

import (
	"fmt"
	"html/template"
	"io/fs"
	"net/url"
)

// NewTemplates parses the UI HTML templates from fsys and wires the template
// FuncMap: layout indents and url-encoding. Callers pass the embedded templates
// FS; the composition root owns the embed, this package owns the presentation.
func NewTemplates(fsys fs.FS) (*template.Template, error) {
	tmpl := template.New("").Funcs(template.FuncMap{
		"indent": func(depth int) string {
			return fmt.Sprintf("%.2frem", 0.75+float64(depth)*1.0)
		},
		"fileIndent": func(depth int) string {
			return fmt.Sprintf("%.2frem", 1.5+float64(depth)*1.0)
		},
		"urlenc": url.QueryEscape,
	})
	tmpl, err := tmpl.ParseFS(fsys, "frontend/src/templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	return tmpl, nil
}
