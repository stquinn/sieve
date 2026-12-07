package requesthandlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"sieve/sieve"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
)

// fakePreview stands in for the network on the paste path — a committed test
// never makes a real request.
type fakePreview struct{ title string }

func (f fakePreview) FetchTitle(string, time.Duration) string { return f.title }
func (f fakePreview) FetchFull(string) domain.LinkPreviewResult {
	return domain.LinkPreviewResult{}
}

// seedBody replaces the test document's buffer before any channel opens it.
func seedBody(t *testing.T, sp *sieve.ServiceProvider, uuid, body string) {
	t.Helper()
	doc, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	doc.SetBody([]byte(body))
	if _, err := sp.Documents.Save(doc); err != nil {
		t.Fatalf("Save: %v", err)
	}
}

// seedStoredMeta writes value under key in the .meta stored for container uuid,
// as an edit of the file by hand would: through the store, past every service,
// then reads it back so the store's index holds it whole.
func seedStoredMeta(t *testing.T, sp *sieve.ServiceProvider, uuid, key, value string) {
	t.Helper()
	cached, err := sp.Store.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	loaded, err := sp.Store.Load(cached.Category(), uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ms, ok := loaded.(store.MetaStorable)
	if !ok {
		t.Fatalf("%s holds no .meta", uuid)
	}
	meta := maps.Clone(ms.Meta())
	meta[key] = value
	ms.SetMeta(meta)
	if _, err := sp.Store.SaveMeta(ms); err != nil {
		t.Fatalf("SaveMeta: %v", err)
	}
	if _, err := sp.Store.Load(ms.Category(), uuid); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

// send writes one frame, failing the test rather than the connection.
func send(t *testing.T, c *websocket.Conn, frame string) {
	t.Helper()
	if err := c.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
		t.Fatalf("write %s: %v", frame, err)
	}
}

// A load frame answers with the document the channel is bound to: the buffer,
// its mode, and — in WYSIWYG — the block list, all at the frame's top level.
// The frame carries no uuid, because the channel already is one.
func TestWS_Load_AnswersWithTheChannelsDocument(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, sp, _, uuid := newWsTestServer(t)
	seedBody(t, sp, uuid, "hello from disk")

	c := dialWS(t, srv, uuid)
	send(t, c, `{"type":"load","opId":"op-load"}`)

	reply := readUntil(t, c, "load-content", 2*time.Second)
	if reply["opId"] != "op-load" {
		t.Errorf("opId = %v, want op-load", reply["opId"])
	}
	if body, _ := reply["body"].(string); !strings.Contains(body, "hello from disk") {
		t.Errorf("body = %q, want the seeded buffer", body)
	}
	if reply["uuid"] != uuid {
		t.Errorf("uuid = %v, want %s", reply["uuid"], uuid)
	}
	if reply["mode"] != "wysiwyg" {
		t.Errorf("mode = %v, want wysiwyg", reply["mode"])
	}
	blocks, _ := reply["blocks"].([]interface{})
	if len(blocks) == 0 {
		t.Errorf("wysiwyg load must carry the block list, got %v", reply["blocks"])
	}
	if want := map[string]interface{}{"find": true, "replace": true, "spell-check": true}; !reflect.DeepEqual(reply["abilities"], want) {
		t.Errorf("abilities = %v, want a document's: %v", reply["abilities"], want)
	}
	closeAndSettle(c)
}

// Opening a document channel pushes its text marks unasked: nothing sends a
// frame to ask for them, so a missing push is a permanently unmarked document.
// They ride the owner path every other render-back does, and each names the
// feature that found it — the client draws each producer's findings its own way.
func TestWS_TextMarks_ArePushedWhenTheChannelOpens(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, sp, _, uuid := newWsTestServer(t)
	seedBody(t, sp, uuid, "this sentence has a helllo in it")

	c := dialWS(t, srv, uuid)
	frame := readUntil(t, c, protocol.TypeTextMarks, 2*time.Second)

	blockID, marks := firstBlockMarks(frame)
	if blockID == "" {
		t.Errorf("text-marks named no block: %v", frame)
	}
	if frame["feature"] != domain.FeatureSpellCheck {
		t.Errorf("feature = %v, want %q", frame["feature"], domain.FeatureSpellCheck)
	}
	if len(marks) != 1 {
		t.Fatalf("marks = %v, want the one misspelling", marks)
	}
	mark, _ := marks[0].(map[string]interface{})
	if mark["quote"] != "helllo" {
		t.Errorf("quote = %v, want helllo", mark["quote"])
	}
	if mark["class"] != domain.TextClassProse {
		t.Errorf("class = %v, want prose", mark["class"])
	}
	closeAndSettle(c)
}

// FIND, END TO END OVER THE WIRE. A control frame on the document channel
// switches a per-document producer on, its findings come back as a marks push
// naming that feature, and the same frame carrying the imperative rewrites the
// document — arriving as the ordinary replace-block echo, not as an answer of
// its own, because a replace-all is an edit like any other by the time it
// reaches a client.
//
// It is asserted HERE, over a real socket, because everything between the frame
// and the echo is relay: the handler reads a feature word it does not interpret,
// and a unit test of either end proves nothing about the wire between them.
func TestWS_Find_SearchesAndReplacesFromTheControlFrame(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, sp, _, uuid := newWsTestServer(t)
	seedBody(t, sp, uuid, "the cat sat on the mat")

	c := dialWS(t, srv, uuid)
	send(t, c, `{"type":"feature-control","feature":"find","enabled":true,"parameters":{"term":"the"}}`)

	found := readUntilFeature(t, c, domain.FeatureFind, 3*time.Second)
	_, marks := firstBlockMarks(found)
	if len(marks) != 2 {
		t.Fatalf("marks = %v, want both matches of the term", marks)
	}
	mark, _ := marks[0].(map[string]interface{})
	if mark["quote"] != "the" || mark["grain"] != domain.GrainLiteral {
		t.Errorf("mark = %v, want the literal text at literal grain", mark)
	}

	send(t, c, `{"type":"feature-control","feature":"find","enabled":true,`+
		`"parameters":{"term":"the","replacement":"a","replaceAll":true}}`)

	echo := readUntil(t, c, protocol.TypeReplaceBlock, 3*time.Second)
	attrs, _ := echo["attrs"].(map[string]interface{})
	if content, _ := attrs["content"].(string); content != "a cat sat on a mat" {
		t.Errorf("the echoed block reads %v, want every match replaced", attrs["content"])
	}
	closeAndSettle(c)
}

// readUntilFeature reads text-marks frames until one carries the named feature.
// A document with more than one producer switched on pushes several, and a test
// about one of them must not be answered by another's.
func readUntilFeature(t *testing.T, c *websocket.Conn, feature string, within time.Duration) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(max(within, frameWait))
	for time.Now().Before(deadline) {
		frame := readUntil(t, c, protocol.TypeTextMarks, time.Until(deadline))
		if frame["feature"] == feature {
			return frame
		}
	}
	t.Fatalf("no text-marks frame for feature %q arrived", feature)
	return nil
}

