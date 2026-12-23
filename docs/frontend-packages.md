# The frontend's JS packages

What each package under `frontend/src/static/` holds and what it may import. How the JS inside
them is written is `docs/how-to-idiomatic-js.md`; why the packages are cut this way is
`docs/design/specs/2026-07-08-workspace-editor-component-model.md`.

## 1. The DAG

Five packages behind one firewall, over one generated leaf:

```
generated ← {contract, renderers, container, lens, shell}
contract ← {renderers, container, lens, shell}
renderers ← lens
{container, lens} ← shell
```

- `generated/` is the bindings' models and events (§7): Go's types and words, which call nothing,
  and which every package may import. Its service modules, which call Go, are imported by
  `ServiceContext` alone.
- `contract/` is the leaf both sides import: the Lens↔Host wall. Its types are the generated
  models wherever a type is Go's.
- `container/` is the host data plane.
- `renderers/` is PM-free block look-and-feel.
- `lens/` holds the views.
- `shell/` is the composition root that mounts them.

A mount is a HOST verb: `MountBinding` binds one uuid, hands the lens a provider reading that
container's model, and the lens reads-and-paints on `onChanged` — so the ORIGIN of a mutation (a
lens verb, a menu, an AI job, the watcher) is indistinguishable by construction.

Lenses are transport-blind: a lens reads its container from the provider it was handed and calls
Go on the bound services its host carries (`host.editor`, `host.desktop`), knowing nothing of where
they came from. A bound
call is made by `container/` and `shell/` alone, through `ServiceContext`; what Go tells the page
reaches it as a typed Wails event through `DesktopBridge`. The `fetch` left is the shell's, for
the fragments Go renders.

## 2. `contract/` — the Lens↔Host wall

