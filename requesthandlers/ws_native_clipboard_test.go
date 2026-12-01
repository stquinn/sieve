package requesthandlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// A native-clipboard paste is the one paste kind that carries NO payload: the
// page's DataTransfer was empty, which is the whole signal, so the frame says
// only where the caret is and the server reads the OS clipboard itself.
//
// The block still arrives the way every created block does, over an insert-block
// render-back, so this pins the ACK: what tells the surface whether to consume
// the caret's empty-paragraph anchor.
func TestWS_NativeClipboard_ReadsTheClipboardAndMakesABlock(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, sp, _, uuid := newWsTestServer(t)
	block.RegisterProcessor(processors.NewReferenceProcessor(block.BlockServices{
		Documents: sp.Documents, Assets: services.NewAssetService(sp.Store, ""),
	}))
	t.Cleanup(func() { block.UnregisterProcessor("reference") })

	path := filepath.Join(t.TempDir(), "swagger.yml")
	if err := os.WriteFile(path, []byte("openapi: 3.0.0"), 0o644); err != nil {
		t.Fatal(err)
	}
	sp.Editor.SetNativeClipboard(stubClipboard{entries: []block.ContentEntry{
		{MIMEType: "text/uri-list", Content: "file://" + path + "\r\n"},
	}})

	c := dialWS(t, srv, uuid)
	frame, err := json.Marshal(map[string]interface{}{
		"type": "paste", "opId": "op-clip", "kind": "native-clipboard",
	})
	if err != nil {
		t.Fatal(err)
	}
	send(t, c, string(frame))

	ack := readUntil(t, c, "paste-ack", 2*time.Second)
	if ack["opId"] != "op-clip" {
		t.Errorf("opId = %v, want op-clip", ack["opId"])
	}
	if ack["outcome"] != "block" {
		t.Fatalf("outcome = %v, want block (%v)", ack["outcome"], ack)
	}

	closeAndSettle(c)

	doc, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	if !strings.Contains(string(doc.Body()), "swagger.yml") {
		t.Fatalf("the copied file must be in the document, got:\n%s", doc.Body())
	}
}

// A clipboard holding nothing this reader can use answers `none`, which is what
// leaves the caret's empty paragraph alone. It must not be an error frame:
// nothing failed — there was simply nothing to paste.
func TestWS_NativeClipboard_NothingUsableIsNothing(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, sp, _, uuid := newWsTestServer(t)
	sp.Editor.SetNativeClipboard(stubClipboard{})

	c := dialWS(t, srv, uuid)
	frame, err := json.Marshal(map[string]interface{}{
		"type": "paste", "opId": "op-clip", "kind": "native-clipboard",
	})
	if err != nil {
		t.Fatal(err)
	}
	send(t, c, string(frame))

	ack := readUntil(t, c, "paste-ack", 2*time.Second)
	if ack["outcome"] != "none" {
		t.Errorf("outcome = %v, want none (%v)", ack["outcome"], ack)
	}
	if e, _ := ack["error"].(string); e != "" {
		t.Errorf("an empty clipboard is not an error, got %q", e)
	}
	closeAndSettle(c)
}

// A composer paste rides the WORKSPACE wire as attach-paste and comes back as a
// correlated attach-pasted: the clipboard's image kept as an asset of the named
// container, and no block placed anywhere.
func TestWS_AttachPaste_KeepsTheClipboardImageAsAnAttachment(t *testing.T) {
	srv, sp, _, uuid := newWsTestServer(t)
	sp.Editor.SetServices(block.BlockServices{Documents: sp.Documents, Assets: services.NewAssetService(sp.Store, "")})
	sp.Editor.SetNativeClipboard(stubClipboard{entries: []block.ContentEntry{{
		MIMEType: "image/png",
		Content:  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
	}}})

	c := dialWorkspaceWS(t, srv)
	send(t, c, `{"type":"attach-paste","correlationId":"ap-1","container":"`+uuid+`","native":true}`)

	reply := readUntil(t, c, "attach-pasted", 2*time.Second)
	if reply["correlationId"] != "ap-1" {
		t.Errorf("correlationId = %v, want ap-1", reply["correlationId"])
	}
	list, _ := reply["attachments"].([]interface{})
	if len(list) != 1 {
		t.Fatalf("want one attachment, got %v", reply)
	}
	got, _ := list[0].(map[string]interface{})
	if got["uri"] != "sieve://"+uuid+"/pasted.png" || got["title"] != "pasted.png" || got["mime"] != "image/png" {
		t.Errorf("attachment = %v, want the pasted.png asset of %s", got, uuid)
	}
}

// Nothing kept is an empty list, never null: the client reads it as "paste
// natively", and a null would crash the reader instead.
func TestWS_AttachPaste_NothingKeptIsAnEmptyList(t *testing.T) {
	srv, sp, _, _ := newWsTestServer(t)
	sp.Editor.SetNativeClipboard(stubClipboard{})

	c := dialWorkspaceWS(t, srv)
	send(t, c, `{"type":"attach-paste","correlationId":"ap-2","container":"no-such-container","entries":[{"mimeType":"text/plain","content":"hi"}]}`)

	reply := readUntil(t, c, "attach-pasted", 2*time.Second)
	list, ok := reply["attachments"].([]interface{})
	if !ok || len(list) != 0 {
		t.Errorf("attachments = %#v, want an empty list", reply["attachments"])
	}
}
