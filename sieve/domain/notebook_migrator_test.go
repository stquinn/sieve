package domain

import (
	"maps"
	"reflect"
	"testing"
)

// The facts of the diary golden, as its content file held them beside its pages.
func legacyDiaryFacts() map[string]interface{} {
	return map[string]interface{}{
		"id":    notebookTestUUID,
		"title": "November",
		"note": map[string]interface{}{
			"created":    "2023-11-14T22:13:20Z",
			"pageAspect": 0.75,
			"properties": map[string]interface{}{"period": []interface{}{"2026-11"}, "type": []interface{}{"diary"}},
			"template":   map[string]interface{}{"id": "ruled", "params": map[string]interface{}{"margin": 0.12, "spacing": 0.05}},
		},
		"note_companion":  "companion-identity",
		"note_device":     map[string]interface{}{"id": "device-id", "model": "ONYX NoteAir2", "name": "Note Air 2"},
		"note_source_id":  "019a0000-0000-7000-8000-0000000000a0",
		"note_synced_seq": 7,
		"source":          "sieve://" + notebookTestUUID + "/strokes.jsonl",
	}
}

// diaryFacts are the diary golden's facts as replication gives them.
func diaryFacts() NotebookFacts {
	return NotebookFacts{Title: "November", Created: "2023-11-14T22:13:20Z", PageAspect: 0.75,
		Template:   &NotebookTemplate{ID: "ruled", Params: map[string]float64{"margin": 0.12, "spacing": 0.05}},
		Properties: map[string][]string{"period": {"2026-11"}, "type": {"diary"}},
		Device:     NotebookDevice{ID: "device-id", Name: "Note Air 2", Model: "ONYX NoteAir2"},
		Companion:  "companion-identity", SourceID: "019a0000-0000-7000-8000-0000000000a0", SyncedSeq: 7,
		Source: "sieve://" + notebookTestUUID + "/strokes.jsonl"}
}

// Each legacy fact becomes the .meta key that holds it, written as
// NotebookFacts.Meta writes it.
func TestNotebookMigrator_EachFact(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy map[string]interface{}
		key    string
		want   string
	}{
		{"title", map[string]interface{}{"title": "Ideas"}, "note_title", "Ideas"},
		{"created", map[string]interface{}{"note": map[string]interface{}{"created": "2023-11-14T22:13:20Z"}}, "note_created", "2023-11-14T22:13:20Z"},
		{"page aspect", map[string]interface{}{"note": map[string]interface{}{"pageAspect": 0.75}}, "note_page_aspect", "0.75"},
		{"a page aspect written whole", map[string]interface{}{"note": map[string]interface{}{"pageAspect": 1}}, "note_page_aspect", "1"},
		{"template", map[string]interface{}{"note": map[string]interface{}{"template": map[string]interface{}{"id": "dots", "params": map[string]interface{}{"pitch": 0.025}}}},
			"note_template", `{"id":"dots","params":{"pitch":0.025}}`},
		{"no template", map[string]interface{}{"note": map[string]interface{}{"template": nil}}, "note_template", "null"},
		{"properties", map[string]interface{}{"note": map[string]interface{}{"properties": map[string]interface{}{"x.later": []interface{}{"a", "b"}}}},
			"note_properties", `{"x.later":["a","b"]}`},
		{"type", map[string]interface{}{"note": map[string]interface{}{"properties": map[string]interface{}{"type": []interface{}{"diary"}}}}, "note_type", "diary"},
		{"period", map[string]interface{}{"note": map[string]interface{}{"properties": map[string]interface{}{"period": []interface{}{"2026-11"}}}}, "note_period", "2026-11"},
		{"a diary named by its tablet", map[string]interface{}{"note": map[string]interface{}{"properties": map[string]interface{}{"type": []interface{}{"diary"}}}},
			MetaKeyNamedBy, "tablet"},
		{"device name", map[string]interface{}{"note_device": map[string]interface{}{"name": "Note Air 2"}}, "note_device", "Note Air 2"},
		{"device id", map[string]interface{}{"note_device": map[string]interface{}{"id": "device-id"}}, "note_device_id", "device-id"},
		{"device model", map[string]interface{}{"note_device": map[string]interface{}{"model": "ONYX NoteAir2"}}, "note_device_model", "ONYX NoteAir2"},
		{"companion", map[string]interface{}{"note_companion": "companion-identity"}, "note_companion", "companion-identity"},
		{"source id", map[string]interface{}{"note_source_id": "019a0000-0000-7000-8000-0000000000a0"}, "note_source_id", "019a0000-0000-7000-8000-0000000000a0"},
		{"synced seq", map[string]interface{}{"note_synced_seq": 7}, "note_synced_seq", "7"},
		{"source", map[string]interface{}{"source": "sieve://" + notebookTestUUID + "/strokes.jsonl"}, "note_source_asset", "sieve://" + notebookTestUUID + "/strokes.jsonl"},
		{"a relative source", map[string]interface{}{"source": "/strokes.jsonl"}, "note_source_asset", "sieve://" + notebookTestUUID + "/strokes.jsonl"},
		{"what the source is", map[string]interface{}{"title": "Ideas"}, "note_source", "strokes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta, changed := NotebookMigrator{}.Migrate(tc.legacy, map[string]string{"uuid": notebookTestUUID}, notebookTestUUID)
			if !changed || meta[tc.key] != tc.want || meta["uuid"] != notebookTestUUID {
				t.Errorf("changed %t, %s = %q, want %q", changed, tc.key, meta[tc.key], tc.want)
			}
		})
	}
}