// The DEBOUNCE autosave — a save nobody asked for — announces itself on the
// workspace wire like every other save. This is the editor's only saved-signal
// for a document the user is simply typing in, so its absence is a permanently
// dirty document.
func TestWS_DebounceAutosaveAnnouncesTheSaveToTheWorkspace(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, _, _, uuid := newWsTestServerWithDebounce(t, 50*time.Millisecond)

	workspace := dialWorkspaceWS(t, srv)
	defer workspace.Close()

	c := dialWS(t, srv, uuid)
	send(t, c, `{"type":"load","opId":"op-load"}`)
	readUntil(t, c, "load-content", 2*time.Second)

	// An edit arms the autosave. Nothing here ASKS for anything.
	send(t, c, `{"type":"doc-update","uuid":"`+uuid+`","markdown":"edited after the load frame"}`)

	saved := readUntil(t, workspace, protocol.TypeContainerSaved, 2*time.Second)
	if saved["uuid"] != uuid {
		t.Errorf("container-saved uuid = %v, want %s", saved["uuid"], uuid)
	}
	// The version reaches the client, not just the notifier: it is what lets a
	// client waiting on its OWN save tell this unasked-for write apart from it.
	if version, _ := saved["version"].(float64); version <= 0 {
		t.Errorf("container-saved version = %v, want the version this write produced", saved["version"])
	}
	closeAndSettle(c)
}

// An EXPLICIT flush is fire-and-forget on the document wire: the requester hears
// nothing back there, and learns the save happened the same way every other
// client does — the workspace fact.
func TestWS_ExplicitFlushAnnouncesTheSaveAndAnswersNothing(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, _, _, uuid := newWsTestServerWithDebounce(t, time.Hour)

	workspace := dialWorkspaceWS(t, srv)
	defer workspace.Close()

	c := dialWS(t, srv, uuid)
	send(t, c, `{"type":"doc-update","uuid":"`+uuid+`","markdown":"flushed on request"}`)
	send(t, c, `{"type":"flush","uuid":"`+uuid+`"}`)

	saved := readUntil(t, workspace, protocol.TypeContainerSaved, 2*time.Second)
	if saved["uuid"] != uuid {
		t.Errorf("container-saved uuid = %v, want %s", saved["uuid"], uuid)
	}
	// Nothing came back on the document wire ANSWERING the flush: the fact travels
	// on the other one. The only frames tolerated here are the ones the server
	// pushes of its own accord — text marks, which a channel emits on open —
	// so anything else, of any type, fails.
	_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			break // read deadline: nothing further arrived
		}
		var frame map[string]interface{}
		_ = json.Unmarshal(raw, &frame)
		if frame["type"] != protocol.TypeTextMarks {
			t.Errorf("flush must be unanswered on the document wire, got %q", string(raw))
		}
	}
	closeAndSettle(c)
}

// A payload the handler cannot read is REFUSED, not dropped: silence leaves the
// client waiting on a correlated reply that is never coming, which is
// indistinguishable from a slow server. Same shape as dispatch's unknown-type
// refusal — an error frame naming the frame it could not read.
func TestWS_UnreadablePayloadIsRefusedNotDropped(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, _, _, uuid := newWsTestServer(t)
	c := dialWS(t, srv, uuid)

	// Each frame's type word is well-formed (the read loop dispatches on it) while
	// a typed field beneath it is the wrong shape.
	for _, malformed := range []struct{ name, frame string }{
		{"load", `{"type":"load","opId":42}`},
		{"paste", `{"type":"paste","opId":"op-p","entries":"not-a-list"}`},
		{"detect-extractions", `{"type":"detect-extractions","opId":"op-dx","entries":7}`},
		{"export", `{"type":"export","opId":"op-x","format":["markdown"]}`},
	} {
		t.Run(malformed.name, func(t *testing.T) {
			send(t, c, malformed.frame)
			got := readUntil(t, c, "error", 2*time.Second)
			if msg, _ := got["message"].(string); !strings.Contains(msg, malformed.name) {
				t.Errorf("error message = %q, want it to name the %s frame", msg, malformed.name)
			}
		})
	}
	closeAndSettle(c)
}

