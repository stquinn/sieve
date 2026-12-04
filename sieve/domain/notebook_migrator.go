package domain

import (
	"maps"
	"strings"
)

// NotebookMigrator answers a notebook's .meta holding every one of its facts,
// given the facts a content file of the shape that held them beside its pages
// gives (block.NotebookCodec's legacy facts): title; note, the note-header
// (created, pageAspect, template, properties); note_device (id, name, model);
// note_companion; note_source_id; note_synced_seq; and source, the address of
// its log. id and any other key are not facts and are dropped.
//
// It runs where a notebook is loaded (NotebookService), never inside the codec,
// which stays a pure parse.
type NotebookMigrator struct{}

// Migrate is meta with each key of the legacy facts as NotebookFacts.Meta
// writes them that meta lacks; a key meta holds keeps its value. source is
// written as the absolute address it names, read against the notebook uuid. It
// reports whether it added a key; with no legacy facts it adds none. meta and
// legacy are never mutated: the answer is a copy.
func (m NotebookMigrator) Migrate(legacy map[string]interface{}, meta map[string]string, uuid string) (map[string]string, bool) {
	out := maps.Clone(meta)
	if out == nil {
		out = map[string]string{}
	}
	if len(legacy) == 0 {
		return out, false
	}
	changed := false
	for key, value := range m.facts(legacy, uuid).Meta() {
		if _, held := out[key]; !held {
			out[key] = value
			changed = true
		}
	}
	return out, changed
}

// facts are the legacy facts as NotebookFacts.
func (m NotebookMigrator) facts(legacy map[string]interface{}, uuid string) NotebookFacts {
	note := m.mapOf(legacy["note"])
	device := m.mapOf(legacy["note_device"])
	f := NotebookFacts{
		Title:      m.text(legacy["title"]),
		Created:    m.text(note["created"]),
		PageAspect: m.number(note["pageAspect"]),
		Template:   m.template(note["template"]),
		Properties: m.properties(note["properties"]),
		Device:     NotebookDevice{ID: m.text(device["id"]), Name: m.text(device["name"]), Model: m.text(device["model"])},
		Companion:  m.text(legacy["note_companion"]),
		SourceID:   m.text(legacy["note_source_id"]),
		SyncedSeq:  uint32(m.number(legacy["note_synced_seq"])),
	}
	if source := strings.TrimSpace(m.text(legacy["source"])); source != "" {
		if addr, err := ResolveAssetReference(source, NewContainerAddress(uuid)); err == nil {
			f.Source = addr.String()
		}
	}
	return f
}

// template is a template fact, {id, params}; nil for none.
func (m NotebookMigrator) template(v interface{}) *NotebookTemplate {
	held, ok := v.(map[string]interface{})
	if !ok {
		return nil
	}
	t := &NotebookTemplate{ID: m.text(held["id"]), Params: map[string]float64{}}
	for name, value := range m.mapOf(held["params"]) {
		t.Params[name] = m.number(value)
	}
	return t
}

// properties are a properties fact, each key with its string values.
func (m NotebookMigrator) properties(v interface{}) map[string][]string {
	props := map[string][]string{}
	for key, held := range m.mapOf(v) {
		list, _ := held.([]interface{})
		for _, value := range list {
			if text, ok := value.(string); ok {
				props[key] = append(props[key], text)
			}
		}
	}
	return props
}

// mapOf is v when it is a map, otherwise nil.
func (m NotebookMigrator) mapOf(v interface{}) map[string]interface{} {
	held, _ := v.(map[string]interface{})
	return held
}

// text is v when it is a string, otherwise "".
func (m NotebookMigrator) text(v interface{}) string {
	s, _ := v.(string)
	return s
}

// number is v when it is a number YAML reads, otherwise 0.
func (m NotebookMigrator) number(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case uint64:
		return float64(n)
	}
	return 0
}