- The provider hierarchy: `ContainerProvider` → `BlockContainerProvider` / `WholeContentProvider` /
  `InkContainerProvider` (`ink-container-provider.js`: `loadPage` and the ink feed's event
  typedefs; beside it `InkPageSource`, what a sheet asks of the ink it draws, and `InkPagePort`,
  what a host hands a renderer to reach one page's ink by the page's `origin` as an `InkPageLink`,
  which also gives the notebook's uuid, facts, name and pages and the page's attrs there, tells a
  holder that read them (`InkPageListener.onNotebookChanged`) when the name, the pages or the
  page's attrs change, and says whether the notebook can transcribe (`canTranscribe`))
  / `ChatContainerProvider` (`chat-container-provider.js`: `getExchanges`, `nameNow`, `rename`).
  A provider is the container's MODEL: it carries no verb that edits the container's blocks. A view
  edits on the `LensHost`'s `editor` (below), naming the provider's uuid — `ApplyOp` for a block op,
  `Paste` / `Place` / `PasteSlice` / `Drop` for a paste, `Extract`, `ReplaceText`,
  `AppendExchange` for a chat's question, and a block's job run again or stopped — and reads
  what the call changed back from the model. A `BlockContainerProvider` adds `mergeOrder` (a read:
  the whole order a statement about some children implies, which a view reads before it sends a
  set-order) and the spelling switch.
- `ContainerUpdateListener`.
- `ContainerFeedListener` (`container-feed-listener.js`): host → lens, what happens to a container
  that is not its state.
- `LensHost` (`lens-host.js`): what a host hands every lens it mounts (`lensHost` option, the
  editor's `lensHost`) and the lens hands every renderer it draws (`lensHost` render option). It
  carries only what ANY lens may need, as six services fixed at construction:
  - `desktop` — the bound `Desktop` service itself, typed by its generated module and never
    imported by a lens: `RevealAsset(address)`, `ExportAsset(address)` and `PickFile()`, which
    resolves the one file the person chose as a `PickedFile` (a paste's `ContentEntry`), null when
    nothing was chosen, and rejects with Go's reason when the file is refused. A lens that asks
    handles a rejection where it asks.
  - `editor` — the bound `Editor` service, whole, the same way (`EditorService`, typed by its
    generated module): every verb, each naming its container by uuid. The workspace's is the
    `OrderedEditor`'s (`shell/`), so a verb Go declares ordered is served after the calls made
    before it on that container and every other goes at once (a Stop does not wait on a save), and
    what a call changed is in the provider's model before the call answers; a lens calls each as
    it is. Every edit a view makes is a call on it: a block op, a paste, an extraction, a text
    replacement, the markdown seed (`EnterMarkdown`), a buffer handed over unparsed
    (`UpdateMarkdown`), a save (`Flush`). A view states a call it does not wait on with
    `EditorCall.settle` (`lens-host.js`), which logs a refusal and never throws it at the gesture,
    and anchors a new block with `EditorCall.anchor`. A draft's host carries the draft's own
    editor (`InMemoryContainerProvider.editor`, `container/`), which has `ApplyOp` alone; a view
    asks whether a verb is there before it calls it, so a draft offers no paste, extraction,
    Retry or Stop. Null for the inert host. A renderer reaches it as its `job` (`BlockJob`,
    `renderers/`) and through its `_pushAttrs`.
  - `tabs` — `open(address, seek?)` (void; an address is opaque: what opening it means is the
    host's to decide, and the workspace's asks Go).
  - `look` — `getVersion()` and the redraw signal, `subscribe(listener)` / `unsubscribe(listener)`
    with a `RedrawListener`'s `onRedraw`: what was drawn from the host's look is stale.
  - `ask` — `open()`: the host's Ask panel, over whatever the lens's selection names.
  - `help` — `show()`: the host's keyboard shortcuts.

  The toolbar's chrome is the host's, its contents the lens's (`_toolbarGroups()`): no toolbar verb
  is on the host. Formatting and inserts, web clip, attach, Explain and Ask are the lens's own verbs,
  the one its toolbar, slash menu and context menu all reach; spelling is the document provider's
  (`BlockContainerProvider.isSpellChecked` / `requestSpellCheck`). `INERT_LENS_HOST` is the host of
  a lens or renderer mounted with none: frozen, each service inert, `PickFile` resolving null, no
  `editor`.
  Nothing behind the wall reads a page global or hears a `document` event for what a `LensHost` says.
- `SelectionListener`, the typed `SieveBlock`, and `ContractViolation`.

It imports nothing but the generated models. What each package may import is one table,
`PACKAGE_DAG` in `frontend/test/lens-isolation.test.js`, which also pins that only
`ServiceContext` imports a module that calls Go.

## 3. `container/` — the host data plane

- `DocumentService` is a document's page work that is more than one call, over the workspace's
  ordered editor (`shell/OrderedEditor`, which also keeps each model by what its calls answer). It
  owns `load` and `restore` (the body and traits of the `Content` Go answers, whose blocks the
  ordered editor has put in the model), `setContents` (two verbs reaching Go as one turn, through
  the ordered editor's `across`), `replaceText` for the host's chrome (resolves `OK`, `STALE` or
  `ERROR` of `TextReplaceOutcome`, `STALE` being Go's `Refusal.RefusalStale` answered in its
  `TextReplaced`) and `closeTabs` (the bound workspace's `CloseTabs`, queued with `across` after
  every call made before on each container it closes).
- `ContainerModel` is the client's ONE follower of a container. `getAbilities()` is the load
  answer's `abilities` (the generated `Ability` words; absent is false), passed on by every
  provider adapter, each of which also answers `canTranscribe()` from it so a renderer can ask: a
  renderer may import the generated *models* (data and enums, which call nothing) and nothing
  that calls Go. A feature's marks (`editor:marks`) are folded by their own word: a complete result replaces the
  feature's whole result in the order it came, any other only the blocks it names; a listener gets
  `onMarksChanged` per block touched, then `onMarkResult(feature, {count, blocks})`. Its `.meta`
  is the load answer's, replaced whole by a `container-updated`. The workspace hands each
  `editor:block-changed` and `editor:marks` event to the model of the container it names; one for
  a container nothing has open is dropped. A block change for a block the model does not hold yet
  (the block, or the one it replaces) waits for it, the latest per block kept, and is folded when
  the block arrives by a page call's change or a load; a load drops every other one waiting, and a
  block removed takes what waited for it with it. `applyContent` loads it from a `Content` a call
  answered (the container, its blocks, its abilities); `mergeOrder` reads the whole order a
  statement naming some of its children implies.
- `ContainerModelFeed` holds a model from the `open` of whoever shows its container (a mount, a
  notebook's connection) to its `close`: a model's lifetime is its mount's.
- `ProviderAdapter` / `BlockProviderAdapter` / `InkProviderAdapter` / `ChatProviderAdapter`
  are the wall: the model, read, over (model, `DocumentService`, the bound services), computing
  nothing. No provider edits its container: a view does, on its host's `editor`. A provider keeps
  a verb only for what is not an edit of the container's blocks. `BlockProviderAdapter` is a
  document's provider: spelling answered from `DocumentService.spelling`, and `setContents`, the
  one edit a provider makes, because it is two verbs that must reach Go as one turn
  (`OrderedEditor.across`), which a lens is not given.
  `ProviderAdapter` delivers every container's feed, and a kind's adapter decides which of its
  events (a notebook's `notebook:ink`) become feed events.
- `InMemoryContainerProvider` (`in-memory-container-provider.js`) is the composer's draft: its
  own model, and its own `editor`, which applies a block op (`ApplyOp`) to that model at once and
  answers nothing. It has nothing behind it, so it has no other verb and no `setContents`.
- `SpellControl` (`container/spell-control.js`, owned by `DocumentService` as `spelling`): spelling
  is checked in every document or in none, so its one switch (`enabled`, `check(enabled)`, the
  bound `SetWorkspaceFeature`) is shared by every document's provider, whose `isSpellChecked` /
  `requestSpellCheck` read and turn it; it also carries the bound workspace's `IgnoreWord` /
  `LearnWord` verbs, which the editor context menu calls.
- `InkConnections` (`ink-connections.js`) is the host's `InkPagePort`: one connection per notebook
  in the window, shared by every page shown of it. A notebook mounted in a tab is `adopt`ed and its
  pages are answered at once over that mount's provider, found by the page whose
  `origin` is the address asked; no release closes them, and `drop` (the mount closing) loses the
  links on it. Any other address is resolved by the host's resolver (`mention-resolve`), and a
  connection is opened (follower model, load) and closed when its last link is released or
  lost. A link is lost when its address resolves to nothing, its notebook cannot be loaded or does
  not hold the page, or the notebook is `deleted`. A connection follows its notebook's model (its
  name and its `ink-page` blocks' ids and names) from the first time a link on it is asked for
  either, until it is closed, and tells each link whose holder has read them when either changed;
  a holder that never asks (a notebook's own page, whose header is claimed) adds nothing.

## 4. `lens/` — a container's views

A lens takes ONE business dependency — a provider — and may import only `contract/`,
`renderers/` and the generated models. This is pinned TRANSITIVELY by `frontend/test/lens-isolation.test.js`, whose
quarantine list names the couplings still to be removed.

### The root

`lens/` itself holds only:

- `lens.js` — the `Lens` base: provider, mount/unmount + subscription, the `onChanged` → `paint`
  dispatch, the presence seam, and `reveal(leaf, seek)`.
- `abstract-editor.js` — `AbstractEditor`.
- `abstract-surface.js` — the surface contract every editor's surfaces implement.
- `mark-cursor.js` — `MarkCursor`, the reader's place in one feature's result (`position`, `step`,
  `current`). A new search stands on its first mark. It draws nothing and orders nothing.
- `mark-delivery.js` — `MarkDelivery`, how every surface delivers a feature's result: each block's
  marks go to the drawer the lens's `DrawnBlocks` holds for its id, a drawer added later or that
  drew again is handed the marks held for it, `holdsMarks` says whether a result names any block, a block nothing drew is counted and not drawn, and exactly one mark is
  shown as current. A result arriving reveals nothing; only a step, or `showCurrent` (which reveals
  the current mark without moving), does. A step forward from a mark not yet revealed reveals it
  and does not move on, for every surface; `currentRevealed` says whether it has been, which a
  surface answers `findMarkShown` from and Replace asks before it writes. A surface that draws only some of its blocks gives it a
  `bring(blockId)`, called just before a mark in that block is revealed. The surfaces' find verbs
  delegate to one, under the generated `Feature.FeatureFind`.
- `lens/document-editor/surfaces/read-only-task-item.js` — `ReadOnlyTaskItem`, the shipping `taskItem`:
  its checkbox is disabled while an ancestor is a read-only region (`isReadOnlyRegion`).
- `extensions.js` — custom TipTap extensions (vanilla JS, not in the vendor bundle). Imported by
  `lens/document-editor/note-editor.js`, `lens/document-editor/context-menu.js` and
  `lens/document-editor/surfaces/wysiwyg-surface.js`.

`reveal(leaf, seek)` brings the leaf an address names into view; it is a no-op unless a lens
overrides it. `Workspace.openAddress(uri, seek)` hands it `OpenTarget.blockId` at the activation its
open causes, before the lens is presented again. `seek`, optional, is the text the opener is looking
for at the leaf (a quote's text), passed from the opener to the lens unread; a lens may use it to
choose what at the leaf to bring into view, and may ignore it. `DigitalNoteLens` reveals a page in
either mode, asked before its pages are known or after, and with `seek` its transcript at the text.
`ChatLens` reveals an exchange (below). A sidebar search result found at a place opens through
`Workspace.openSoughtAt(uuid, at, text)`: `openAddress(at, text)`, with the find bar handed `text` once
the container is presented, as `openSought` does, so a lens that reveals no leaf (a document) still
shows the first match; the container itself when `at` opens nothing.

### The editor hierarchy

`Lens` → `AbstractEditor` → `ProseMirrorEditor` → `NoteEditor` / `ComposerEditor`.

- `AbstractEditor` (`abstract-editor.js`): the surface slot; a mode repertoire declared by the
  subclass; dirty/save/selection. Its seedless modes, which need no content seed, flip without the
  `blocks` capability. It derives the published capabilities (`contract/lens-capabilities.js`):
  `ask` is published by a lens that has `askAi` over a container that can hold the exchange — one
  it mints blocks in (`NoteEditor`, `blocks` being an editor on its host that applies a block op) or
  one that takes a question as an exchange (`ChatLens`, through its host editor's `AppendExchange`). A lens that can be asked may also offer `questionsAsked()`, what was asked of it
  before, oldest first, each as the element list `askAi` takes (`QuestionList.written` of each
  question: the targets an ask adds from the selection left out); `NoteEditor` reads it from its
  ai-blocks and `ChatLens` from its exchanges. It names no mode and imports no ProseMirror, pinned by
  `lens-isolation.test.js`.
- `ProseMirrorEditor` (`lens/document-editor/prosemirror-editor.js`): the TipTap handle and the
  caret-anchor family.

Both editors mount at `#tiptap-mount`.

### One subdirectory per concrete lens

A new lens lands beside the editor, not inside it.

| Directory | Holds |
|---|---|
| `lens/document-editor/` | `ProseMirrorEditor` + `NoteEditor` + the entire PM world: `interaction-policy.js` (`DEFAULT_POLICY`, see `docs/editor-interaction-contract.md`), `context-menu.js` (`EditorContextMenu`: what a right-click in the editor offers, registered on the app's `ContextMenu` for the `editor` context), `summary-edit-dialog.js` (`SummaryEditDialog`, the one-line summary a held file's reference wears), `insert-dialogs.js` (`InsertDialogs`, the URL dialogs behind a document lens's `insertWebClip` / `insertLinkCard`) and `surfaces/` |
| `lens/document-editor/surfaces/` | THE PM package, the quarantine: wysiwyg/markdown surfaces, `node-views/`, `sieve-block-extension.js`, prose machinery, `code-format-action.js` |
| `lens/document-editor/composer/` | `ComposerEditor` |
| `lens/outline/` | `OutlineLens` |
| `lens/block/` | `BlockLens`: the read-only fallback for a container whose kind has no lens of its own |
| `lens/ink/` | `DigitalNoteLens`, `LiveInkLens` (below) |
| `lens/chat/` | `ChatLens` + `ChatThreadSurface`: a chat's exchanges as a conversation, two `ChatMessage`s per exchange, read-only (below) |

### ProseMirror enters in `surfaces/` only

- `lens/document-editor/surfaces/tiptap-vendor.js` is the TipTap/PM vendor seam: the ONLY PM read
  point. The pre-built core bundle it reads is `vendor/tiptap.js`.
- `lens/document-editor/surfaces/node-views/*-node-view.js` are the NodeView PM adapters: thin,
  composition over a renderer. `live-renderers.js` (`LiveRenderers`) is the renderers one kind has
  alive, by block id, preferring the one inside the asking editor, for the entry points that name a
  block by its node (Mod+Enter, expand, the menu): the smart image's and the page's.
- `ink-page-node-view.js` draws a page in a document: an atom whose `InkPageRenderer` owns all of
  its chrome; it adds Mod+Enter (the mode toggle), expand while it has ink drawn or an image, its
  menu items (`Show page` / `Show transcript`, `Open in notebook`, `Copy transcript`), and the
  answer to the renderer's `onOpen`: an `open-container` intent with the page's `origin`, raised to
  the editor's host. Its Transcribe item in the block menu is its renderer's (`retryItem`: the
  renderer's `transcribeLabel` and `retry()`), in place of the framework's `Retry` / `Replay`, which
  a kind without `retryItem` gets by its `status`; drawn as an element, the page is read-only and
  offers none. Its node declares every attr a page block has, a
  page with no `status` reading `''`, so the block read off the node (`sieve/ink-page` on the
  clipboard) is the page whole; the `transcript`, `template` and `view` attrs ride the data-* costume
  as JSON. The framework writes `data-status` only for a block that has a status
  (`NodeViewRegistry.buildBlockHTML`); every other kind's `status` still reads `PENDING` without one.
- `base/` holds only `icons.js` (`SieveIcons`, a frozen map of icon name to SVG string).

### `lens/ink/`

`DigitalNoteLens` has two modes, `page` and `transcript`; Mod+Enter switches. Both are one
`NotebookSurface`, which answers `AbstractSurface.showMode`, so a switch changes its mode without
replacing it (`AbstractEditor` presents another surface only when `showMode` answers false). It
reads the note's facts from the container's `.meta` (`getMeta`, read by `NotebookFacts`,
`renderers/notebook-facts.js`) and its pages from the block list,
and holds once the page the reader is on, the pager, the unseen marks, the seq heard, the scale
and the page the tablet is writing. It keeps no sheet.

- The page shown is drawn by the `ink-page` kind's renderer, `renderers/ink-page-renderer.js`
  (`InkPageRenderer`, §5), a new one per page, built over the note's provider (for its block verbs)
  and handed the lens's `inkPages` with `wholeSurface` and the mode, the scale and the page being
  written that the surface carries from page to page. The renderer finds the page's ink through the
  port by its own `origin`, as it does anywhere else, draws it on its own `InkSheet`, hears the feed
  for it, and pans and zooms it; the surface asks the renderer for what the toolbar and the status bar show (scale, window,
  zoom, stroke count, the unknown-template notice), for Copy page, and to zoom, pan and step the
  scale for the lens's keys. A whiteboard's `−` `+` `100%` `Fit all` and the `⤢` after the sizing
  are the renderer's own controls (`InkPageRenderer.control`) drawn as toolbar buttons; the scale
  drop-down sets the renderer's `scale`. Given the whole surface, the renderer keeps no `view`. The surface hears the feed too, for what it
  says of the note: unseen marks, the seq heard, the page being written and its Live view, a
  restarted log. It claims the renderer's `HEADER` region through `handleBuild` and hides it, since
  the workspace toolbar holds the toggle; with the header claimed the renderer's transcript bar
  draws no Transcribe or New document, and the lens offers them in the toolbar from the renderer's
  own `TRANSCRIBE` and `NEW_DOCUMENT` controls (`NotebookSurface.pageControl`).
- The views are the renderer's (`InkPageRenderer.SHOW`, `showChoices`, `show`): `Page`,
  `Side by side`, disabled without room for both, and `Transcript`. The lens draws a toolbar
  button for each choice of the page shown's `MODE` control (`_modeButtons`, which `InkLens` draws
  in place of the mode toggle), the one shown pressed, and `toggleMode` steps through those
  enabled. Side by side and the transcript are both the lens's `transcript` mode, so the sizing or
  window controls stay in the toolbar while the ink is shown. The surface carries which of the two
  it is from page to page (`NotebookSurface.setInkBeside`) and in its `ReaderView` (`inkBeside`).
- A mode switch keeps the renderer, so its sheet stays attached and hearing the feed while the
  transcript is shown: a whiteboard's window, the size and a stroke under the pen survive a switch.
  A renderer asks for its page no sooner than its ink is shown. In Page view the page turned from
  stays over the page turned to (`data-leaving`) until that is drawn. The surface keeps each side's
  scroll.
- Transcribing and Refresh name and summary are offered only while the provider's `canTranscribe`
  and `canDescribe` say so (the load answer's `transcribe` and `describe` abilities); without
  `transcribe` each page renderer is built read-only and the Transcript toggle shows only when some
  page has a transcript. Each page renderer is handed the lens's `LensHost`, whose `editor` runs a
  page's transcription (its job).
- Find: the surface holds one `MarkDelivery` over the `DrawnBlocks` it hands each page's renderer,
  so the count covers every page and a page drawn later is handed its marks. Its `bring` turns to the
  page whose `transcript` holds the block and shows the transcript through the lens's `setMode`
  (`NotebookSurfaceHost`), the transcript first so the page turned to asks for no ink.
- `reveal(leaf, seek)`: with `seek` on a page with a transcript, the lens shows the transcript and the
  surface scrolls to the first block whose `markedText` (the text find marks, so a diagram's
  script) holds it, ignoring case (the top when none does). The surface presented next is
  taken there too, once: with none showing whenever that is, over one showing within
  `REVEAL_OWED_MS`, as `ChatLens` does.
- `kept-in-view.js` — `KeptInView` shows the place a seek or a find step went to again each time the
  transcript changes size (a diagram drawn late), until the reader's first gesture, another page or
  another mode.
- `InkPlace.describe` gives the page shown as the selection's `address`
  (`sieve://{note}/{page}`), so a command reads that page.

Both modes offer the workspace toolbar a `NotePager` and a `TabletOpener` (Open on device at the
page shown).

`LiveInkLens` + `LiveSurface` is the Live view: a strict mirror of the tablet's note, page and
window, with Open this note.

Both lenses draw through `InkSheet` (`renderers/ink-sheet.js`): one page on a sheet — the SVG,
committed strokes, the pen live, a whiteboard's `PlaneWindow` (`renderers/plane-window.js`). Its
`SheetPolicy` says whether the view follows the tablet. The notebook's sheet is its page renderer's
(`READER`); `LiveSurface` builds its own (`MIRROR`).

The Go side of all of this is `docs/how-ink-works.md`.

### `lens/chat/`

`ChatLens` is mounted over a `ChatContainerProvider` and has one mode, `chat`, drawn by
`ChatThreadSurface`: each exchange as two `ChatMessage`s, the question then the answer, in the
chat's order, newest at the bottom, in a scroller of its own that keeps the newest in view while
the reader is at it. While the reader is scrolled away from the newest, Jump to latest
(`chat-thread__jump`, a 28px bordered button at the thread's foot, sticky) is shown; it carries a
dot, and says "new messages" in its name and tooltip, once something has arrived since they left,
and pressing it returns there, which resumes following. Whether it is shown, and whether something
has arrived, are the surface's own view state (`jumpShown`, `arrivedSince`). The surface keeps the two messages of each exchange id across repaints and
redraws only the exchanges a change names. Before the first message of each calendar day it draws
a day separator (`chat-thread__day`); the label of each separator and the time under each message
come from one `ThreadTime`, and the surface's own clock (`CLOCK_MS`, started on mount and stopped on
unmount) rewrites them without redrawing a message. While any answer is being written
(`ChatMessage.answering`) a second timer, `PENDING_TICK_MS` (one second), tells each such answer
the time (`showElapsed(now)`) so its pending slot counts; it runs only while one is (`ticking`), is
started and stopped as a repaint finds one or none, and stops on unmount. It tells the last exchange's answer it is the
latest. Each message is handed the lens's `LensHost`, and an answer's Stop and Retry, and the
Retry of a failed block of it, run the exchange's or the block's job through its `editor`
(`BlockJob`), as an ai-block's do; no intent for either reaches the lens. The thread's stylesheet
hides the Retry of every answer but the column's last child (`ChatThreadSurface.EARLIER_RETRY`,
over `ChatMessage.RETRY_CLASS`), since a chat runs again only its last exchange. A message's Copy is
written to the clipboard by the lens,
blocks through `BlockClipboard` (`renderers/copy-block.js`), which a note's copy writes through too
(`ClipboardSlice` works out what a selection covers; `BlockClipboard` is what a copied block is).
Its scroll joins the session scroll every tab keeps, through the surface's `feedScroll` /
`applyScroll`: the value is the distance in px UP FROM THE NEWEST message, 0 within the follow
slack, so the host's 0 for a never-seen tab opens a chat at the newest and a reader who left it
there returns to following. It reports `scroll-changed` after every repaint and once scrolling has
been still for `SCROLL_SETTLE_MS`; the workspace persists and restores it as it does a note's.
It claims no key. Its stats carry a readout, `chat · N exchanges`,
which the status bar shows in place of characters and lines, and it reports `doc-projected` when
the count changes. The spacing between messages is the surface's: `--thread-turn-gap` before a
question, `--thread-reply-gap` before its answer. The thread's column is `--thread-measure` /
`--thread-gutter`; `--thread-measure` is the Chat width setting (`--theme-chatMeasure`, else
`100ch`), registered as a length in `editor.css` so it is computed once at `:root`. The Ask panel
does not read it.

It takes part in the Ask panel as every lens does, and knows no panel:

- **Selection.** The surface feeds the selection model the chat (`docUuid`) and one exchange of it
  (`selectionType: 'block'`, `blockId`/`blockIds`/`ref` the exchange): always the last exchange,
  quoting nothing. An empty chat feeds `selectionType: 'none'`. Either way its `target` has an
  empty label: a question in a chat is about nothing it points at, so the chat puts no target
  forward and the Ask panel, which draws the target a lens gives it, draws none. The surface holds no
  quote, and a quote neither changes the selection nor reports a selection change.
- **Quote.** Quote on a message reports `{exchangeId, side, text}`, and the surface raises the
  `quote` intent (`SurfaceIntent.QUOTE`, `lens/abstract-surface.js`) carrying `blockId` (the
  exchange) and `text`, on every press. The workspace answers it with
  `AskPanel.insertQuote(container, blockId, text)`, `container` the uuid of the active tab's
  container, which mints the quote (`QuestionList.quotation`) and hands it to
  `ComposerMount.insert`, which puts it into the draft after the caret's block; the panel leaves
  the context it last rendered as it was. The lens names no panel and the panel no kind.
- **Ask.** It publishes `ask` alone. `askAi({type: 'ask', question})` calls its host editor's
  `AppendExchange(uuid, question)` with the question verbatim: a quote is a block of the question it was put into. An explain
  asks nothing. `questionsAsked()` is each exchange's `question`, in order, which is what the Ask
  panel's Up recalls.
- **Open.** An attachment chip, and a double-click on a reference in either message, raise
  `open-container` with the address it was handed (`uri`) and, for a quote, the text it quotes
  (`seek`); the workspace passes both to `openAddress`. The open-container payload is documented
  once, on `SurfaceIntent` (`lens/abstract-surface.js`).
- **Reveal.** `ChatLens.reveal(leaf, seek)` asks `ChatThreadSurface.reveal`, now and for the thread
  presented next within `REVEAL_OWED_MS`. With a `seek`, the message that holds it
  (`ChatMessage.holds`), the question when both do, has its top put at the top of the thread and is
  marked (`ChatMessage.reveal(true)`, `chat-message--revealed`); when neither does, or there is no
  `seek`, the question is put at the top and nothing is marked. Once the reader was taken to an
  exchange, `applyScroll` leaves the thread where it is.

- **Toolbar.** What acts on the whole chat is in the workspace toolbar, at the end of the strip
  (`ChatLens._toolbarGroups`): what came of the last of it (an `ActionStatus`), then **Name now**,
  which calls the provider's `nameNow()`, and **Rename…**, which puts a `ToolbarField` holding the
  chat's name (`getName()`) with a Rename and a Cancel in their place; Enter or Rename calls
  `rename(name)` (blank hands naming back), Escape or Cancel leaves it. Both verbs are Promises the
  provider rejects with the host's words, which the status says. **New Chat is not offered**: a
  chat made is opened in a tab, which is the workspace's (`Workspace.newChat`), and no provider
  verb reaches the workspace. What acts on one message (Copy, Quote, Retry) stays on the message.
- **Provider verbs.** `ChatContainerProvider` (`contract/chat-container-provider.js`) is
  `getExchanges`, `nameNow` and `rename`. `ChatProviderAdapter`
  implements the last two over the bound services it is constructed with beside the
  DocumentService (`MountBinding` hands it the workspace's `ServiceContext`):
  `workspace.NameNow` and `workspace.Rename`; a chat's new name reaches the model as the workspace's
  `container-updated`, its tab through the session the workspace then reads, and the Chats item on
  that event filtered to chats.

The Ask panel is pinned open for it because its `Mounting` says `pinsAskPanel` (below).

## 5. `renderers/` — block look-and-feel, PM-free

### Renderer classes

- `BlockRenderer` base. Its `readOnly` option is the framework flag each kind honours by dropping
  its own editing/mutating affordances. A renderer is one drawn block: `setTextMarks(feature,
  marks)` draws one feature's complete mark set over what it drew, and draws it again when it
  redraws its body; `showCurrentMark(feature, index, reveal)` shows one as current, and scrolls only
  with `reveal`. Handed a `DrawnBlocks` in its options, it adds itself under its block's id when it
  renders and removes itself in `destroy()`. Its `inkPages` option is the host's `InkPagePort`; a
  renderer drawing child blocks (`QuestionListView`, `BlockRecordView`, `ChatMessage`) hands it on.
  Its `job` is the block's job (`BlockJob`, `block-job.js`): the `LensHost`'s `editor`, the uuid
  of the container it is drawn from (`_container`: its provider's, else its `container` option)
  and its id; null without an editor or a container. `BlockJob.retry()` and `stop()` call
  `RetryBlockJob` and `StopBlockJob` and say a refusal to the log. `canRetry` is a job and a block
  drawn to work on, or one told `runsJob` (an element of an answer, drawn read-only); `canStop` is
  a job and a block drawn to work on; `retry()` runs the job when `canRetry`. The Stop and Retry
  controls are handed the `BlockJob` itself. Its `lensHost` option is the
  `LensHost` (`_lensHost`, the inert one when none was handed), handed on like `inkPages`;
  `DiagramRenderer` redraws a rendered diagram on its redraw signal and keys what it remembers by
  its look version. A kind that draws its own Retry
  says so as data (`static drawsOwnRetry`, true for `WebClipRenderer`, which draws its button
  whenever it `canRetry`).
- The renderer root wears `BlockRenderer.TYPESET_CLASS` (`sieve-typeset`) beside its `rootClass`: the
  document typography scope (`editor.css`). The editor root wears it too; `.tiptap` is the editor
  root alone, so a host drawing blocks outside ProseMirror adds no class to get the typography.
- `drawn-blocks.js`: `DrawnBlocks`, the renderers of the blocks one mounted lens has drawn, by
  block id: `add` records a drawer, `redrawn(id)` tells watchers the held one drew again. A child
  block (a question or answer element) is in it under its own id. It holds no blocks and no marks.
- `RendererStyleRegistry`, `StatusBadge` (its buckets include `stopped`, no failure), `LineGutter`.
- `StopControl` (`stop-control.js`): the Stop button, a square stop icon (`SieveIcons.stop`) named
  "Stop", with `RetryControl`'s button face (`RetryControl.button`); `StopControl.offered(attrs)` is the one rule for when a job can be
  stopped (`DISPATCHED`, not stale). The ai-block draws it in its footer and a chat's answer
  beside its pending slot, each over its `BlockJob`.
- A block's status is read and written as the generated `BlockStatus` constants
  (`generated/bindings/sieve/sieve/domain/models.js`), never a spelled word; staleness
  (`job-status.js`) looks the block's `jobId` up in the jobs snapshot.
- `QuestionListView`: lens-agnostic drawing of a question's body slot — every element a whole
  block, read-only. A host hands it `QuestionList.drawn(question, container)`: the body slot and
  every reference that declares `displayAs` (a quote), in authored order. It draws an answer's
  blocks too (a chat's answer, a popup's), each through a `BlockRecordView`. Only a view drawing a
  chat's ANSWER is told `runsJob`; a question's view (the ai-block's title, a chat's question), a
  transcript's and a popup answer's are not, so their blocks show no Retry.
- `BlockRecordView`: one whole block drawn read-only by its kind's renderer, handed the
  `drawnBlocks`, `inkPages`, `runsJob` and `lensHost` it was given. When the renderer `canRetry`, it places one
  `RetryControl` (`retry-control.js`: "This block failed." / "This block timed out." / "This block
  was stopped." and Retry, `block-retry`) under a block whose status is `ERROR`, `TIMEOUT` or
  `STOPPED` (`RetryControl.unfinished`) and whose kind does not
  `drawsOwnRetry`; it is drawn again from attrs on each change, so the control goes with the
  failure. The document lens places the same control on a failed element of an answer, kind-blind,
  at the NodeView factory, over the element's own `BlockJob` in the document mounted.
- `ReferenceRenderer` draws a reference as its chip, or, when `displayAs` is
  `ReferenceRenderer.DisplayAs.QUOTE`, as a blockquote of its cached quote text
  (`cache[ReferenceRenderer.QUOTE_KEY]`, plain text) whose rule is doubled; where it is from is its
  tooltip. `QuestionList.quotation`
  is the one definition of a quote's shape.
- `ChatMessage` (`chat-message.js`): one message of a chat's thread, either side of an exchange
  (`new ChatMessage(side, container, intents)`, `side` `question` or `answer`). A question is drawn
  in the speaker surface with its attachments as chips; an answer open, its blocks read-only, each
  with its own Copy, and the pending slot (with Stop while its job runs) or what ended it and Retry
  under them, each over the exchange's `BlockJob` and drawn only when it has one. Under the message,
  in one row, its time (`showTime`, shown only while `at` is set: a question's `createdAt`, a
  completed answer's `completedAt`) and its actions, Copy and Quote, shown on hover or focus and
  kept shown by `setLatest`. A question draws its quotes in place among its blocks. Every intent is reported through a callback it is
  handed: `copy`, `quote` (`{exchangeId, side, text}`, the selection inside it or its opening),
  and `open(uri, seek?)` for an attachment chip and any block whose renderer offers an open
  intent: `BlockRecordView` and `QuestionListView` take an optional `open` and forward a renderer's
  `onOpen` target to it as the address and, when the target carries one, its `seek`, naming no
  kind (`ReferenceRenderer`'s target carries a quote's text as `seek`). `holds(quoted)` says whether
  a text is one of the message's quotes: found, a trailing ellipsis left off and whitespace not
  compared, in the message as drawn or in its text with structure markers left out, the same text
  its opening is cut from. `reveal(marked)` puts the message's top at the top of its scroller and,
  marked, starts the stylesheet's one brief mark on its face, which no timer ends. It reads in the theme's UI face and sets no margin
  of its own. `PendingSlot`
  (`pending-slot.js`) marks an answer still being written, and says how long it has been awaited
when its host calls `count(since, now)` (`PendingSlot.elapsed`: "12s" under a minute, then
"1m 05s"); it keeps no timer, and `wait(true)` draws it "waiting…", still and uncounted. A
`ChatMessage` answer draws a queued (PENDING) exchange as waiting and counts a DISPATCHED one from
its `dispatchedAt`, else its `createdAt`; the answer of a `FOLDED` exchange (answered under a later
question's answer, which its `answeredBy` names) is not drawn, so the question's bubble is all of it. Both draw from the `--utterance-*` /
  `--record-*` tokens at `editor.css`'s `:root`.
- `ThreadTime` (`thread-time.js`): how a time reads in a thread, given `now`: `ofMessage` ("a few
  seconds ago", "N minutes ago" up to five, then the time of day), `ofDay` ("Today", "Yesterday",
  else the weekday and date), `dayOf` (the calendar-day key), in the platform's locale. It keeps no
  timer.
- `InkPageRenderer` (`ink-page-renderer.js`): one page, under a header of its `title` and its
  controls. The title, while the page's link answers, is the link's `notebookName` and the page's
  place among the link's `pages` (`PageNames.place`), joined by ` · `, drawn again each time the
  link says they changed (`onNotebookChanged`); otherwise the block's `name`. The controls are the
  renderer's own functions, described once: `control(id)` answers a `PageControl` (label, title,
  offered, pressed, disabled, `act`, and for the mode its choices) for each of
  `InkPageRenderer.Control` — zoom out, the zoom readout, zoom in, Fit, the mode (`ink` /
  `transcript`), Open in notebook, expand, Transcribe and New document. Open in notebook is offered while the page names its
  `origin` and a host hears its open (`onOpen`, as `ReferenceRenderer`'s, handed `{uri, file:
  false}` with the `origin` as `uri`; `BlockRecordView` forwards it to its `open`), and the
  renderer opens nothing itself. Its own header draws the first seven (zoom and Fit while the ink is
  shown and drawn, Open in notebook while offered, expand while `expandable`), redrawn only when what
  they say changed, and its transcript's bar Transcribe and New document; a host that claims the
  header draws them all itself from the same descriptions. `expand()` opens the page as drawn: a copy of
  the sheet's drawing (`InkSheet.pageDrawing`) while its ink is drawn, else its image. The controls
  and the toggle stay live on a read-only page; `setMode` from a host moves the toggle. Until the
  toggle or a host chooses, a page shows its transcript while it has one and its ink otherwise, so
  a page transcribed on screen turns to it; a chosen mode holds through every update. A page not
  given the whole surface keeps its view in its block's `view` attr (`PageView`: the chosen mode,
  a fixed page's scale and scroll or a whiteboard's window, read through `InkPageRenderer.viewOf`),
  opens as it says, and writes it through `_pushAttrs` when a gesture ends (the wheel settling, a
  drag or pinch released, a control pressed, the mode chosen) and it changed. Its `ink` side
  depends on the page's own block and its options, never on its provider. A page naming its
  `origin`, handed the host's `InkPagePort` (`inkPages`), is drawn on the renderer's own `InkSheet`
  through the `InkPageLink` the port gives for that address: the notebook's feed is heard from the
  link's `ready` to `destroy()`, the page is asked for the first time its ink is shown once the link
  is ready, under the id the link names, with the note's header read from the link's `facts`
  (`NotebookFacts`), and `showInk()` draws it again when what it is drawn with changed. A link lost
  before the ink is drawn gives the sheet up for the image; one lost after leaves the ink drawn and
  no longer followed. A page with no `origin`, or no port, shows its `image`, else
  `This page has not been drawn yet.`, and asks for nothing. Who owns plain scrolling is the
  host's (`wholeSurface`): with the whole surface a plain wheel and drag move the page; without it
  only Ctrl or Cmd with the wheel or a drag do, and the sheet is fitted to the block's width and
  capped at `60vh`. Its `transcript` side is a card of a reading measure (`70ch`) centred in the
  side: a heading (`heading`: the page's `name`, a `YYYY-MM-DD` name spelled as a long date in the
  reader's locale by `PageNames.spelled`, else its place among the link's pages while the link
  answers), which is no block of the transcript, then a bar saying what state its transcription is
  in (`InkPageRenderer.status`) and what a New document came to, hidden while it says nothing, then
  the `transcript` elements drawn through `QuestionListView`. A page's `tags` are not drawn: the panel's
  Meta tab lists them. In any host, while its body is at least `SIDE_BY_SIDE_PX` across
  (measured by a `ResizeObserver`), a page in `transcript` shows its ink beside it (`sideBySide`,
  `inkShown`) unless the reader chose the transcript alone (`show`, one of `SHOW`; `inkBeside`,
  remembered in the block's `view` as `beside: false`); its `MODE` control lists the three
  choices, which the block's header draws as its segmented toggle; the ink half takes the gestures and the zoom controls, Fit fitting the ink to that
  half. A page drawn from a container other than its notebook is a copy, and takes its link as
  its source once the link is ready: its `transcript`, `transcript_key`, `tags`, `name`, `image` and
  `drawing` (what the copy caches) and its `status` and `error` (the notebook's job, never kept in a
  copy) are the link's `attrs`, taken again each time the link says they changed, and everything
  reading them (the mode, `copyText()`, expand's title and image, the find reveal, the row's words)
  reads those; Transcribe runs the page's job in the notebook the link names (`BlockJob` over the
  link's `notebook` and `pageId`), offered while the page is not read-only and the link's
  `canTranscribe`. Each time it takes the source and its block's cached attrs differ
  (the transcript by `transcript_key`, or the block holding a transcript the source does not), or the
  block holds a `status` other than `COMPLETE` or an `error`, it writes the source's five cached attrs
  to its block in one `_pushAttrs`, with `status` and `error` cleared when the block held either; it
  takes the source, writes, and then draws from the source, so the echo of its write matches what
  is drawn and the transcript side, which redraws only when what it draws changed, is not drawn
  again. A read-only page and one with no provider write nothing. A link lost after it was ready
  leaves what it last said, with no Transcribe. A page in its own notebook (the link's `notebook` is
  the container it is drawn from), with no ready link, or with a link lost before it was ready,
  reads its block and asks its provider. Each transcript block is in the lens's `DrawnBlocks` under its own id through a stand-in
  that tells the page of its marks: a find match revealed in the transcript of a page showing its
  ink shows the transcript, and its ink is back once the reader moves on. `copyText()` is
  `AiBlockRenderer.answerMarkdown` of the transcript, the one client reading of elements as
  markdown, which reads an `ink-page` element as its transcript. It assumes nothing of where the page
  is held.
- `header-bar.js`: `HeaderBar` and its providers, `HeaderBar.button` (a header button acting on
  mousedown without taking focus, drawn pressed or disabled), `expandButton`, and
  `segmentedToggle`, the one header toggle between a block's modes (the diagram's Edit / Render,
  the page's Page / Transcript), acting on mousedown without taking focus; its look is
  `input.css`'s `.sieve-block__toggle`.
- One concrete renderer per kind, prose included (`prose-renderer.js`), with a sibling
  `*.styles.js` where the kind keeps its CSS apart; the page keeps its in its renderer's
  `static styles`, and prose has none.
- `block-renderers.js`: the manifest that imports all eleven so the registry answers for every kind.

### The block vocabulary

`block-kinds.js`; `question-list.js` (the composer that mints a question's elements + the fold
that classifies them); `action-label.js`; `address-status.js`.

### Shared utilities

- `html-escape.js`, `job-status.js`, `sanctioned-markdown.js`, `highlighting.js`.
- `sanctioned-markdown.js` runs `html: false` and must read everything the note's editor writes, since a
  question is the composer's markdown drawn by it. Its `EditorHtmlRule` admits live exactly the raw HTML
  the editor writes — whole lines of `table`/`tr`/`td`/`th` tags with numeric `colspan`/`rowspan`
  (`TableMarkdown`), a bare `<br>`, and a bare `<u>…</u>` pair within one inline run — and escapes every
  other tag. Its `TaskListRule` draws a bullet list whose every item opens with `[ ]`/`[x]` in the
  editor's task-list markup (`ul[data-type="taskList"]`, `li[data-type="taskItem"][data-checked]`, a
  `label` with a disabled checkbox, a `div` of content), so `.sieve-typeset` styles it and the editor
  parses it as a task list; a mixed list stays bullets. `note-find.test.js` walks every node and mark of
  the shipping schema, writes it and draws it here: a node the editor gains without a case fails it.
- `quote-anchor.js`: PM-free quote+occurrence text resolution — the marks anchor that
  `TextMarkDecorations` (the base under the spell decorations) resolves every pushed mark through,
  against top-level blocks, and that `TextHighlights` resolves find's marks through.
- `text-highlights.js`: `TextHighlights`, how a renderer paints marks: resolved through
  `QuoteAnchor` in one element (or several, read in turn), with a newline between block-level
  children, and drawn with the CSS Custom Highlight API (`::highlight(sieve-find)`, `::highlight(sieve-find-current)`).
  ProseMirror draws no find match: in a note, a prose block ProseMirror draws natively is drawn
  by `native-prose-marks.js`, its stand-in in `DrawnBlocks`, which the WYSIWYG surface registers
  only while find holds marks and then redraws only for the top-level blocks a change touched. A revealed current mark has its own
  rectangle centred vertically, through `VerticalScroll`.
- `vertical-scroll.js`: `VerticalScroll`, bringing an element or a rectangle into view by
  writing only the nearest vertical scroller's position, never the horizontal one.
- `mod-key.js`: `ModKey`, the platform's command modifier (Command on a Mac, Control elsewhere):
  whether an event holds it (`held`) and its name in a key hint (`label`).
- `vendor-libs.js`: the bundled non-PM lib seam.

### Ink

- `page-names.js` = `PageNames`: what a Digital Note's page is called — its name, a date name
  relative to today, its place in its run of equal names — and `PageNames.dateOf`, the one strict
  `YYYY-MM-DD` reading of a name.
- `page-heading.js` = `PageHeading`: the date printed on a diary page (contract §6).
  `textOf(noteProperties, name)` is the text, `at(template, text)` its place and size in page
  units, `of(page)` both from an export page.
- `ink-renderer.js` = `InkRenderer`: the Digital Note page → deterministic SVG per
  `docs/ink-contract.md`. A page's heading is drawn as the last child of its `ruling` group
  (`renderRuling(template, window, heading)`), so every view that draws the ruling draws it.
  perfect-freehand is read through the vendor seam. Pinned by the four fixtures' committed `.svg`
  snapshots under `docs/design/specs/assets/`.
- `syncing-panel.js` = `SyncingPanel`: what a view shows for a note with no published log.
- `ink-sheet.js` = `InkSheet`: one page drawn on a sheet in a scrolling surround, through an ink
  `InkPageSource` (a provider, or a page's link), taking the feed's strokes and live records; `plane-window.js` =
  `PlaneWindow`, the window a whiteboard is seen through.
- `notebook-facts.js` = `NotebookFacts`: a notebook's facts read from its `.meta`.

### Code formatting

Formatting computes a string and never writes.

- `formatter.js`: the `Formatter` typedef (`format` / `supports` / `supportedLanguages`).
- `prettier-formatter.js` = `PrettierFormatter`: the per-language option table, lazy `import()` of
  `vendor/prettier.js`.
- `code-formatting-service.js` = `CodeFormattingService`: canonicalises the language and asks its
  ordered formatters; first wins. This is the seam a gofmt- or LLM-backed formatter joins on.

It is constructed in `Workspace` and handed to lenses through `AbstractEditor` options. The WRITE
is `lens/document-editor/surfaces/code-format-action.js` (`CodeFormatAction`): the Format menu
item both code menus offer, and its tracked `replaceWith` over the node's own range.

### Toolbar widgets

`toolbar-button.js` is the widget family a lens and the host both import: `ToolbarButton`,
`ToolbarLabel`, `ToolbarSelect`, `ToolbarField` (a line of text the reader types; Enter commits,
Escape cancels, and it takes the keyboard when first drawn), `ToolbarSeparator`, `ButtonGroup`.
`action-status.js` is `ActionStatus`, what came of a lens's last action, said briefly; the ink
lenses and the chat lens draw it in the toolbar.

### The context menu

- `ContextMenu` (`renderers/context-menu.js`): the app's one context menu. A right-click raises
  `sieve:contextmenu` with `{x, y, context}`; the builder registered for `context.type` answers a
  `MenuOffer` (`items`, and `more`, a promise of entries appended below a divider while the same menu
  is open), and the menu places it, its one level of flyout, and its dismissal. The `sieveBlock`
  context carries its own `items` and `more`. The `Workspace` builds it and registers the editor's
  menu and its own (`WorkspaceMenus`).

## 6. `shell/` — the composition root and host chrome

`shell/` is the composition root and the only package that constructs lenses.

- `Workspace` / `Tab` / `MountBinding`. `Workspace` builds the one `InkConnections` and hands it as
  `inkPages` to each lens it mounts for a tab, whose surface hands it every renderer it builds (the
  WYSIWYG surface through the pane's render options); the Ask panel's composer and the command popup
  are not given it, and a page drawn there shows its image; it `adopt`s each mount's provider, `drop`s it before
  the mount closes, and tells it of a deleted container. It builds the one `WorkspaceLensHost`
  (`shell/workspace-lens-host.js`) over the bound `Desktop` and `Editor` and hands it as `lensHost`
  to each lens it mounts and to the Ask panel's composer, which hands its drafts the same host with
  no `editor`; the command popup draws with none. Its `tabs.open` is `openAddress`, which
  hands the address to the bound desktop's `Open`: Go decides what it names and opens it (a web
  page in the browser, an asset's file with the system's handler, else the container's tab, whose
  leaf the answer names), and when it answers a tab the workspace reads the session, shows the
  tab it makes active, and its lens reveals the leaf. A lens's `open-container` intent names a uuid only. `desktop` is the bound
  `Desktop`: `PickFile` is Go's native chooser, which reads the chosen file as a paste's content
  entry under the person's attachment ceiling; the note lens tells a refusal in an alert.
  `ask.open` opens the Ask panel and `help.show` the shortcuts dialog the menu shows
  (`MenuCommands.showDialog`). The look's redraw signal fires when the `settings` topic goes
  stale (the theme is a setting).
- **The session is Go's.** The `Workspace` holds the last session Go gave it (`session`, an
  `editor.PageSession`: the tabs, each with its kind, name, filed status, intent, mode, presenting,
  scroll and last viewed, the active tab, the panels and their sizes) and replaces it whole with
  each one it is given: a session verb's answer (`OpenTab`, `Activate`, `CloseTabs`, `MoveTab`,
  `SetPresenting`, `SetScroll`, the panels'), `detail.session` of a `sieve:session-updated`, or the
  bound `Session` it reads at boot and when a container the session holds is renamed or moved. Its
  session calls are made one at a time, each after the one before has settled. Taking a session,
  it paints the strip (`TabStrip`) and the layout's panel flags (`SessionLayout`), hands the Ask
  panel its pin (`AskPanel.showPinned`), mounts the lens of the session's active tab when that is not
  the tab shown, and lets go of every tab the session no longer holds. It states shown
  (`Activate`) only the tab still active when the call's turn comes, and loads a lens's content
  only after that; until the page has stated what it shows, Go tells it no block marks. A `Tab`
  (`shell/tab.js`) is what the page holds for a tab whose lens it mounted: its mount, its editor
  and the reader's view the editor last left; mode, presenting and which tab is active are the
  session's.
- `TabStrip` (`shell/tab-strip.js`): paints the tab strip into `#htmx-tabbar` from a session, each
  tab's `data-tab-*` and `data-ctx-*` for its readers (the overflow and drag in `ui/tabbar.js`, the
  context menu, the jobs spinner), and its edited marks from `SaveStates`; it dispatches
  `sieve:tabs-painted` when what it paints changed, which `ui/tabbar.js` seats the active tab on.
  A press on a tab opens it, on its close button closes it, and the new-tab button makes a note,
  each a `Workspace` verb, by delegation on the host.
- `SessionLayout` (`shell/session-layout.js`): paints `#session-layout`, the element the stylesheets
  key the panels on: `data-sidebar`, `data-meta`, `data-toolbar`, `data-line-numbers` and
  `data-askpanel` from the session's `panels`, and `data-tier` from `PageSettings.smart`, read again
  on `sieve:invalidate-settings` and `sieve:invalidate-library`. `index.html` renders its first paint.
- `LibraryChip` (`shell/library-chip.js`): paints `#library-chip` into `.status-bar__lib` from the
  bound `Library.LibraryName`, read again on `sieve:invalidate-library`; `LibraryActions` answers
  its click.
- `HelpDialog` (`shell/help-dialog.js`): draws the Quick Reference and the Open Source Licenses into
  `#help-dialog` from the bound `Desktop.About` (version and credits); the Help menu
  (`MenuCommands`) and the lens host's `help` open it, with no fetch.
- `QuickSwitcher` (`shell/quick-switcher.js`): draws the quick switcher modal into
  `#quickswitcher-dialog` from the bound `Workspace.Search` (`SearchQuickSwitcher`), debouncing
  keystrokes (50 ms), ignoring late answers, and letting Enter skip the pause and wait for the
  typed query's answer before opening its first row.
- `SettingsDialog` (`shell/settings-dialog.js`): draws every tab of `#settings-dialog` from the bound
  `Settings.Settings` read and saves it with the one `Settings.SaveSettings` call when its form is submitted
  (Save Changes, or Enter in a field), closing on success
  and staying open with the reason on a refusal; the Notebooks tab reads `Notebooks.SyncStatus` (data and typed codes, which it words) and its
  switch and New key call `Notebooks.SetSyncEnabled` and `Notebooks.NewKey` at once. The Settings menu
  item (`MenuCommands`) and the sidebar's gear open it as the workspace's `settings`.
- `LensTable` (`shell/lens-table.js`): which lens and provider a container gets, keyed by the kind
  the session states for its tab, never read off a uuid. A `Mounting` with `pinsAskPanel` pins
  the Ask panel open, not dismissible, while its tab is active.
- `AskPanel` (`shell/ask-panel.js`): the workspace's ONE Ask panel, constructed once over
  `#ask-panel`. It reaches the active lens only through its selection context (the target chip and
  a command's context), its capabilities, and `askAi` on `Workspace.activeAskableLens()` (the
  active lens when it publishes `ask`); Explain goes to `activeBlockEditor()`. It has one
  presentation and two pins: the user's (`#session-layout[data-askpanel]`, the persisted View-menu
  toggle) and `pinFor(uuid)`, which `Workspace` sets on every active-tab change from the tab's
  `Mounting` (null releases it). Either pin marks the panel `is-pinned`, the one class the pinned
  rule in `shell.css` styles beside the user's pin; no rule styles a panel by what it is pinned
  for, so it keeps its handle, the user's height and its width. Pinned for a container it is open,
  focused then and after a send, and neither a close, a send nor Escape hides it or writes the
  user's pin; released, it is pinned if the user pins it, else open or closed as it was before.
  The uuid is also the draft's place, handed to its `ComposerMount` (`setPlace`): each place keeps
  its own draft, in memory, and otherwise the panel writes in the place `''`, the workspace's. What
  Up recalls the panel hands the mount as a source (`recallFrom`): `questionsAsked()` of
  `activeAskableLens()`, read at the key, so the panel keeps nothing of what it sent. Nothing tests a kind. `dropDraft(uuid)`, which the `Workspace` calls when it lets
  go of a tab (a closed tab, a deleted container), forgets a place.
- `ComposerMount` (`shell/composer-mount.js`): the host's arrangement for a draft: the in-memory
  container, the `ComposerEditor` presenting it, the harvest. A place's drafts are `DraftPlace`s,
  private to the module, each holding a draft and where a recall stands in it. It is the
  composer's `recall` host: in an empty draft a bare Up presents the last question its source
  answers in a fresh container and lens (`blocksOf`, the walk's inverse, writes a question's
  elements as draft blocks, a reference, a smart-image and a page as the blocks they are, and leaves
  out a kind a draft cannot hold), Up again the one before,
  Down forward and past the newest an empty draft; emptiness and an edit are read from the
  container, not the surface.
- `CommandService` (`shell/command-service.js`): slash-command dispatch and cancellation through
  the bound workspace's `RunCommand` and `CancelCommand`. Go names each run: the call answers the
  first step (PENDING, carrying the run's id; a refusal rejects it), and each later step
  arrives as the `editor:command-result` event (heard through `DesktopBridge.on`) under that id. A
  step heard before the call answers is kept, the latest per run, and supersedes the answer. A
  `DispatchHandle` cancelled before the answer cancels the run by its id once the answer names it.
- `MentionService`: the `@` picker's typeahead and address lookup, through the bound workspace's
  `Mentions` and `Resolve`. It sends no limit: Go answers every durable thing whose name holds the
  query, ranked, and the popover's list scrolls. `resolve` answers Go's `OpenTarget`, or null when
  the address names nothing.
- `DraftPaste`: the bound editor's `DraftPaste`. A paste the draft's container cannot place (an image, or a clipboard the page cannot read) is built by Go into blocks, any bytes kept as assets of the container being asked; `AskPanel` places them in the draft at the caret through `ComposerMount.insert`.
- `InvalidationService` hears, through `DesktopBridge`, what the app tells every view and
  re-dispatches each as a DOM event on `document`, passing the event's data through as it came: a
  topic (`workspace:invalidate`) as `sieve:invalidate-{topic}`, and each app event of its one table
  `REPUBLISHED` (`jobs:changed`, `container:deleted`, `container:updated`, `session:updated`,
  `document:save-state`) as `sieve:{its name, ':' as '-'}` (`InvalidationService.domName`) with the
  event's data as the detail (for a container update `uuid`, `kind`, the container's `name` and
  `meta`, `change` and `created`), which an `hx-trigger` filters on
  (`[detail.kind=='chat']`). The DOM events are for markup (`hx-trigger`) and the page's inline
  scripts; a module hears an app event through `ServiceContext.events` (`DesktopBridge.on`) by
  its generated name. A new event a view hears is its generated
  name in that table and the view's listener. `SaveStates` hears `document:save-state` and holds the
  `dirty` each last said (only a document is ever dirty), and forgets a container `container:deleted`
  names; the status bar, the panel's dot and the tab strip's edited marks paint from it, and a tab
  whose lens holds an edit it handed over is edited until then (`SaveStates.edited`). When it
  changes for a container, `Workspace` tells that tab (`SieveTab.saveStateHeard`), whose lens lets
  the held edit go. `ContainerPanel`
  (`container-panel.js`) paints the panel beside the editor, `#meta-panel`, whole from the bound
  `Editor.ContainerPanel`: it holds which of its tabs is open and every word it shows, and Go
  answers the data. Of a notebook's page tags it shows those of the page the active tab's lens is
  at, by its selection's `address`. Once the page's views listen (`Workspace.bootEvents`, called last at
  boot) `SaveStates` forgets every container and the `resync` declares each topic stale, publishes a session update of every part and
  `InvalidationService.CONTAINERS_RESYNC` (`sieve:containers-resync`) for a view that refetches on
  container events and no topic, then calls the bound `Desktop.Listening`, which has the app tell
  the job snapshot and every edited container again. Topic, `SessionPart` and `ContainerChange` are
  the generated bindings' enums, re-exported by `ServiceContext`. `Workspace` takes each session
  `session:updated` carries that is newer than its own, and reads the session itself only at boot:
  a tab's name, mode, presenting and scroll are the session's `PageTab`, which Go tells again when
  a write changes them. It hands a `container:updated` to the model mounted
  for its uuid (`ContainerModel.applyContainerUpdate`) and lets go of a tab whose container
  `container:deleted` names. A `content` update for a mount whose last load's traits say
  `reloadOnContentChange` (a notebook, a node) has the mount load again, into its model as a load;
  it is decided by those traits, never by kind, and no other update touches the editor. A version
  restore (`Workspace.restore`, from the restore dialog of `ItemDialogs`) is
  the bound `Restore`, its answer loaded into the model and the lens showing it repainted from it (`AbstractEditor.reload` handed that load). Which view refetches on what: `docs/how-the-sidebar-works.md`.
- `ServiceContext` (`shell/service-context.js`): the page's one way to the Go services hosting it,
  and the only code that imports the Wails runtime's calls and events: the runtime
  (`/wails/runtime.js`, imported as `@wailsio/runtime` through `index.html`'s import map) and the
  generated service modules, as its own static imports, so they load with the page. The generated
  models and events, which any package may import, load the runtime's model helpers too. Each bound Go service is a member, and **the member is
  the generated binding module itself**, unwrapped: `editor` (`bound.Editor`: an open
  container's content by its uuid: loading it and every edit of it, its features, its jobs),
  `workspace` (`bound.Workspace`: the workspace by container uuid or kind: making, renaming,
  deleting and naming a container, the session and its tabs, the commands, mentions and addresses, the
  spelling dictionary, the page's settings, the panels and their sizes), `library`
  (`bound.Library`: `OpenLibrary`, `CreateLibrary`, and moving a note between folders),
  `notebooks` (`bound.Notebooks`: the live note, a page's ink, opening one on its tablet, syncing
  one again, a diary's today) and `desktop` (`bound.Desktop`: the system browser and clipboard,
  the directory chooser, Show in Files, an asset's open, reveal and export, the closing handshake,
  `Listening`). A call site speaks the Go method's own name and is checked against the generated
  JSDoc, so a method added to a page interface needs no JS beside its caller. What these offer is
  the page's half of the allow-list whose Go half is `bound.Services`. Its last member, `events`,
  is a `DesktopBridge`. Its constructor takes an object of the same shape (the five bindings and
  `events`' runtime), which is how a test builds one; `withEditor(editor)` is the same context
  with another editor (the workspace's ordered one); `test/helpers/service-rig.js`
  `fakeServices()` is a whole fake of it.
- `OrderedEditor` (`shell/ordered-editor.js`): the bound editor as the page calls it. Built once by
  the `Workspace` over the context's editor, it asks Go which verbs are ordered (the bound
  `Ordered`, which reads Go's `editor.OrderedVerbs` interface) and answers `editor`, a `Proxy` over
  the bound editor: a call of an ordered verb is queued on the `CallChain` (`shell/call-chain.js`)
  of the container its first argument names, one at a time per container in the order made (a
  rejected call holds up nothing behind it); any other verb goes at once; a call made before Go
  has answered waits for the answer. No verb is named on the page. `across(uuids, call)` queues one
  call behind every call made before on each of several containers, handing it the bound editor
  unqueued (a tab's close; a mode switch's two verbs as one turn). The workspace's context, every
  provider's services and the lens host's `editor` are over it, so a new ordered or immediate verb
  costs the page nothing but its caller. It keeps the models: once a call answers, and before its
  caller goes on, an answer carrying `changes` (Go's `editor.Changed`, which `Pasted` and
  `TextReplaced` embed) is applied to the model of the container the call's first argument names,
  an answer that is a `Content` reloads that model, and any other answer changes nothing; a failed
  call applies nothing, and a container with no model open applies nothing.
- The page's entry (`shell/main.js`, the module `index.html` loads) builds the `ServiceContext`,
  then the `Workspace` over it, exposes it as `window.sieveWorkspace` and boots it (chrome, with
  the tab strip, editor lifecycle, then its events: `bootEvents`, after which the app's events
  reach the views and the workspace reads the session and shows its active tab), all before
  `DOMContentLoaded`. `Workspace` builds the model feed, then the `OrderedEditor` over it, and
  passes the context over it (`withEditor`) to what needs it: `MountBinding` hands it to each
  provider beside the DocumentService. A page the desktop app does not host cannot load the runtime, so the entry
  fails to load and the page has no workspace. `shell/workspace.js` has no side effects, so a
  test imports it and builds a `Workspace` over a fake context.
- `ContainerActions` (`shell/container-actions.js`): does what a clicked element declares, so a
  fragment Go rendered carries data and no script. `data-action="name-now"` with `data-uuid` calls
  the bound workspace's `NameNow` and shows what came of it in the `[data-action-status]` beside it,
  or the status bar when there is none; `rename`, `create-folder`, `restore` and `delete-asset` open
  their dialog (`ItemDialogs`) on what the element's data names. It listens on `document` by
  delegation, in the capture phase so a context-menu item, which stops its click, still acts.
- `ItemDialogs` (`shell/item-dialogs.js`): what the page asks before it renames, deletes, makes or
  restores, drawn into `#item-dialog`: a note, folder, notebook or chat renamed or deleted, a folder
  made, a version restored (`Workspace.restore`), an asset deleted. It makes the bound calls
  (`Workspace.Rename`/`Delete`, `Library`'s folder verbs, `Editor.DeleteAsset`) and repaints
  nothing: a view hears what changed. What a delete takes with it it reads from Go first
  (`Library.FolderContents`, `Notebooks.Deletion`); a read that fails says why and offers no
  Delete. Go refuses with a code, a `domain.Refusal`, and `RefusalWords`
  (`shell/refusal-words.js`) holds the words of each. A refusal is said in the status bar, and an asset's in its dialog, which stays open.
  `WorkspaceMenus` and `ContainerActions` open it.
- `DesktopBridge` (`shell/desktop-bridge.js`): `ServiceContext.events`, what the desktop app tells
  the page. `on(name, handler)` hears one event, named by the generated `events` module
  (`AppClosing`, `AppFilesDropped`, `MenuCommand`, …), and hands the handler the event's data,
  typed by that module's generated model; it returns the unsubscribe.
- `MenuCommands` (`shell/menu-commands.js`): maps each `MenuVerb` to a `Workspace` verb, a
  `LibraryActions` action or a dialog shown. `shell/main.js` builds it.
- `LibraryActions` (`shell/library-actions.js`): opens or makes a library, as a menu command asks
  or an element declares (`data-action="open-library"`, `"create-library"`, a form
  `"create-library-at"` with a `path`), after the running AI jobs end and the `Workspace` has
  stopped (`SieveWorkspace.stop`: its save landed, then every editor and mount, the focus dwell,
  the scroll save, the ink it follows, the page drawings and the queued session calls quiet), so
  the bound call that opens the library is the last the page makes. Once it answers the page
  reloads whole: over the library opened, or, after saying the refusal, over the library still
  open. `shell/main.js` builds it.
- `JobsStatus` (`shell/jobs-status.js`): the AI jobs running and queued, from each `jobs:changed`
  snapshot it hears through `ServiceContext.events`: it draws the status bar's jobs slot and spins the tab of a document a job works on, and
  `running` counts them. The `Workspace` builds it (`Workspace.jobs`).
- `RunningJobs` (`shell/running-jobs.js`): waits for a `JobsStatus`'s `running` to reach 0, showing
  `#pending-close-overlay` while it does; the library switch and the window's close wait on it.
- `FocusDwell` (`shell/focus-dwell.js`): counts the user's dwell on the active tab's container through
  the bound `editor.Focus`, while the user is active. The `Workspace` arms it on every active-tab change.
- `WorkspaceMenus` (`shell/workspace-menus.js`): what a right-click on a tab or a sidebar item offers
  (note, folder, notebook, the Live view, Chats, a chat), each action a bound call or a
  `Workspace` verb; the rename and delete dialogs are `ItemDialogs`'. It registers on the
  workspace's `ContextMenu`, and hears the right-click on every `[data-ctx-id]`.
- `SidebarView` (`shell/sidebar-view.js`): draws the sidebar into `#htmx-sidebar`, the library's tree
  with its four items or the Library search, from the bound lists, and reads each section again on
  the events that change it (`docs/how-the-sidebar-works.md`).

### The workspace toolbar

`WorkspaceToolbar` (`shell/workspace-toolbar.js`) is constructed by `Workspace` over
`#editor-toolbar`. It draws the ACTIVE lens's `toolbarContents()`, asks again on the lens's
`toolbar-changed` event, and refreshes on every other event of its raw stream. It names no lens.

A lens answers with `AbstractEditor.toolbarContents()` = its surface's groups, then
`_toolbarGroups()`, which places the ONE `modeToggle()` (face per mode from `_modeToggleFace`).

## 7. Generated code

Every word the page and Go share is a generated bindings enum: a `Topic`, a `ContainerChange`, a
`SessionPart`, a `MenuVerb`, a `ChangeKind`, a `Feature`, an `AbilityWord`, a `ContainerKind`, an
`EditorMode`, a `Panel`, a `UserIntent`, a block op's `OpType`, a block `Action`, a
`PasteOutcome`, a mark's `TextGrain`, an ink event's `InkChange`, a tablet's `OpenOutcome`, a
command `Word` and its `Status`, and the `AssetRoute` prefix. JS speaks them only through the
generated models, never a string literal. Every type of Go's the page holds is the generated model
too, on both sides of the wall: a contract typedef that names one (`ContentEntry`, `SieveTextMark`,
`InkFeedEvent`, `InkOpeningResult`, …) is the generated type under the contract's name, and a
feed, an answer or a target is handed on as Go gave it.
What the page reads once at boot of the settings and the commands is the bound `PageSettings`;
`Workspace.bootSettings` hands each value to its owner (`CommandService.setCommands`,
`DocumentService.spelling.enabled`).

`frontend/src/static/generated/bindings/` is generated by `wails3 generate bindings` from the Go
services `main` binds, through `go generate .` (`docs/how-to-build-and-release.md` §2), one folder
per Go package with one `index.js` each: `sieve/` holds the `App` methods, `sieve/sieve/bound/` the
bound services (one module per service), `sieve/sieve/domain/` the domain types they return, and
`events/` the app's typed events. The generated *service* modules (`sieve/sieve/bound/`) and the
Wails runtime are imported by `ServiceContext` alone; a call site reaches a bound method through
the context's member, by the Go method's own name. The generated *models* — data and enums, which
call nothing — and the `events` names are imported where they are used, by any package.