// The paste ack is the paste RESULT UNION — a discriminated "what happened",
// not "did some kind match". These bytes are the frontend's contract.
func TestWS_Paste_AckIsTheResultUnion(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(processors.NewCodeBlockProcessor(block.BlockServices{}))

	srv, sp, _, uuid := newWsTestServer(t)
	sp.Editor.SetServices(block.BlockServices{LinkPreview: fakePreview{title: "Example Domain"}})
	c := dialWS(t, srv, uuid)

	paste := func(t *testing.T, entriesJSON string) map[string]interface{} {
		t.Helper()
		send(t, c, `{"type":"paste","opId":"op-p","kind":"smart","entries":`+entriesJSON+`}`)
		return readUntil(t, c, "paste-ack", 2*time.Second)
	}

	t.Run("URL becomes content", func(t *testing.T) {
		got := paste(t, `[{"mimeType":"text/plain","content":"https://example.com"}]`)
		if got["outcome"] != "content" {
			t.Fatalf("outcome: got %q, want content (%v)", got["outcome"], got)
		}
		if want := `<a href="https://example.com">Example Domain</a>`; got["html"] != want {
			t.Errorf("html: got %q, want %q", got["html"], want)
		}
		if _, has := got["id"]; has {
			t.Errorf("a content result must carry no block identity: %v", got)
		}
	})

	t.Run("claimed content becomes a block", func(t *testing.T) {
		got := paste(t, `[{"mimeType":"text/plain","content":"`+"```"+`go\nx := 1\n`+"```"+`"}]`)
		if got["outcome"] != "block" {
			t.Fatalf("outcome: got %q, want block (%v)", got["outcome"], got)
		}
		if got["kind"] != "code" {
			t.Errorf("kind: got %q, want code", got["kind"])
		}
		if got["id"] == "" || got["rawYaml"] == "" {
			t.Errorf("a block result must carry id and rawYaml: %v", got)
		}
		if _, has := got["html"]; has {
			t.Errorf("a block result must carry no content fragment: %v", got)
		}
	})

	t.Run("a placement becomes a block that is not a smart paste", func(t *testing.T) {
		send(t, c, `{"type":"paste","opId":"op-p","kind":"place","entries":[{"mimeType":"text/plain","content":"`+"```"+`go\nx := 2\n`+"```"+`"}]}`)
		got := readUntil(t, c, "paste-ack", 2*time.Second)
		if got["outcome"] != "block" || got["kind"] != "code" {
			t.Fatalf("got %v, want a code block", got)
		}
		if raw, _ := got["rawYaml"].(string); strings.Contains(raw, "smartPaste") {
			t.Errorf("a placement must not be marked a smart paste: %q", raw)
		}
	})

	// A DROPPED FILE takes the same route a paste does: the surface reads it as a
	// data URI, stamps the filename in the entry's context, and the registry
	// routes it.
	t.Run("a dropped file becomes a reference", func(t *testing.T) {
		block.RegisterProcessor(processors.NewReferenceProcessor(block.BlockServices{
			Documents: sp.Documents, Assets: services.NewAssetService(sp.Store, ""),
		}))
		t.Cleanup(func() { block.UnregisterProcessor("reference") })

		payload := base64.StdEncoding.EncodeToString([]byte("openapi: 3.0.0\n"))
		got := paste(t, `[{"mimeType":"text/yaml","content":"data:text/yaml;base64,`+payload+`","context":{"filename":"swagger.yml"}}]`)
		if got["outcome"] != "block" {
			t.Fatalf("outcome: got %q, want block (%v)", got["outcome"], got)
		}
		if got["kind"] != "reference" {
			t.Errorf("kind: got %q, want reference", got["kind"])
		}
		// The chip's label rides in the serialized block, so the drop is only
		// complete if the original filename survived the whole round trip.
		if raw, _ := got["rawYaml"].(string); !strings.Contains(raw, "swagger.yml") {
			t.Errorf("rawYaml must carry the dropped filename as the title: %q", raw)
		}
	})

	// A matched kind that declines its own entries makes no block: here a copied
	// smart-image whose asset does not exist.
	t.Run("a declined transform is nothing", func(t *testing.T) {
		block.RegisterProcessor(processors.NewSmartImageProcessor(block.BlockServices{
			Documents: sp.Documents, Assets: services.NewAssetService(sp.Store, ""),
		}))
		t.Cleanup(func() { block.UnregisterProcessor("smart-image") })

		got := paste(t, `[{"mimeType":"sieve/smart-image","content":"{\"src\":\"/missing-asset.png\"}"}]`)
		if got["outcome"] != "none" {
			t.Fatalf("outcome: got %q, want none (%v)", got["outcome"], got)
		}
		if _, has := got["id"]; has {
			t.Errorf("a declined paste must name no block: %v", got)
		}
	})

	t.Run("unclaimed text is nothing", func(t *testing.T) {
		got := paste(t, `[{"mimeType":"text/plain","content":"just plain text"}]`)
		if got["outcome"] != "none" {
			t.Fatalf("outcome: got %q, want none (%v)", got["outcome"], got)
		}
	})

	closeAndSettle(c)
}