// A notebook whose content file holds no facts keeps its .meta as it is, and so
// does one whose .meta holds them already; one whose .meta holds the keys
// written before the facts were its .meta gains the rest, every fact then what
// replication writes, and a key its .meta holds keeps its value. Neither input
// is changed.
func TestNotebookMigrator_Meta(t *testing.T) {
	replicated := diaryFacts().Meta()
	face := map[string]string{}
	for _, key := range []string{"note_title", "note_created", "note_device", "note_device_id", "note_source", "note_source_id", "note_companion",
		"note_synced_seq", "note_type", "note_period", "note_properties", MetaKeyNamedBy} {
		face[key] = replicated[key]
	}
	withFacts := func(meta map[string]string) map[string]string {
		out := maps.Clone(meta)
		maps.Copy(out, replicated)
		return out
	}
	stored := map[string]string{"uuid": notebookTestUUID, "version": "4", "display_name": "Mine", MetaKeyNamedBy: string(NamedByHand)}
	for _, tc := range []struct {
		name    string
		legacy  map[string]interface{}
		meta    map[string]string
		want    map[string]string
		changed bool
	}{
		{"no facts in its content file", nil, stored, stored, false},
		{"its facts already in its .meta", legacyDiaryFacts(), withFacts(stored), withFacts(stored), false},
		{"no facts in its .meta", legacyDiaryFacts(), map[string]string{"uuid": notebookTestUUID}, withFacts(map[string]string{"uuid": notebookTestUUID}), true},
		{"the keys written before", legacyDiaryFacts(), face, replicated, true},
		{"a later seq and a name in its .meta", legacyDiaryFacts(), map[string]string{"note_synced_seq": "9", MetaKeyNamedBy: string(NamedByHand)},
			func() map[string]string {
				want := maps.Clone(replicated)
				want["note_synced_seq"], want[MetaKeyNamedBy] = "9", string(NamedByHand)
				return want
			}(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacy, meta := legacyDiaryFacts(), maps.Clone(tc.meta)
			got, changed := NotebookMigrator{}.Migrate(tc.legacy, tc.meta, notebookTestUUID)
			if changed != tc.changed || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("changed %t, meta %v\nwant %t, %v", changed, got, tc.changed, tc.want)
			}
			if !maps.Equal(meta, tc.meta) || (tc.legacy != nil && !reflect.DeepEqual(legacy, tc.legacy)) {
				t.Error("Migrate changed what it was given")
			}
		})
	}
}
