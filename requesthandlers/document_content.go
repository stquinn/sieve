package requesthandlers

import (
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
// A prompt id (prompt:{name}) resolves to the task's addendum, raw, in markdown mode; a note
// resolves THROUGH the shadow, which mints prose handles, so the editor and the
// shadow share block identity from the first render; a chat, a notebook or any
// other node the editor opens resolves to its blocks, through the same open
// session its channel reads.
func (c documentContent) read(uuid string) (protocol.DocumentContent, bool) {
	tab := c.tab(uuid)

	if name, isPrompt := strings.CutPrefix(uuid, "prompt:"); isPrompt {
		body, err := c.sp.Prompts.Addendum(name)
		if err != nil {
			return protocol.DocumentContent{}, false
		}
		return protocol.DocumentContent{Body: body, Mode: "markdown", UUID: uuid, Kind: domain.TabKindPrompt, Scroll: tab.Scroll}, true
	}

	if !tab.IsDocument() {
		return c.readContainer(uuid, tab)
	}
	doc, err := c.sp.Documents.LoadByUUID(uuid)
	if err != nil {
		return c.readContainer(uuid, tab)
	}
	mode := doc.Meta().All()["mode"]
	if mode == "" {
		mode = "wysiwyg"
	}
	content := protocol.DocumentContent{
		Body:       string(doc.Body()),
		Mode:       mode,
		UUID:       doc.UUID(),
		Kind:       string(doc.Kind()),
		Name:       doc.Meta().DisplayName(),
		Scroll:     tab.Scroll,
		Version:    doc.Meta().Version(),
		Presenting: tab.Presenting,
	}
	// WYSIWYG renders from the block list, so ensuring the shadow here is the
	// identity step: whichever of this read and the document channel comes first
	// mints the ids, and the other reuses that same shadow. Markdown mode serves
	// the raw body only — the client never builds blocks there.
	if mode != "markdown" {
		_ = c.sp.Editor.Open(uuid)
		if blocks, ok := c.sp.Editor.FrontendBlocks(uuid); ok {
			content.Blocks = blocks
		}
	}
	content.Abilities = c.abilities(uuid)
	return content, true
}

// readContainer returns the content of uuid as the blocks the editor opens it to — a chat's
// exchanges in order, kind chat; a notebook's pages, any number of them, of the notebook's kind,
// at its version and with its own facts as attrs; or another node's one block, unversioned — or
// false when the editor opens nothing there.
func (c documentContent) readContainer(uuid string, tab domain.Tab) (protocol.DocumentContent, bool) {
	if err := c.sp.Editor.Open(uuid); err != nil {
		return protocol.DocumentContent{}, false
	}
	blocks, ok := c.sp.Editor.FrontendBlocks(uuid)
	if !ok {
		return protocol.DocumentContent{}, false
	}
	if c.sp.Editor.IsChat(uuid) {
		content := protocol.DocumentContent{Mode: "wysiwyg", UUID: uuid, Kind: domain.ChatKind, Scroll: tab.Scroll, Blocks: blocks, Abilities: c.abilities(uuid)}
		if chat, err := c.sp.Chats.Load(uuid); err == nil {
			content.Name = chat.Name()
		}
		return content, true
	}
	kind, ok := c.sp.Editor.ContainerKind(uuid)
	if !ok {
		return protocol.DocumentContent{}, false
	}
	content := protocol.DocumentContent{
		Mode:      "wysiwyg",
		UUID:      uuid,
		Kind:      kind,
		Scroll:    tab.Scroll,
		Blocks:    blocks,
		Attrs:     c.sp.Editor.ContainerAttrs(uuid),
		Abilities: c.abilities(uuid),
	}
	if version, stored := c.sp.Editor.ContainerVersion(uuid); stored {
		content.Version = version
	}
	if name, stored := c.sp.Editor.ContainerName(uuid); stored {
		content.Name = name
	}
	return content, true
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