// A slice paste answers with the outcome alone: it created several blocks and
// names none of them, and each arrives as its own insert-block render-back.
func TestWS_Paste_SliceAcksWithoutNamingABlock(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(processors.NewCodeBlockProcessor(block.BlockServices{}))

	srv, _, _, uuid := newWsTestServer(t)
	c := dialWS(t, srv, uuid)

	one := `[{"mimeType":"text/plain","content":"` + "```" + `go\nx := 1\n` + "```" + `"}]`
	send(t, c, `{"type":"paste","opId":"op-slice","kind":"slice","slice":[`+one+`,`+one+`]}`)

	ack := readUntil(t, c, "paste-ack", 2*time.Second)
	if ack["opId"] != "op-slice" {
		t.Errorf("opId = %v, want op-slice", ack["opId"])
	}
	if ack["outcome"] != "block" {
		t.Errorf("outcome = %v, want block", ack["outcome"])
	}
	if _, has := ack["id"]; has {
		t.Errorf("a slice ack names no single block, got id %v", ack["id"])
	}
	closeAndSettle(c)
}

// detect-extractions answers the offer list the extract menu renders, wrapped in
// `offers` and never null — a menu reading a length off null is a crash.
func TestWS_DetectExtractions_AnswersOffers(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(processors.NewCodeBlockProcessor(block.BlockServices{}))

	srv, _, _, uuid := newWsTestServer(t)
	c := dialWS(t, srv, uuid)

	send(t, c, `{"type":"detect-extractions","opId":"op-dx","sourceKind":"prose","entries":[{"mimeType":"text/plain","content":"nothing claimable"}]}`)
	reply := readUntil(t, c, "detect-extractions-result", 2*time.Second)
	if reply["opId"] != "op-dx" {
		t.Errorf("opId = %v, want op-dx", reply["opId"])
	}
	if _, ok := reply["offers"].([]interface{}); !ok {
		t.Errorf("offers must be an array, got %#v", reply["offers"])
	}
	closeAndSettle(c)
}

// export serves CLEAN whole-doc markdown: survivors render through their
// MarkdownRepresentation, and the handler's own filter drops ai-blocks because
// prior Q&A is conversation, not document content.
func TestWS_Export_DropsAIBlocksAndServesCleanMarkdown(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(processors.NewCodeBlockProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{}))

	srv, sp, _, uuid := newWsTestServer(t)

	const priorAnswer = "PRIOR-ANSWER-must-not-export"
	body, err := block.NewDocumentCodec(block.GlobalRegistry()).Serialize([]domain.SieveBlock{
		domain.NewSieveBlock(block.KindProse, "pr-1", map[string]interface{}{"content": "user prose stays"}),
		domain.NewSieveBlock("code", "co-1", map[string]interface{}{
			"id": "co-1", "language": "go", "source": "x := 1", "status": block.BlockStatusComplete,
		}),
		domain.NewSieveBlock("ai-block", "ab-1", map[string]interface{}{
			"id": "ab-1", "ref": "doc", "type": "ASK", "status": block.BlockStatusComplete,
			"question": "what is x?", "response": priorAnswer,
		}),
	})
	if err != nil {
		t.Fatalf("seed serialize: %v", err)
	}
	seedBody(t, sp, uuid, body)

	c := dialWS(t, srv, uuid)
	send(t, c, `{"type":"export","opId":"op-x","format":"markdown"}`)
	reply := readUntil(t, c, "export-content", 2*time.Second)

	if reply["opId"] != "op-x" || reply["format"] != "markdown" {
		t.Errorf("export-content must echo opId and format, got %v", reply)
	}
	md, _ := reply["content"].(string)
	if strings.Contains(md, priorAnswer) || strings.Contains(md, "what is x?") {
		t.Errorf("export leaked the ai-block, got %q", md)
	}
	if !strings.Contains(md, "user prose stays") {
		t.Errorf("export lost prose, got %q", md)
	}
	if !strings.Contains(md, "x := 1") {
		t.Errorf("export lost code source, got %q", md)
	}
	if strings.Contains(md, "```code") || strings.Contains(md, "source:") {
		t.Errorf("export leaked the on-disk YAML fence form, got %q", md)
	}
	if strings.Contains(md, "<!--s:") {
		t.Errorf("export leaked prose sentinels, got %q", md)
	}

	// The confluence format goes through the same filter, rendered as Confluence
	// storage format.
	send(t, c, `{"type":"export","opId":"op-storage","format":"confluence"}`)
	storage := readUntil(t, c, "export-content", 2*time.Second)
	if storage["opId"] != "op-storage" || storage["format"] != "confluence" {
		t.Errorf("export-content must echo opId and format, got %v", storage)
	}
	content, _ := storage["content"].(string)
	if strings.Contains(content, priorAnswer) {
		t.Errorf("confluence export leaked the ai-block, got %q", content)
	}
	want := "<p>user prose stays</p>\n\n" +
		"<ac:structured-macro ac:name=\"code\" ac:schema-version=\"1\">\n" +
		"  <ac:parameter ac:name=\"language\">go</ac:parameter>\n" +
		"  <ac:plain-text-body><![CDATA[x := 1]]></ac:plain-text-body>\n" +
		"</ac:structured-macro>"
	if content != want {
		t.Errorf("confluence export = %q, want %q", content, want)
	}

	// confluence-cloud differs only in PlantUML diagrams, which this document
	// has none of.
	send(t, c, `{"type":"export","opId":"op-cloud","format":"confluence-cloud"}`)
	cloud := readUntil(t, c, "export-content", 2*time.Second)
	if cloud["opId"] != "op-cloud" || cloud["format"] != "confluence-cloud" {
		t.Errorf("export-content must echo opId and format, got %v", cloud)
	}
	if content, _ := cloud["content"].(string); content != want {
		t.Errorf("confluence-cloud export = %q, want %q", content, want)
	}

	// An unknown format is refused, not silently served as markdown.
	send(t, c, `{"type":"export","opId":"op-pdf","format":"pdf"}`)
	errFrame := readUntil(t, c, "error", 2*time.Second)
	if msg, _ := errFrame["message"].(string); !strings.Contains(msg, "pdf") {
		t.Errorf("error message = %q, want it to name the refused format", msg)
	}
	closeAndSettle(c)
}

