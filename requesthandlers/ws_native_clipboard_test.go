package requesthandlers

import (
	"testing"
	"time"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/services"
)

// stubClipboard stands in for the GTK reader, which cannot run here: it needs a
// desktop, and the suite builds with cgo off.
type stubClipboard struct{ entries []block.ContentEntry }

func (c stubClipboard) Entries() ([]block.ContentEntry, error) { return c.entries, nil }

// A paste into a draft rides the WORKSPACE wire as draft-paste and comes back as
// a correlated draft-pasted: the clipboard's image built as a smart-image whose
// asset the named container keeps, and no block placed anywhere.
func TestWS_DraftPaste_BuildsTheClipboardImageAsABlock(t *testing.T) {
	srv, sp, _, uuid := newWsTestServer(t)
	sp.Registry.Register(processors.NewSmartImageProcessor(block.BlockServices{Documents: sp.Documents, Assets: services.NewAssetService(sp.Store, "")}))
	sp.Editor.SetNativeClipboard(stubClipboard{entries: []block.ContentEntry{{
		MIMEType: "image/png",
		Content:  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
	}}})

	c := dialWorkspaceWS(t, srv)
	send(t, c, `{"type":"draft-paste","correlationId":"dp-1","container":"`+uuid+`","native":true}`)

	reply := readUntil(t, c, "draft-pasted", 2*time.Second)
	if reply["correlationId"] != "dp-1" {
		t.Errorf("correlationId = %v, want dp-1", reply["correlationId"])
	}
	list, _ := reply["blocks"].([]interface{})
	if len(list) != 1 {
		t.Fatalf("want one block, got %v", reply)
	}
	got, _ := list[0].(map[string]interface{})
	attrs, _ := got["attrs"].(map[string]interface{})
	if got["kind"] != "smart-image" || attrs["src"] != "sieve://"+uuid+"/image.png" {
		t.Errorf("block = %v, want a smart-image of the image.png asset of %s", got, uuid)
	}
}

// A paste that makes no block is an empty list, never null: the client reads it
// as "paste natively", and a null would crash the reader instead.
func TestWS_DraftPaste_NoBlockIsAnEmptyList(t *testing.T) {
	srv, sp, _, _ := newWsTestServer(t)
	sp.Editor.SetNativeClipboard(stubClipboard{})

	c := dialWorkspaceWS(t, srv)
	send(t, c, `{"type":"draft-paste","correlationId":"dp-2","container":"no-such-container","items":[[{"mimeType":"text/plain","content":"hi"}]]}`)

	reply := readUntil(t, c, "draft-pasted", 2*time.Second)
	list, ok := reply["blocks"].([]interface{})
	if !ok || len(list) != 0 {
		t.Errorf("blocks = %#v, want an empty list", reply["blocks"])
	}
}
