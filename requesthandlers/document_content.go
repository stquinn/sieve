package requesthandlers

import (
	"maps"
	"strings"

	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/protocol"
)

// documentContent assembles a container as the editor mounts it. Two transports
// ask for the same thing — the document wire's load frame for a note or a block
// container, HTTP for a prompt pseudo-document, which opens no channel — so the
// assembly lives on one type rather than once per handler.
type documentContent struct {
	sp *sieve.ServiceProvider
}

// read returns the content for uuid, or false when nothing is stored under it.
// A prompt id (prompt:{name}) resolves to the task's addendum, raw, in markdown
// mode. Every container is answered by one assembly: a document's body, mode and
// what it is (kind, name, version, .meta) are read from it as stored, and in WYSIWYG
// its blocks THROUGH the shadow, which mints prose handles, so the editor and
// the shadow share block identity from the first render; a chat, a notebook or
// any other node the editor opens answers what it is and its blocks from the
// same open session its channel reads.
func (c documentContent) read(uuid string) (protocol.DocumentContent, bool) {
	tab := c.tab(uuid)

	if name, isPrompt := strings.CutPrefix(uuid, "prompt:"); isPrompt {
		body, err := c.sp.Prompts.Addendum(name)
		if err != nil {
			return protocol.DocumentContent{}, false
		}
		return protocol.DocumentContent{Body: body, Mode: "markdown", UUID: uuid, Kind: string(domain.TabKindPrompt), Scroll: tab.Scroll}, true
	}

	content := protocol.DocumentContent{Mode: "wysiwyg", UUID: uuid, Scroll: tab.Scroll}
	doc := c.document(uuid, tab)
	if doc != nil {
		content.Body = string(doc.Body())
		content.Presenting = tab.Presenting
		content.Kind, content.Name, content.Version = string(doc.Kind()), doc.Name(), doc.Version()
		content.Meta = maps.Clone(doc.Meta().All())
		if mode := doc.Meta().Mode(); mode != "" {
			content.Mode = mode
		}
	}
	// WYSIWYG renders from the block list, so opening the session here is the
	// identity step: whichever of this read and the document channel comes first
	// mints the ids, and the other reuses that same session. Markdown mode serves
	// a document's raw body only — the client never builds blocks there.
	if content.Mode != "markdown" {
		opened := c.sp.Editor.Open(uuid) == nil
		blocks, held := c.sp.Editor.FrontendBlocks(uuid)
		if doc == nil && (!opened || !held) {
			return protocol.DocumentContent{}, false
		}
		content.Blocks = blocks
	}
	if doc == nil {
		content.Kind, _ = c.sp.Editor.ContainerKind(uuid)
		content.Name, _ = c.sp.Editor.ContainerName(uuid)
		content.Version, _ = c.sp.Editor.ContainerVersion(uuid)
		content.Meta = c.sp.Editor.ContainerMeta(uuid)
	}
	content.Abilities = c.abilities(uuid)
	return content, true
}

// document is the document uuid names as stored now, when its tab shows a
// document; nil otherwise. A uuid with no tab is read as a document.
func (c documentContent) document(uuid string, tab domain.Tab) domain.Document {
	if !tab.IsDocument() {
		return nil
	}
	doc, err := c.sp.Documents.LoadByUUID(uuid)
	if err != nil {
		return nil
	}
	return doc
}

// tab is uuid's session tab, or the zero Tab when there is none — a tab never
// opened parks at the top, is not presenting and is read as a document, the same
// as a tab saved before tabs carried a kind.
func (c documentContent) tab(uuid string) domain.Tab {
	if c.sp.State == nil {
		return domain.Tab{}
	}
	tab, _ := c.sp.State.LoadSession().Tab(uuid)
	return tab
}

// abilities is what can be done with uuid while it is open: with its text, and
// what an AI can do with it; nil when no session holds it open, which a client
// reads as nothing offered.
func (c documentContent) abilities(uuid string) map[string]bool {
	var abilities map[string]bool
	if c.sp.Inspection != nil {
		abilities = c.sp.Inspection.AbilitiesOf(uuid)
	}
	for word, on := range c.sp.Editor.AIAbilities(uuid) {
		if abilities == nil {
			abilities = map[string]bool{}
		}
		abilities[word] = on
	}
	return abilities
}