// The focus frame is the dwell ping: it raises the document's focus count and
// answers nothing at all.
func TestWS_Focus_RaisesTheDocumentsFocusCount(t *testing.T) {
	srv, sp, _, uuid := newWsTestServer(t)
	c := dialWS(t, srv, uuid)

	before := 0
	if doc, err := sp.Documents.LoadByUUID(uuid); err == nil {
		before = doc.Meta().FocusCount()
	}
	send(t, c, `{"type":"focus"}`)

	deadline := time.Now().Add(2 * time.Second)
	for {
		doc, err := sp.Documents.LoadByUUID(uuid)
		if err == nil && doc.Meta().FocusCount() == before+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("focus count never rose past %d", before)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Nothing is written back: a reply nobody consumes is a contract nobody
	// maintains.
	_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, raw, err := c.ReadMessage(); err == nil {
		t.Errorf("focus must be unanswered, got %q", string(raw))
	}
	closeAndSettle(c)
}

// set-presenting records Presentation Mode on the session tab, answers nothing,
// and claims no ownership; the next load hands the flag back, and clearing it
// leaves the load answer without one.
func TestWS_SetPresenting_RecordsOnTheTabAndLoadHandsItBack(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	srv, sp, h, uuid := newWsTestServer(t)
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs = []domain.Tab{{ID: uuid, Mode: "wysiwyg"}}
	}); err != nil {
		t.Fatalf("UpdateSession: %v", err)
	}
	if h.isMutating(protocol.TypeSetPresenting) {
		t.Error("set-presenting must not claim listener ownership")
	}

	c := dialWS(t, srv, uuid)
	for _, presenting := range []bool{true, false} {
		send(t, c, `{"type":"set-presenting","presenting":`+map[bool]string{true: "true", false: "false"}[presenting]+`}`)
		waitFor(t, func() bool {
			tabs := sp.State.LoadSession().Tabs
			return len(tabs) == 1 && tabs[0].Presenting == presenting
		}, "presenting never recorded")

		send(t, c, `{"type":"load","opId":"op-load"}`)
		reply := readUntil(t, c, protocol.TypeLoadContent, 2*time.Second)
		if got, _ := reply["presenting"].(bool); got != presenting {
			t.Errorf("load answer presenting = %v, want %v", reply["presenting"], presenting)
		}
	}
	closeAndSettle(c)
}

// notebookPageOnWire is the page of every notebook newNotebookOnWire creates.
const notebookPageOnWire = "019a0000-0000-7000-8000-000000000011"

// newNotebookOnWire creates a notebook titled Ideas of one page in the harness's store. The
// ink-page kind registers for the test: the harness wires only prose.
func newNotebookOnWire(t *testing.T, sp *sieve.ServiceProvider) *domain.Notebook {
	t.Helper()
	block.RegisterProcessor(ink.NewInkPageKind())
	nb, err := sp.Notebooks.Create(func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	page := domain.SieveBlock{ID: notebookPageOnWire, Kind: domain.PageKind, Attrs: map[string]interface{}{"id": notebookPageOnWire, "bounds": "fixed"}}
	nb, err = sp.Notebooks.Update(nb.UUID(), func(nb *domain.Notebook) { nb.Rebuild([]domain.SieveBlock{page}) })
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	return nb
}

// A notebook's channel loads its pages under its own kind at its version, refuses every frame
// that would edit it — an ack or an error frame, never silence — runs no text inspection, and
// writes nothing when it closes.
func TestWS_Notebook_LoadsItsPagesAndRefusesEdits(t *testing.T) {
	srv, sp, _, _ := newWsTestServer(t)
	nb := newNotebookOnWire(t, sp)
	uuid := nb.UUID()

	conn := dialWS(t, srv, uuid)
	send(t, conn, `{"type":"load","opId":"op-load"}`)
	reply := readUntil(t, conn, protocol.TypeLoadContent, 2*time.Second)
	blocks, _ := reply["blocks"].([]interface{})
	if reply["kind"] != string(domain.NotebookKind) || reply["uuid"] != uuid || len(blocks) != 1 || reply["version"] != float64(nb.Version()) {
		t.Fatalf("load = %v, want the notebook's one page at its version", reply)
	}
	if first, _ := blocks[0].(map[string]interface{}); first["id"] != notebookPageOnWire {
		t.Errorf("block id = %v, want the notebook's page", first["id"])
	}
	if want := map[string]interface{}{"find": true, "replace": false, "spell-check": false}; !reflect.DeepEqual(reply["abilities"], want) {
		t.Errorf("abilities = %v, want a read-only text-bearing container's: %v", reply["abilities"], want)
	}

	// An ack names its refusal in "error"; a frame with no ack is answered by an
	// error frame naming the verb, so a refusal left over from an earlier case
	// cannot answer for a later one.
	page := notebookPageOnWire
	for _, tc := range []struct{ name, frame, answer, field, says string }{
		{"block-op", `{"type":"block-op","opId":"o1","op":{"type":"update-block","blockId":"` + page + `","kind":"ink-page","attrs":{"name":"y"}}}`, protocol.TypeBlockOpAck, "error", "update-block"},
		{"text-replace", `{"type":"text-replace","opId":"o2","blockId":"` + page + `","quote":"x","grain":"literal"}`, protocol.TypeTextReplaceAck, "error", "text-replace"},
		{"extract", `{"type":"extract","opId":"o3","blockId":"` + page + `","targetKind":"prose","entries":[{"mimeType":"text/plain","content":"y"}]}`, protocol.TypeExtractAck, "error", "extract"},
		{"enter-markdown", `{"type":"enter-markdown","opId":"o4"}`, protocol.TypeError, "message", "enter-markdown"},
		{"export", `{"type":"export","opId":"o5"}`, protocol.TypeError, "message", "export"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			send(t, conn, tc.frame)
			for {
				answer := readUntil(t, conn, tc.answer, 2*time.Second)
				msg, _ := answer[tc.field].(string)
				if !strings.Contains(msg, tc.says) {
					continue
				}
				if !strings.Contains(msg, "is a notebook") {
					t.Errorf("%s = %v, want the notebook refusal", tc.answer, answer)
				}
				return
			}
		})
	}
	send(t, conn, `{"type":"paste","opId":"o6","kind":"smart","entries":[{"mimeType":"text/plain","content":"y"}]}`)
	if ack := readUntil(t, conn, protocol.TypePasteAck, 2*time.Second); ack["outcome"] != "none" {
		t.Errorf("paste-ack = %v, want nothing pasted", ack)
	}
	expectNoMessage(t, conn, protocol.TypeTextMarks, 300*time.Millisecond)
	closeAndSettle(conn)

	stored, err := sp.Notebooks.Load(uuid)
	if err != nil || stored.Version() != nb.Version() || len(stored.Pages()) != 1 || stored.Pages()[0].StringAttr("name") != "" {
		t.Errorf("the notebook changed: %+v, %v", stored, err)
	}
}

