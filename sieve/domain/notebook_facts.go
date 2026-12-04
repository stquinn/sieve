package domain

import (
	"encoding/json"
	"strconv"
	"time"
)

// The .meta keys of a notebook's facts, each value a string: NotebookFacts.Meta
// writes them and NotebookMeta reads them back.
const (
	// metaKeyNoteTitle is the title its tablet wrote.
	metaKeyNoteTitle = "note_title"
	// metaKeyNoteCreated is when the note-header says it was created, RFC 3339;
	// "" before any header.
	metaKeyNoteCreated = "note_created"
	// metaKeyNotePageAspect is its pages' width over height, in decimal.
	metaKeyNotePageAspect = "note_page_aspect"
	// metaKeyNoteTemplate is the template its pages are drawn with, as the JSON
	// of a NotebookTemplate; null for none.
	metaKeyNoteTemplate = "note_template"
	// metaKeyNoteDevice, metaKeyNoteDeviceID and metaKeyNoteDeviceModel are the
	// name, id and model of the device it was written on.
	metaKeyNoteDevice      = "note_device"
	metaKeyNoteDeviceID    = "note_device_id"
	metaKeyNoteDeviceModel = "note_device_model"
	// metaKeyNoteSource is what its source is, always "strokes".
	metaKeyNoteSource = "note_source"
	// metaKeyNoteSourceAsset is the absolute address of its source asset, the
	// tablet's log.
	metaKeyNoteSourceAsset = "note_source_asset"
	// metaKeyNoteSourceID is the companion's id of the note.
	metaKeyNoteSourceID = "note_source_id"
	// metaKeyNoteCompanion is the companion's identity on the link.
	metaKeyNoteCompanion = "note_companion"
	// metaKeyNoteSyncedSeq is the seq of the last record of its log its facts
	// describe, in decimal.
	metaKeyNoteSyncedSeq = "note_synced_seq"
	// metaKeyNoteType and metaKeyNotePeriod are its type property, and its period
	// property when that is a YYYY-MM month; each "" otherwise.
	metaKeyNoteType   = "note_type"
	metaKeyNotePeriod = "note_period"
	// metaKeyNoteProperties is every property of the note as one JSON object of
	// lists of strings, keys ascending; {} for none.
	metaKeyNoteProperties = "note_properties"
	// metaKeyNotePages is how many page entries its content file holds, in
	// decimal, and metaKeyNoteWhiteboard whether one of them is unbounded, true
	// or false: counts read off its pages, written with its content file.
	metaKeyNotePages      = "note_pages"
	metaKeyNoteWhiteboard = "note_whiteboard"
)

// notebookSourceStrokes is what note_source says of every notebook: its source
// is a log of strokes.
const notebookSourceStrokes = "strokes"

// NotebookTemplate is a template a notebook's pages are drawn with: its id and
// its parameters by name.
type NotebookTemplate struct {
	ID     string             `json:"id"`
	Params map[string]float64 `json:"params"`
}

// NotebookDevice is the device a notebook was written on.
type NotebookDevice struct {
	ID, Name, Model string
}

// NotebookFacts are what a notebook is, as its tablet's log gives it: its
// title, its note-header (created, page aspect, template, properties), the
// device it was written on, where its log comes from and how far it is synced.
// It is written to a notebook's .meta (Meta) and read back from it through
// NotebookMeta.
type NotebookFacts struct {
	// Title is the title its tablet wrote.
	Title string
	// Created is when its note-header says it was created, RFC 3339; "" before
	// any header.
	Created string
	// PageAspect is its pages' width over height.
	PageAspect float64
	// Template is the template its pages are drawn with; nil for none.
	Template *NotebookTemplate
	// Properties are its note's properties, each with its values.
	Properties map[string][]string
	// Device is the device it was written on.
	Device NotebookDevice
	// Companion is the companion's identity on the link, and SourceID the
	// companion's id of the note.
	Companion, SourceID string
	// SyncedSeq is the seq of the last record of its log these facts describe.
	SyncedSeq uint32
	// Source is the absolute address of its source asset; "" leaves the one
	// held as it is.
	Source string
}

// Meta is f as .meta values: every key of a notebook's facts, written for every
// notebook so a property removed leaves no stale value, but note_source_asset,
// written only when f has a Source. A diary's also says its tablet names it
// (MetaKeyNamedBy NamedByTablet); no other notebook's names who named it, so
// its facts never replace that.
func (f NotebookFacts) Meta() map[string]string {
	template, _ := json.Marshal(f.Template)
	props := f.Properties
	if props == nil {
		props = map[string][]string{}
	}
	propsJSON, _ := json.Marshal(props)
	meta := map[string]string{
		metaKeyNoteTitle:       f.Title,
		metaKeyNoteCreated:     f.Created,
		metaKeyNotePageAspect:  strconv.FormatFloat(f.PageAspect, 'g', -1, 64),
		metaKeyNoteTemplate:    string(template),
		metaKeyNoteDevice:      f.Device.Name,
		metaKeyNoteDeviceID:    f.Device.ID,
		metaKeyNoteDeviceModel: f.Device.Model,
		metaKeyNoteSource:      notebookSourceStrokes,
		metaKeyNoteSourceID:    f.SourceID,
		metaKeyNoteCompanion:   f.Companion,
		metaKeyNoteSyncedSeq:   strconv.FormatUint(uint64(f.SyncedSeq), 10),
		metaKeyNoteType:        f.property("type"),
		metaKeyNotePeriod:      f.period(),
		metaKeyNoteProperties:  string(propsJSON),
	}
	if f.Source != "" {
		meta[metaKeyNoteSourceAsset] = f.Source
	}
	if f.property("type") == notebookDiaryType {
		meta[MetaKeyNamedBy] = string(NamedByTablet)
	}
	return meta
}

// property is key's value when the note holds exactly one, otherwise "".
func (f NotebookFacts) property(key string) string {
	if values := f.Properties[key]; len(values) == 1 {
		return values[0]
	}
	return ""
}

// period is the note's period when it is a YYYY-MM month, otherwise "".
func (f NotebookFacts) period() string {
	period := f.property("period")
	if _, err := time.Parse("2006-01", period); err != nil {
		return ""
	}
	return period
}
