package domain

import (
	"maps"
	"strings"
)

// NotebookMigrator answers a notebook as it is read now from a notebook stored
// in an older shape. Meta is its .meta holding every one of its facts, given the
// facts a content file of the shape that held them beside its pages gives
// (block.NotebookCodec's legacy facts): title; note, the note-header (created,
// pageAspect, template, properties); note_device (id, name, model);
// note_companion; note_source_id; note_synced_seq; and source, the address of
// its log. id and any other key are not facts and are dropped. Pages is its
// pages with the state of each one's transcription in the block's job status.
//
// It runs where a notebook is loaded (NotebookService), never inside the codec,
// which stays a pure parse.
type NotebookMigrator struct{}

// The attrs a page kept the state of its transcription in before that state was
// the page's job status.
const (
	legacyTranscriptStatus = "transcript_status"
	legacyTranscriptError  = "transcript_error"
)

// legacyJobStatus is the job status each legacy
// transcript_status is: a page being transcribed is DISPATCHED, one whose
// transcript is of the page as it is COMPLETE, one written on since PENDING,
// and one whose transcription failed ERROR.
var legacyJobStatus = map[string]BlockStatus{
	"running": BlockStatusDispatched,
	"ready":   BlockStatusComplete,
	"stale":   BlockStatusPending,
	"failed":  BlockStatusError,
}

// Pages is pages with each page holding transcript_status or transcript_error
// rewritten: its status the job status legacyJobStatus gives, a failed page's
// error its transcript_error, and both legacy attrs gone. A status it does not
// know is dropped, leaving the page with no job. It reports whether it rewrote
// a page. pages is never mutated: a page rewritten is a copy.
func (m NotebookMigrator) Pages(pages []SieveBlock) ([]SieveBlock, bool) {
	out := make([]SieveBlock, len(pages))
	changed := false
	for i, page := range pages {
		out[i] = page
		legacy, hasStatus := page.Attrs[legacyTranscriptStatus]
		failure, hasError := page.Attrs[legacyTranscriptError]
		if !hasStatus && !hasError {
			continue
		}
		migrated := page.Clone()
		delete(migrated.Attrs, legacyTranscriptStatus)
		delete(migrated.Attrs, legacyTranscriptError)
		if status, ok := legacyJobStatus[m.text(legacy)]; ok {
			migrated.Attrs["status"] = string(status)
			if status == BlockStatusError {
				migrated.Attrs["error"] = m.text(failure)
			}
		}
		out[i] = migrated
		changed = true
	}
	return out, changed
}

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