// chatRunner is a CLI runner standing in for a model: each run is answer, whose result is the
// run's final message, and a run is counted when it starts.
type chatRunner struct {
	runs   atomic.Int32
	answer func(run int) (string, error)
}

func (r *chatRunner) Run(ai.Run, ai.ResponseNote) (string, error) {
	return r.answer(int(r.runs.Add(1)))
}

// newChatOnWire creates a chat in the harness's store and wires the ai-block kind to a runner that
// answers with answer, in the smart tier; the runner execs no CLI. The registry is restored to
// prose alone when the test ends.
func newChatOnWire(t *testing.T, sp *sieve.ServiceProvider, answer func(run int) (string, error)) (string, *chatRunner) {
	t.Helper()
	stub := filepath.Join(t.TempDir(), "stub-ai-cli")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write stub CLI: %v", err)
	}
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		*settings = domain.DefaultSettings()
		settings.CLI, settings.CLIPath = "claude", stub
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	prompts, err := ai.NewPromptService(sp.Store)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	runner := &chatRunner{answer: answer}
	aiSvc := ai.NewAIService(sp.State, prompts, sp.Documents, nil, "")
	aiSvc.SetRunner(runner)
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{AI: aiSvc, State: sp.State}))
	t.Cleanup(func() {
		block.ResetRegistry()
		block.RegisterProcessor(&processors.ProseProcessor{})
	})
	c, err := sp.Chats.Create("")
	if err != nil {
		t.Fatalf("Create chat: %v", err)
	}
	return c.UUID(), runner
}

const twoBlockQuestion = `[{"id":"q-1","kind":"prose","attrs":{"content":"What is a chat?"}},{"kind":"prose","attrs":{"content":"And a turn?"}}]`

// chatExchange is the exchange the frame carries as its attrs hold it: the contents of its question
// and answer blocks, and its status.
func chatExchange(t *testing.T, attrs map[string]interface{}) (question, answer []string, status interface{}) {
	t.Helper()
	b := domain.SieveBlock{Kind: block.KindAIBlock, Attrs: attrs}
	for _, el := range b.Elements(block.QuestionAttr) {
		question = append(question, el.Content())
	}
	for _, el := range b.Elements(block.AnswerAttr) {
		answer = append(answer, el.Content())
	}
	return question, answer, attrs["status"]
}

// A chat's channel loads its exchanges as the blocks it holds, kind chat. An exchange asked with a
// two-block question arrives as a created block holding both blocks verbatim, its answer arrives as
// an update of that block, and a load after it serves the answered exchange.
func TestWS_Chat_AnExchangeIsAskedAnsweredAndLoaded(t *testing.T) {
	srv, sp, _, _ := newWsTestServer(t)
	uuid, _ := newChatOnWire(t, sp, func(int) (string, error) { return "A chat is a list of exchanges.", nil })

	conn := dialWS(t, srv, uuid)
	send(t, conn, `{"type":"load","opId":"op-load"}`)
	empty := readUntil(t, conn, protocol.TypeLoadContent, 2*time.Second)
	if blocks, _ := empty["blocks"].([]interface{}); empty["kind"] != string(domain.ChatKind) || empty["uuid"] != uuid || len(blocks) != 0 {
		t.Fatalf("load of a new chat = %v, want kind chat, no blocks", empty)
	}

	send(t, conn, `{"type":"chat-append-exchange","question":`+twoBlockQuestion+`}`)
	created := readUntil(t, conn, protocol.TypeInsertBlock, 2*time.Second)
	id, _ := created["id"].(string)
	attrs, _ := created["attrs"].(map[string]interface{})
	question, _, status := chatExchange(t, attrs)
	if created["kind"] != block.KindAIBlock || id == "" || created["index"] != float64(0) ||
		fmt.Sprint(question) != fmt.Sprint([]string{"What is a chat?", "And a turn?"}) || status == block.BlockStatusComplete {
		t.Fatalf("created block = %v, want a new exchange at index 0 holding the two question blocks", created)
	}
	if first := (domain.SieveBlock{Attrs: attrs}).Elements(block.QuestionAttr)[0]; first.ID != "q-1" {
		t.Errorf("the first question block is %q, want the id the client gave it", first.ID)
	}
	var answered map[string]interface{}
	for answered == nil {
		update := readUntil(t, conn, protocol.TypeBlockAttrsUpdated, 5*time.Second)
		if update["id"] != id {
			t.Fatalf("update names %v, want the exchange %q", update["id"], id)
		}
		if attrs, _ := update["attrs"].(map[string]interface{}); attrs["status"] == block.BlockStatusComplete {
			answered = attrs
		}
	}
	if _, answer, _ := chatExchange(t, answered); fmt.Sprint(answer) != fmt.Sprint([]string{"A chat is a list of exchanges."}) {
		t.Errorf("answer = %v, want the model's message", answer)
	}

	send(t, conn, `{"type":"load","opId":"op-reload"}`)
	loaded := readUntil(t, conn, protocol.TypeLoadContent, 2*time.Second)
	blocks, _ := loaded["blocks"].([]interface{})
	if first, _ := blocks[0].(map[string]interface{}); loaded["kind"] != string(domain.ChatKind) || len(blocks) != 1 || first["id"] != id {
		t.Errorf("load = %v, want the one exchange", loaded)
	}
	closeAndSettle(conn)
}

// What a chat's channel refuses is refused with an answer: a question with no block, an unreadable
// one, a block op, which a chat does not take, and a retry of an exchange that has an answer.
func TestWS_Chat_RefusesWhatItDoesNotTake(t *testing.T) {
	srv, sp, _, _ := newWsTestServer(t)
	uuid, runner := newChatOnWire(t, sp, func(int) (string, error) { return "An answer.", nil })

	conn := dialWS(t, srv, uuid)
	send(t, conn, `{"type":"chat-append-exchange","question":[{"kind":"prose","attrs":{"content":"Hello?"}}]}`)
	id, _ := readUntil(t, conn, protocol.TypeInsertBlock, 2*time.Second)["id"].(string)
	for status := ""; status != block.BlockStatusComplete; {
		attrs, _ := readUntil(t, conn, protocol.TypeBlockAttrsUpdated, 5*time.Second)["attrs"].(map[string]interface{})
		status, _ = attrs["status"].(string)
	}

	for _, tc := range []struct{ name, frame, answer, field, says string }{
		{"a question with no block", `{"type":"chat-append-exchange","question":[]}`, protocol.TypeError, "message", "holds at least one block"},
		{"a question that is not a list", `{"type":"chat-append-exchange","question":"Hello?"}`, protocol.TypeError, "message", "unreadable"},
		{"a block op", `{"type":"block-op","opId":"o1","op":{"type":"create-block","kind":"prose","attrs":{"content":"x"}}}`, protocol.TypeBlockOpAck, "error", "is a chat"},
		{"a retry of an answered exchange", `{"type":"retry-block-job","id":"` + id + `"}`, protocol.TypeError, "message", "has an answer"},
		{"a retry of a block the chat lacks", `{"type":"retry-block-job","id":"nothing"}`, protocol.TypeError, "message", "no such block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			send(t, conn, tc.frame)
			if msg, _ := readUntil(t, conn, tc.answer, 2*time.Second)[tc.field].(string); !strings.Contains(msg, tc.says) {
				t.Errorf("%s = %q, want it to say %q", tc.answer, msg, tc.says)
			}
		})
	}
	closeAndSettle(conn)

	stored, err := sp.Chats.Load(uuid)
	if err != nil || len(stored.Exchanges()) != 1 || runner.runs.Load() != 1 {
		t.Errorf("a refused frame changed the chat: %+v (%d runs), %v", stored.Exchanges(), runner.runs.Load(), err)
	}
}

// A retry-block-job of an exchange whose run failed runs it again, in a chat as in a note: the
// exchange goes back to pending and its second answer arrives as an update.
func TestWS_Chat_ARetryRerunsAFailedExchange(t *testing.T) {
	srv, sp, _, _ := newWsTestServer(t)
	uuid, runner := newChatOnWire(t, sp, func(run int) (string, error) {
		if run == 1 {
			return "", errors.New("cli exited with status 1")
		}
		return "Second time lucky.", nil
	})

	conn := dialWS(t, srv, uuid)
	send(t, conn, `{"type":"chat-append-exchange","question":[{"kind":"prose","attrs":{"content":"Will this fail?"}}]}`)
	id, _ := readUntil(t, conn, protocol.TypeInsertBlock, 2*time.Second)["id"].(string)
	for status := ""; status != block.BlockStatusError; {
		attrs, _ := readUntil(t, conn, protocol.TypeBlockAttrsUpdated, 5*time.Second)["attrs"].(map[string]interface{})
		status, _ = attrs["status"].(string)
	}

	send(t, conn, `{"type":"retry-block-job","id":"`+id+`"}`)
	for {
		attrs, _ := readUntil(t, conn, protocol.TypeBlockAttrsUpdated, 5*time.Second)["attrs"].(map[string]interface{})
		if attrs["status"] == block.BlockStatusComplete {
			if _, answer, _ := chatExchange(t, attrs); fmt.Sprint(answer) != fmt.Sprint([]string{"Second time lucky."}) {
				t.Errorf("answer = %v, want the second run's", answer)
			}
			break
		}
	}
	if runs := runner.runs.Load(); runs != 2 {
		t.Errorf("the model ran %d times, want 2", runs)
	}
	closeAndSettle(conn)
}

// One assembly answers the load of every container: a document, in either mode, from what it holds
// as stored; a chat, a notebook and a node from the session the editor opens. Each answer carries
// what its container has and nothing it lacks — a chat no version, a node no name and no meta, only
// a document a body — every container its whole .meta, and a notebook with neither a name nor a
// title is called domain.UntitledNotebook.
func TestDocumentContent_OneAnswerForEveryContainer(t *testing.T) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	_, sp, _, buffer := newWsTestServer(t)
	seedBody(t, sp, buffer, "hello from disk")
	stored, err := sp.Documents.LoadByUUID(buffer)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := sp.Documents.New()
	if err != nil {
		t.Fatal(err)
	}
	raw.SetBody([]byte("# Raw\n"))
	if raw, err = sp.Documents.Save(raw); err != nil {
		t.Fatal(err)
	}
	seedStoredMeta(t, sp, raw.UUID(), "mode", "markdown")
	if raw, err = sp.Documents.LoadByUUID(raw.UUID()); err != nil {
		t.Fatal(err)
	}

	chat, err := sp.Chats.Create("Planning")
	if err != nil {
		t.Fatal(err)
	}
	nb := newNotebookOnWire(t, sp)
	untitled, err := sp.Notebooks.Create(func(string) map[string]string { return domain.NotebookFacts{}.Meta() })
	if err != nil {
		t.Fatal(err)
	}

	const node = "019a0000-0000-7000-8000-00000000a0de"
	nodeURI := domain.NewContainerAddress(node).String()
	sp.Editor.SetNodes(editor.NewRouter(&stubSource{nodes: map[string]domain.NodeDescriptor{
		nodeURI: {URI: nodeURI, ID: node, Kind: "test-node", Title: "A node", Attrs: map[string]interface{}{"content": "x"}},
	}}))

	document := map[string]interface{}{"find": true, "replace": true, "spell-check": true}
	readOnly := map[string]interface{}{"find": true, "replace": false, "spell-check": false}
	for _, tc := range []struct {
		name string
		uuid string
		want map[string]interface{}
		// metaKey is a key of the answer's meta beside the container's uuid, and metaValue its
		// value; "" for an answer that carries no meta.
		metaKey, metaValue string
	}{
		{"a buffer in wysiwyg", buffer, map[string]interface{}{
			"body": "hello from disk", "mode": "wysiwyg", "uuid": buffer, "kind": "buffer", "name": stored.Name(),
			"scroll": 0.0, "version": float64(stored.Version()), "blocks": 1, "abilities": document}, "display_name", stored.Name()},
		{"a buffer in markdown", raw.UUID(), map[string]interface{}{
			"body": "# Raw\n", "mode": "markdown", "uuid": raw.UUID(), "kind": "buffer", "name": raw.Name(),
			"scroll": 0.0, "version": float64(raw.Version())}, "mode", "markdown"},
		{"a chat", chat.UUID(), map[string]interface{}{
			"body": "", "mode": "wysiwyg", "uuid": chat.UUID(), "kind": string(domain.ChatKind), "name": "Planning",
			"scroll": 0.0, "version": 0.0, "abilities": readOnly}, "display_name", "Planning"},
		{"a notebook", nb.UUID(), map[string]interface{}{
			"body": "", "mode": "wysiwyg", "uuid": nb.UUID(), "kind": string(domain.NotebookKind), "name": "Ideas",
			"scroll": 0.0, "version": float64(nb.Version()), "blocks": 1, "abilities": readOnly}, "note_title", "Ideas"},
		{"a notebook with neither a name nor a title", untitled.UUID(), map[string]interface{}{
			"body": "", "mode": "wysiwyg", "uuid": untitled.UUID(), "kind": string(domain.NotebookKind), "name": domain.UntitledNotebook,
			"scroll": 0.0, "version": float64(untitled.Version()), "abilities": readOnly}, "note_title", ""},
		{"a node", node, map[string]interface{}{
			"body": "", "mode": "wysiwyg", "uuid": node, "kind": "test-node",
			"scroll": 0.0, "version": 0.0, "blocks": 1, "abilities": map[string]interface{}{"find": false, "replace": false, "spell-check": false}}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content, ok := documentContent{sp: sp}.read(tc.uuid)
			if !ok {
				t.Fatal("nothing was read")
			}
			encoded, err := json.Marshal(content)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]interface{}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if blocks, ok := got["blocks"].([]interface{}); ok {
				got["blocks"] = len(blocks)
			}
			meta, carried := got["meta"].(map[string]interface{})
			delete(got, "meta")
			if carried != (tc.metaKey != "") || (carried && (meta["uuid"] != tc.uuid || meta[tc.metaKey] != tc.metaValue)) {
				t.Errorf("meta %v; want its uuid and %s %q", meta, tc.metaKey, tc.metaValue)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("answered %s\nwant      %v", encoded, tc.want)
			}
		})
	}
}
