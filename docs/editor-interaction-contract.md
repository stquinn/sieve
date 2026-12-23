# Editor Interaction Contract

**Normative.** Any interaction change MUST update this document in the same
change. Each cell is a testable behaviour; ✅-mark cells during a manual
regression pass. Source spec:
`docs/design/archive/specs/2026-07-04-editor-interaction-contract-design.md`.

## Key matrix

"consume ∅" = event consumed, nothing happens, focus stays in the editor.
"native" = TipTap/ProseMirror default; Sieve does not interject.

| Context | Tab | Shift+Tab | Enter | Shift+Enter | Mod+Enter | ArrowDown at end | ArrowUp at start | Home | Copy (partial range) | Cut (partial range) |
|---|---|---|---|---|---|---|---|---|---|---|
| Plain paragraph | consume ∅ | consume ∅ | native (split para) | native (soft break) | native | native | native | native | selected characters | selected characters |
| List item | native (indent) | native (outdent) | native | native (soft break) | native | native | native | native | selected characters | selected characters |
| Table cell | native (next cell; last cell appends row — adopted TipTap default) | native (prev cell; consume ∅ in first cell) | native | native (soft break) | native | native | native | native | selected characters | selected characters |
| Code block (sieve `code` AND native `codeBlock` — one policy for both) | indent 2 (multi-line: indent each selected line) | de-indent ≤2 per line | between an empty pair: expand to a block (see Pair characters); else newline + auto-indent (copy previous line's leading whitespace) | **escape: insert ¶ after block** | native (core exitCode — same effect as escape; undocumented alias) | exit to next block, content unchanged | exit to previous block | 1st press: first non-ws char; 2nd: column 0 | **selected characters** (text views only, no `sieve/*` view) | selected characters; removes them |
| Diagram (edit) | indent 2 (as code) | de-indent ≤2 (as code) | as code (pair expansion, else newline + auto-indent) | **escape: insert ¶ after block** | **toggle to render mode** (cursor position preserved) | exit to next block | exit to previous block | as code | **selected characters** (text views only, no `sieve/*` view) | selected characters; removes them |
| Diagram (render) | consume ∅ | consume ∅ | insert ¶ after (block is a caret stop) | **escape: insert ¶ after block** | **toggle to edit mode** (block selected OR render body focused — one function, two entry points) | pass to next block | pass to previous block | n/a | whole block | whole block; removes the block |
| Log block | consume ∅ | consume ∅ | consume ∅ (read-only text) | **escape: insert ¶ after block** | **toggle raw↔explore** | exit to next block | exit to previous block | native | **selected characters** (text views only, no `sieve/*` view) | selected characters; **document UNCHANGED** (read-only text) |
| ai-block | consume ∅ | consume ∅ | insert ¶ after (caret stop) | **escape: insert ¶ after block** | native ∅ | pass | pass | n/a | selected characters, per covered ELEMENT — it is a container (see Copy and cut matrix) | selected characters; removes them |
| web-clip | consume ∅ | consume ∅ | insert ¶ after (caret stop) | **escape: insert ¶ after block** | native ∅ | pass | pass | n/a | selected characters | selected characters; removes them |
| smart-image | consume ∅ | consume ∅ | insert ¶ after (caret stop) | **escape: insert ¶ after block** | native ∅ | pass | pass | n/a | whole block (the bitmap is the context menu's **Copy Image**) | whole block; removes the block |
| ink-page (a page in a document) | consume ∅ | consume ∅ | insert ¶ after (caret stop) | **escape: insert ¶ after block** | **toggle Page ↔ Transcript** (block selected; remembered in its `view`) | pass | pass | n/a | whole block (its text view is its transcript as markdown; the context menu's **Copy transcript** copies that alone) | whole block; removes the block |
| attachment | consume ∅ | consume ∅ | insert ¶ after (caret stop) | **escape: insert ¶ after block** | native ∅ | pass | pass | n/a | whole block | whole block; removes the block |

**THE WHOLE MATRIX IS OVERRIDDEN WHILE A TRIGGER PICKER IS OPEN (#38).** ↑, ↓,
Tab, Enter and Escape belong to the picker in every context above, in the
editor exactly as in the composer — see *Trigger picker* below for the rule and
for why the mechanism is precedence rather than a policy flag.

**Two chords, one meaning each (decided 2026-07-04):**

- **Shift+Enter = the universal block escape** — inside ANY sieve block (or
  with one selected), insert a new paragraph after the block and move the
  caret there. Free of clashes: HardBreak (the native Shift+Enter soft break)
  cannot exist inside `text*` blocks, and prose keeps it natively. Precedent:
  Jupyter's "Shift+Enter leaves the cell downward".
- **Mod+Enter = mode toggle**, a policy mechanism, not a special case: any
  kind with two view modes declares `modEnterTogglesMode: true` and provides
  an `onModEnter` hook. Current users: diagram (edit↔render, preserving the
  long-standing Ctrl+Enter habit), log (raw↔explore), a page (Page↔Transcript).
- **Mod+A = select the caret's SCOPE, escalating** (decided 2026-10-08, #171,
  #153) — not a jump straight to the document. The rungs:

  | Caret in | 1st press | 2nd press | 3rd press |
  |---|---|---|---|
  | A sieve block, or a native `codeBlock` | the block's text | the document | — |
  | A sieve block that hosts blocks (an answer) | every element of it, the first and last whatever their kind | the document | — |
  | A table cell | the cell's text | the whole table | the document |
  | Prose | the document | — | — |

  The ladder is **stateless**: which rung comes next is derived from whether the
  live selection already covers the current one, so a click between two presses
  cannot desync it. Its top rung is NOT Sieve's — once the caret's scope is
  covered the verb declines, and ProseMirror's own `baseKeymap` Mod-a →
  `selectAll` serves the document. Prose is therefore untouched by construction,
  and the key is never dead.

  It is wired **pre-core**, from `editorProps.handleKeyDown`, for the mirror of
  Enter's reason: `baseKeymap` binds Mod-a at priority 100 and the policy plugin
  is the priority-50 backstop, so a handler there would never see the event.

  The whole-table rung is ASKED for as a `NodeSelection` on the table;
  prosemirror-tables normalises that into a cell selection over every cell
  (`allowTableNodeSelection: false`, its default), and that normalised selection
  is what the user gets — which is also why **Backspace on it deletes the
  table**, the case recorded under *Table selection*.

  The chord is the **platform's Mod and nothing else** — Cmd on macOS, Ctrl
  elsewhere, never either. On macOS Ctrl+A is `macBaseKeymap`'s
  `selectTextblockStart`, and a pre-core handler accepting both would take that
  emacs line-start key away. The physical `KeyA` is honoured only where
  `event.key` is not an ASCII character, as prosemirror-keymap does it: on AZERTY
  that key types `q`.

  The answer rung is a `content` selection — from the start of the container's
  content to its end — because no text selection can begin before an atom at the
  content's start or end after one at its end, and a copy of it would leave such
  an element out. Its DOM range is placed on the first and last editable text in
  the container's content, as the next paragraph describes for the other two.

  The DOM range of the document rung and of the table rung is placed by
  `BlockChrome`, not left where ProseMirror puts it. ProseMirror sets an
  `AllSelection` on the editor element's own child boundaries, between the
  gutter's `contenteditable=false` widgets, and a cell selection on the
  boundaries between cells. WebKitGTK leaves the last block unpainted at the
  first, and after a cell selection collapses the range to the document's end;
  macOS WebKit can refuse the second and keep the previous rung's text range, which
  the DOM observer then reads back as a one-cell `TextSelection` (#175). So the
  range is set on the first and last editable text of the document, or of the
  selected cells (skipping empty ones), and the DOM observer is told it is
  current: the state stays an `AllSelection` or a cell selection.

  The context menu's **Select All** is a CALLER of the same verb, so the menu
  and the key cannot disagree about what "all" means.

- **Mod+Alt+E = expand** (decided 2026-07-14, #35) — for any kind declaring
  `interactionPolicy.expandable: true` (with a `getExpandContent(node, dom)`
  renderer callback), open the block in a fit-to-window pan/zoom lightbox
  overlay. `Mod+Alt` is the appearance/view tier of the app-wide
  keyboard-shortcut taxonomy (decided 2026-09-17, #39 — see *Keyboard shortcut
  taxonomy* below). It is editor-owned, NOT a
  native-menu accelerator. Like every interaction chord, it is
  **policy-extension-owned** — per-renderer `handleKeyDown` for it is
  FORBIDDEN, the shared interaction-policy extension resolves the caret/
  selection's block and dispatches the chord. One documented exception:
  a render-mode diagram's own raw `keydown` listener also handles it,
  because in render mode focus sits OUTSIDE ProseMirror so the PM-level
  policy handler cannot see the key — the same rationale as the existing
  Ctrl/Mod+Enter render-toggle listener. **Esc** closes the lightbox
  overlay and restores focus to the editor. Current adopters: diagram
  (render mode only — `getExpandContent` returns `null` in edit mode), a
  page (while it has ink drawn or an image) and
  smart-image (as soon as `src` resolves and the image has not failed to
  load, independent of whether the async description job is `PENDING`,
  `COMPLETE`, `ERROR` or `TIMEOUT`).
- **`expandable` is a declared capability, not just a chord** — a kind that
  declares `interactionPolicy.expandable: true` and provides
  `getExpandContent(node, dom)` (returning `{ element, title, mode }`, or
  `null` when there is nothing to expand right now) gets three
  framework-provided affordances for free: a header expand button (when the
  kind also has a `headerProvider`), a gated context-menu "Expand" item, and
  the Mod+Alt+E chord above. `getExpandContent` returning `null` (diagram in
  edit mode; image with no resolvable `src`) suppresses all three — the
  renderer writes zero conditional wiring. `DiagramRenderer`,
  `InkPageRenderer` and `SmartImageRenderer` also own their `⤢` button
  (`expandButton()` → `renderer.expand()`) directly — diagram and page in
  their header bars, smart-image as a
  hover/focus/selection-revealed overlay at the top-right of
  `.smart-image-frame` (since images have no header bar) — so expanding works
  identically across notes, Chats, read-only answers, `BlockLens`, and ink
  transcripts (#295).
- **Ctrl(=Mod)+wheel = zoom, Ctrl+drag = pan** (inline, render-mode diagram,
  #35) — a lightweight in-place pan/zoom on the diagram render pane, distinct
  from the fullscreen lightbox. Ctrl-gated so bare wheel/click always pass
  through (document scroll, block selection); a grab cursor + hint show only
  while Ctrl is held. A per-renderer mouse gesture (NOT a key chord — the
  policy extension owns keys, not pointer/wheel), scoped to a static render
  surface. The pane uses `contain: layout paint` so the zoom transform does
  not repaint the surrounding contentEditable document in WebKit. A page's ink
  among other blocks moves by the same Ctrl-gated gestures (the page section
  below).
- **Drag a handle = resize, double-click the corner = natural size**
  (smart-image, #186) — three hover-revealed handles on the image frame, and
  the handle grabbed is the intent: the **corner** scales proportionally, the
  **right edge** changes width only, the **bottom edge** height only. Both axes
  floor at 40px. A press with no movement commits nothing. **Double-click the
  corner** sets width/height to the decoded image's natural size; an image with
  no intrinsic size (an SVG without width/height) clears both, back to the
  responsive default. A per-renderer mouse gesture: `mousedown` on the handle,
  `mousemove`/`mouseup` on `window` for the drag's life, no pointer capture.
  Every gesture commits through the kind's `resize(width, height)` verb.
- **Mod+K = edit / create a link** (#67, 2026-07-27) — the ONE link chord, and
  the only way to make a link out of text ALREADY IN the document (a bare click
  never navigates). It is not the only way a link ENTERS one: pasting a URL is
  Go's doing, and the "Insert from URL" dialog's **Link** rung inserts a URL you
  do not have in the document yet. Both of those go through the same Go
  round-trip and are the same insertion in the end — Mod+K owns the caret-
  contextual case, and no chord competes with it. Two behaviours, one chord,
  chosen by what the selection is:
  - caret **inside** a `link` mark → open the link editor prefilled with that
    link's URL and label; saving rewrites the mark.
  - **non-empty text selection** with no link → open the editor with the
    selected text as the label and a blank URL; saving marks the selection.
  - anything else (bare caret in unlinked prose, a raw-text/read-only sieve
    block, a paragraph inside a sieve container whose body Go authors, a
    NodeSelection) → **native** (unhandled), so the chord stays free there.

  **Policy-extension-owned**, like every key chord —
  `lens/document-editor/interaction-policy.js` resolves the context and dispatches; a
  per-renderer `handleKeyDown` for it is FORBIDDEN. It is editor-owned and
  caret-contextual, NOT a native-menu accelerator (the menu claims no `Mod+K`),
  and it is bare `Mod+K` only: `Mod+Shift+K` / `Mod+Alt+K` pass through. The
  mark mechanics (range resolution, apply) live on `ProseLink`
  (`lens/document-editor/surfaces/prose-link.js`); the dialog is the shared
  `ui/link-edit-dialog.js`, the same one the smart-card block's "Edit Link…"
  opens. Editing a link is an ORDINARY TRACKED prose edit — it rides the
  existing prose→Go block-sync, has no wire verb of its own, and undoes in one
  step. The same verbs appear on the editor context menu over a link ("Edit
  Link…", "Copy Link", plus the URL itself as a header — the cheapest fix for a
  link rendering as its label alone). A hover/caret link bubble is deliberately
  NOT part of this (deferred by the owner).

- **Mod+Click on ANY link = open externally** (#67, 2026-07-27) — a link is
  ordinary markdown, not a Sieve block
  (`docs/design/archive/specs/2026-07-27-inline-block-removal-links-decision.md`), and
  in prose it carries the TipTap `link` mark. A BARE click never navigates: the
  mark is configured `openOnClick: false` because a navigating WebKit webview
  would replace the running Wails app, so a plain click is just a caret
  placement. Mod+Click hands the href to `window.runtime.BrowserOpenURL`.

  **Owner: `shell/workspace.js` `bootEditorLifecycle()`** — a document-level
  CAPTURE-phase `click` listener matching `a[href^=https?://]`. It is the ONE
  mechanism, and it is deliberately APP-GLOBAL rather than editor-scoped:
  links appear in chrome, dialogs and block renderers as well as in prose, and
  the navigate-suppression has to be unconditional in a webview.

  Consequences, all verified in the running app with CDP-instrumented
  Ctrl+Click (2026-07-27):
  - Anchors inside a sieve block body (an ai-block response, a web-clip)
    open exactly like prose links — the capture matches them too. `stopEvent`'s
    `a[href]` shield gates *ProseMirror's* processing of the click; it cannot
    stop a document-capture listener that has already run.
  - No editor- or renderer-level click handler can ever see a Mod+Click: the
    capture runs before anything on `view.dom` and calls `stopPropagation()`.
    A PM-level `editorProps.handleDOMEvents.click` that duplicated this was
    measured at 0 invocations under Mod+Click (1 under a plain click, proving
    the probe live) and was DELETED. Do not add one back.
  - A pointer gesture, not a key chord, so it is not the policy extension's;
    `lens/document-editor/interaction-policy.js` carries a pointer to this row.

**Smart Home platform note:** the Home column applies to the `Home` key
(Linux/Windows; fn+Left on Mac) AND to Cmd+Left on macOS — the idiomatic Mac
line-start gesture (VS Code parity). Shift-selection variants stay native.

## Per-mount key claims (decided 2026-08-28, #118)

The key matrix above describes what a key means **in a context inside a
document**. A second question sits above it, because a page now holds more than
one live editor: which *mount* gets the key at all.

**A key claim is per-mount configuration, resolved by focus. There is no global
claim table.** A lens declares the keys its mount owns by overriding
`AbstractEditor.claimKey(event)`; the base claims nothing, so an editing lens
that has not said otherwise behaves exactly as this contract's matrix says. The
surface asks the claim **first**, from `editorProps.handleKeyDown` — the same
pre-core hook the Enter family already routes through — and returns consumed
when the lens claims. Precedence between two live editors therefore needs no
arbitration: the hook fires on the view the keystroke landed in.

The resulting order for one keystroke, highest first:

1. **The trigger picker**, while open — a capture-phase listener on `view.dom`
   that calls `stopImmediatePropagation`, so nothing below ever sees the key.
2. **The mount's claim** — `claimKey`, pre-core.
3. **The interaction policy** — the Enter family (pre-core, `editorProps`) and
   the Tab/arrow/Home backstop (priority-50 plugin).
4. **The editor core** — TipTap's own keymaps.
5. **The host chrome** — a bubble-phase listener on the panel or the document.

### What each mount claims

| Mount | Claims | Everything else |
|---|---|---|
| Note / document (`NoteEditor`) | **nothing** | the matrix above, unchanged |
| Composer (`ComposerEditor`) | `Mod+Enter` → send the message; bare `ArrowUp` / `ArrowDown` only when its host recalls a question asked (below) | the matrix above, unchanged, `ArrowUp` / `ArrowDown` included whenever the host does not recall |
| Block container whose kind has no lens (`BlockLens`) | **nothing** | none of the matrix: there is no editing surface. The block is drawn read-only by its kind's renderer, which keeps its read affordances (selection, copy, pan, filters) and drops every edit |
| Digital Note (`DigitalNoteLens`) | `Mod+Enter` → switch between `page` and `transcript`; bare `PageUp` → previous page, bare `PageDown` → next page, in either mode; on a whiteboard shown as a page also the bare arrows → move the window, `+`/`=` and `-`/`_` → zoom | none of the matrix: there is no editing surface (below) |
| Live view (`LiveInkLens`) | **nothing** | none of the matrix: there is no editing surface, and no gesture moves the view (below) |
| Chat (`ChatLens`) | **nothing** | none of the matrix: there is no editing surface (below) |

The Ask panel pinned open over a chat is the same composer mount as everywhere: `Mod+Enter` sends,
and what it sends goes to the chat because the chat's lens is the active lens that can be asked.

**Up recalls what was asked.** The composer puts a bare `ArrowUp` or `ArrowDown` (no Shift, Alt,
Ctrl or Cmd) to its host's `recall` from `claimKey`, and claims the key only when the host says it
recalled. The host is the composer mount (`ComposerMount`), and what it recalls is what the
current editor says was asked of it: the Ask panel reads `questionsAsked()` (the `ask`
capability's optional read, `contract/lens-capabilities.js`) from `Workspace.activeAskableLens()`
at the moment of the key, so a question asked weeks ago, before a restart, or a moment ago from
another window is there. Nothing is remembered of what the panel sent. A chat's lens answers its
exchanges' questions in order; a note's editor answers the question of each of its ai-blocks in
document order, without the targets its ask added from the selection. A lens that does not offer
the read, or has nothing asked, has nothing to recall, and the keys are not claimed. In an
**empty** draft (one holding no block that says anything, an attachment counting as something)
`ArrowUp` puts back the last question asked, and `ArrowUp` again the one before, with the caret at
its end; on the oldest it is claimed and stays. `ArrowDown` comes forward, and past the newest
returns to an empty draft; in an empty draft with nothing recalled it is not claimed. A recalled
question comes back whole: every element it was asked with, in order, each drawn as it would be
had it just been put there (a quote as a quote, an attachment as its chip and `@Title` mark, code
as its fence), each a block named afresh; an element of a kind a draft cannot hold (anything but
prose, code and a reference) is left out. A recalled question that has been edited is the draft
from then on: neither key is claimed in it. In any draft that is not empty and is not an unedited
recall, both keys are the editor's own caret keys, exactly as in the matrix. An open picker takes
both first, as always. The draft itself still belongs to its place, in memory: the uuid of the
container the panel is pinned open for while it is, the workspace's one place otherwise.

**The composer is EDITOR-FIRST (revised 2026-08-28, #118):** it claims one
chord, `Mod+Enter`, and otherwise only the recall above. Bare `Enter`, `Shift+Enter` and
`Alt+Enter` are unclaimed and fall through to the surface exactly as they do
in `NoteEditor` — list continuation, a code/diagram fence's own newline, an
empty list item's exit, HardBreak all behave identically in a draft and in a
document, so muscle memory carries over instead of a context-dependent Enter
surprising the author mid-sentence. The convention matches rich block-editor
chat inputs elsewhere (Slack, Notion AI): Enter stays structural, Mod+Enter
sends.

This is a deliberate **divergence** from the note mount's own `Mod+Enter`: in
`NoteEditor` it is `modEnterTogglesMode`, a per-kind view toggle a Sieve block
declares (diagram edit↔render, log raw↔explore) — an affordance a draft has
none of, since `ComposerEditor` mints no blocks (`_innateCapabilities.blocks`
is `false`). The two mounts never compete for the chord because only one is
ever focused at a time; `Mod+Enter` means "send" in the composer and "toggle
this block's mode" in the note editor, and each mount's `claimKey` is the
sole place either meaning is decided. `Escape` is unclaimed in the composer
too — it belongs to the picker while one is open, and to the host panel
otherwise (below).

### The workspace toolbar

The toolbar under the tab strip is the workspace's, and what it holds is the active tab's lens's
answer: the mounted surface's groups, each followed by a separator when the next is drawn in the
same place, then the lens's own groups. Each item says where in the strip it is drawn — at its
start (the default), in its middle or at its end (`ToolbarPlace`). The start and the end share the
room the middle leaves, so the middle sits between them and the end's items against the right
edge; no separator divides two places. An answer that places nothing beyond the start is laid out
as its items alone, left to right. A place is never drawn narrower than its items: when they do not
fit, what came of the last action (at the end) gives way first, cut short with an ellipsis down to
nothing, and only then does the strip wrap a place to a second row. It is asked again whenever the active lens changes (a tab switch, a mount, a close) and whenever the
lens says its answer changed (a mode flip, a page turned, a page or a state that changes what is
offered); a lens that offers nothing, or no lens, leaves it empty. Buttons reflect their state
(pressed, disabled) on every event the lens reports, a caret-only move included. Pressing a toolbar
button never takes the keyboard from the lens: its `mousedown` is cancelled, so the caret or the
focused page stays where it was. A button reached by Tab shows a focus ring, and keeps the focus
when the toolbar is redrawn under it. A drop-down (`ToolbarSelect`) is a native `<select>` laid
transparent over a face saying what is chosen: the list, its keys and what assistive technology
reads are the platform's. Opening it with the pointer takes the keyboard for the choice, and choosing
hands it back to whatever held it before (the caret, or the focused page); a choice made from the
keyboard leaves the focus on the drop-down.

**Actions are declared once.** A lens whose verbs are offered both in the toolbar and in a context
menu declares them as one `ActionList` (`renderers/action-list.js`): each action names the modes it
belongs to, whether it applies now (one that does not is absent from both) and whether it can run
now (one that cannot is drawn disabled in both). An action may be menu-only: it is in the menu and
never a toolbar button. Both drawings are made from that list each time they are drawn, so an
action added to it appears in the menu, and in the toolbar unless it is menu-only. The ink lenses
are drawn this way; view controls (a pager, a scale) are the toolbar's alone.

**A button is the lens's verb.** The workspace draws the toolbar; the lens fills it with its own
closures, and no toolbar verb lives on the workspace. A note's buttons reach the same verbs its
slash menu, context menu and the native menu reach: `insertWebClip`, `attachFile`, `explain`,
`ask`. Spell check reads and turns the document provider's spelling (`isSpellChecked` /
`requestSpellCheck`), which is on in every document or in none. Ask and Help are the only buttons
that reach the host, through the lens host's `ask.open()` and `help.show()`.

**The mode toggle** is one button, `#tb-toggle-mode-btn`, offered by every lens with two or more
modes, which steps to the lens's next mode exactly as Toggle Editor Mode (`Mod+Alt+M`) does; it is
drawn with the face the lens gives the mode in force, saying what pressing it shows. A note shows
the Markdown icon (`View Markdown Source`) in WYSIWYG and the eye (`Return to WYSIWYG`) in Markdown;
a Digital Note draws in its place a button for each of its views, `Page`, `Side by side` and
`Transcript`, the one shown pressed (below), and its toggle steps through them. A block with no lens of
its own and the Live view have one mode and offer no toggle.

| Lens | Start | Middle | End |
|---|---|---|---|
| Note / document (`NoteEditor`) | the WYSIWYG surface's formatting groups (none in Markdown), then the mode toggle and Spell check; insert code, diagram, web clip, attach; Explain, Ask; Help | | |
| Block container whose kind has no lens (`BlockLens`) | nothing | | |
| Digital Note, page | the pager (`‹`, the page drop-down, `›`, `n unseen`) and, for a template it cannot draw, its notice | the scale drop-down on a fixed page, or `−` `+` `100%` `Fit all` on a whiteboard; then `⤢` (Expand) while the page is drawn or has an image | what came of the last action, `Open on device`, `Copy page`, `Live ↗`; then the mode toggle, last |
| Digital Note, transcript | the pager | while it is shown beside the page, the page's sizing and `⤢` as on the page | what came of the last action, `Open on device`, then `Transcribe this page`, `Transcribe again` or `Try again`, or `New document`, whichever the page's transcript offers (below); then the mode toggle, last |
| Live view (`LiveInkLens`) | `Open this note` | | what came of the last action, `Copy page` |

A Digital Note's **Transcribe this page** on the page, and its **Refresh name and summary**, are
menu-only: on the page the mode toggle beside the actions shows the transcript. In the transcript,
its Transcribe and New document are in the toolbar, and the page draws none of its own.

### The Digital Note lens

`DigitalNoteLens` presents a Digital Note one page at a time, in two modes: `page`, the page as the
tablet drew it, and `transcript`, the same page as text and diagrams. It is read-only: it declares
no capability and writes nothing of the note, and `Mod+Alt+P` (Presentation Mode) does nothing in
it.

- **Modes.** `Mod+Enter` (claimed by the lens, so it never reaches an editor core) and `Mod+Alt+M`
  (Toggle Editor Mode) switch between `page` and `transcript`, and so does the toolbar's mode toggle,
  which says `Transcript` on the page and `Page` in the transcript. The keyboard goes to the surface the
  switch presents, and the toolbar is filled again for it. The page shown, the pages marked unseen
  and, for the page, its scale and whiteboard window carry from one mode to the other, and the mode
  is kept across a tab switch as the page is. Both modes have the pager in the toolbar and the bare
  `PageUp`/`PageDown` turns.

- **Keys.** The page element is focusable (a click on the sheet focuses it). Its keydown asks the
  lens's `claimKey` first, which claims bare `PageUp` (previous page) and bare `PageDown` (next
  page); a turn at the first or last page does nothing. On a fixed page nothing else is claimed:
  arrow keys, `Home`/`End` and `Space` scroll as the browser scrolls. On a whiteboard the surround
  does not scroll, so the lens also claims the bare arrows (move the window a tenth of its width or
  height) and `+`/`=` and `-`/`_` (zoom in and out by 1.25 about the window's centre; Shift is
  allowed, since it is how `+` is typed). Alt, Ctrl or Cmd leaves every other key unclaimed
  (`Mod+Enter` switches mode, above).
- **Find.** `Mod+F` opens the find bar (the note offers `find`, never `replace`), which searches
  every page's transcript; the count covers every page and the page shown does not move. `Enter`
  steps to the next match and `Shift+Enter` to the previous, wrapping at either end, each turning to
  the match's page and showing the transcript (a step out of Page view is one mode change). As everywhere, the
  first `Enter` after a search shows match 1 and does not move on; the next goes to match 2. The ink
  shows no marks. A sidebar search result
  found in a page's transcript opens the note on that page, in its transcript, at the text; it
  does not open the find bar.
- **Pointer.** Every control is in the workspace toolbar (above); the lens draws no bar of its own.
  The pager is previous, a drop-down of every page, and next; previous and next are disabled at the
  first and last page. The drop-down's closed face is the page's place (`3 / 12`); its list names
  each page by the name the note's page list gives it, else `Page n`, and a page with ink not yet
  seen is led by `● `. While any page other than the one shown has ink not yet seen, an `n unseen`
  button led by a dot in the accent colour follows the pager and shows the next such page after the
  one shown, from the first again past the last. The pager is the same in both modes. A whiteboard
  of one page has no pager. A fixed page is sized by the scale drop-down: `25%`, `50%`, `75%`,
  `100%`, `150%`, `200%` (at `100%` one grid unit is one CSS pixel, 1404 across; at N%, N% of that;
  the page scrolls), `Fit width` (the surround's width; the page scrolls) and `Fit page` (the whole
  page in the surround, both ways); both fits follow the surround as the window or the Ask panel
  changes it. A note opens at `Fit page` until the reader chooses otherwise. A whiteboard has `−`
  and `+` (zoom about the centre), `100%` (one grid unit to one CSS pixel, about the centre; drawn
  pressed while the reader's window is at it) and
  `Fit all` (frame all the ink with a margin, and keep framing it — below; the sheet at the origin
  when there is none), and no scale drop-down. In Page view `⤢` follows them while the page is
  drawn or has an image: it opens the page in the lightbox as it is drawn (a copy of the sheet's
  drawing, a whiteboard's window as shown; else its image), where it pans and zooms without moving
  the sheet. The whiteboard's buttons and `⤢` are the page renderer's own controls, the ones a page
  drawn as a block has in its header. A template the lens cannot draw is said in the toolbar (`Unknown template, drawn
  blank`). The device the note was written on is the last cell of the status bar's readout, after
  the page and its strokes.
- **Moving and zooming a fixed page.** The wheel scrolls it, and while it is larger than the
  surround, dragging it with the primary button scrolls it with the pointer (a finger scrolls it as
  the browser does). Ctrl or Cmd with the wheel steps the scale one
  level for every 40 px of travel (at most one level an event; a change of direction starts the
  count again): up for larger, down for smaller. A WebKit trackpad pinch steps one level each time
  it spreads or closes by a fifth since the last step. From a fit, the step is to the nearest level
  beyond the size the fit shows the page at, in that direction; at `200%` larger, and at `25%`
  smaller, nothing changes, nor does a fit with no level beyond it. The point under the pointer
  stays where it is, as far as the surround's scroll allows.
- **Actions and the context menu.** What the lens can do is one list (`ActionList`, above), drawn
  at the end of the toolbar (bar the menu-only actions) and as the menu a right-click — or the menu key, which
  places it at the surface's top-left — raises over the page or the transcript, a block of the
  transcript included. The menu is the app's one context menu (`sieve:contextmenu`, the supplied-items
  path); the browser's own never shows over the lens. It lists the actions that apply, in the
  list's order, those that cannot run now disabled, then a divider and the mode toggle (`Transcript`
  or `Page`). On the page: **Open on device** (a note from a tablet), **Copy page**, **Transcribe this
  page**, **Go to Live** (while the note is being written on the tablet; `Live ↗` in the toolbar,
  led by a red dot, opening the Live view in its own tab) and **Refresh name and summary**. In the
  transcript: Open on device, the transcript's **Transcribe this page**, **Transcribe again** or **Try again**, or
  **New document** (whichever the transcript offers, below), and Refresh name and
  summary. What came of the last action is said in the toolbar before the actions, briefly, cut
  short with an ellipsis past 18em (or sooner, when the strip has less room), and carries across a
  mode switch.
- **Transcribe this page**, on the page, shows the transcript and, once the host says the page has no
  transcript (and something can transcribe it and it is not being transcribed), has it transcribed; a page that has one is
  shown as it is. In the transcript it is the toolbar's button of the same name.
- **Refresh name and summary** asks the host to name and summarise the note again from its ink. While
  it asks, the toolbar says `Asking for a new name and summary…` and the action is disabled; then,
  briefly, `A new name and summary were asked for`, or the reason the host gives that it cannot (no
  AI configured, no ink, no window to draw), or `Could not ask for a new name and summary`. The new
  name arrives as any rename does.
- **Copy page** puts the page shown on the clipboard as a PNG, 1404 pixels across: the white sheet,
  its ruling and its committed ink, pencil tone included, without the stroke under the
  pen. A fixed page is copied whole, whatever its scroll or scale; a whiteboard is copied as its
  window shows it. It is a named verb and has no key: Mod+C claims nothing here (a bitmap for other
  applications is a named verb everywhere, as smart-image's **Copy Image** is). A brief `Copied`
  follows in the toolbar, or `Nothing to copy yet` while no page is drawn, or `Could not copy the
  page`.
- **Open on device** asks the tablet the note came from to open it at the page the reader is on, in
  either mode: the note's id and that page's id are sent, and only while that tablet is connected —
  nothing is queued. While it asks, the toolbar says `Opening on {device}…` and the button is
  disabled; then, briefly and beside it, `Opened on {device}`
  (the tablet shows the note and is live on it, so the sidebar's Live item appears), `No tablet
  connected`, `Connected to another tablet`, `SieveInk is not open on the tablet` (refused
  `not-foreground`), `This note is not shared with this Sieve` (refused `not-offered`), `The tablet
  did not answer` (after five seconds), or `Could not ask the tablet`. It is offered only for a note
  that came from a tablet, and has no key.
- **The whiteboard's window.** A whiteboard is shown through a window that fills the surround and
  takes its shape. Dragging the sheet with the primary button moves the window with the pointer;
  the wheel moves it (Shift turns a vertical wheel horizontal); Ctrl or Cmd with the wheel, and a
  trackpad pinch, zoom about the point under the pointer, which stays under it. Zoom runs from all
  the ink framed (or one sheet, whichever is farther) to a quarter of a sheet's width.
- **Fit all is a state.** A whiteboard opened with no window of the reader's to return to, and one
  on which `Fit all` is pressed, is *fitting*: `Fit all` is drawn pressed, and the window goes on
  framing all the ink. A stroke committed or removed frames it again (tighter, when the ink
  shrinks); a stroke under the pen inside the window moves nothing until it ends, when it is
  framed with the rest; one that runs out of the window grows the window at each frame so the pen
  stays in view. When the surround changes shape a fitting window frames the ink again; any other
  keeps its zoom and its centre. Fitting ends the moment the reader moves the window — a drag, the
  wheel, Ctrl or Cmd with the wheel, a pinch, an arrow key, `+`/`-`, or `−` `+` `100%` — and from
  then on the window is the reader's until `Fit all` is pressed again.
- **The reader is never moved.** The page shown changes only by the reader's hand, and so does the
  whiteboard's window, but for a fitting window following the ink. While the tablet writes on
  another page of the note, its ink arrives there unseen and marks that page; while it writes on
  the page shown, the committed strokes and the stroke under the pen are drawn where they land, the
  surround is not scrolled to them, and the tablet's own window does not move the reader's. On a
  whiteboard the reader has moved, a stroke that arrives wholly outside the window marks the edge
  of the sheet it lies beyond, until the window shows it.
- **The reader's place is kept.** Switching to another tab and back shows the same page, the same
  scale, the same whiteboard window (a fitting one fitting still, framed round the ink as it now
  is) and the same pages marked, for as long as the tab
  is open. Ink written while the tab was in the background marks the pages it landed on, as if it
  had arrived while the tab was shown; a mark goes only when its page is shown.

### The transcript of a page

In `transcript` the lens shows the transcript of the page the reader is on, on a card a reading
measure wide (`70ch`) centred on the editor's own background, its blocks drawn read-only by each
kind's own renderer (a PlantUML diagram that could not be drawn shows its error and, beneath it, its
source). The card is headed by what the page is: its name, a name that is a date (`2026-12-19`, as a
diary's page is named) spelled as a long date in the reader's locale (`Saturday 19 December 2026`),
and an unnamed page by its place as the pager words it (`Page 2 of 5`). The heading is no block of
the transcript: find, copy and New document never read it. Above the blocks one row says what is
known of the page's transcript, as the host tells it — the lens never decides whether a transcript
is current — and the toolbar offers what can be done with it; a row with nothing to say is not
drawn:

| The page's transcript | The row | The toolbar |
|---|---|---|
| none | `This page has not been transcribed yet. …` | **Transcribe this page** |
| under way | `Transcribing this page…` (a stale transcript stays drawn beneath) | nothing |
| of the page as it is | nothing | **New document** |
| of the page before it changed | `This page has changed since it was transcribed.`; the old transcript drawn, dimmed | **Transcribe again** |
| nothing can transcribe a page | why (no AI configured) | nothing |
| the last transcribing failed | what went wrong | **Try again** |

**Side by side.** A page's views are `Page`, `Side by side` and `Transcript`, in a Digital Note and
on a page block in a document alike. While the page is at least 1080 CSS pixels across, `Side by side`
shows its ink on the left and the transcript's card on the right, at once, and `Transcript` shows the
transcript alone; narrower, `Side by side` is disabled and a page left side by side shows its
transcript alone until it is wide enough again. Side by side, the ink half takes the page's wheel,
drag and pinch (its arrow and `+`/`-` keys stay the page alone's) and the sizing, `Fit` fitting the
page to that half. A Digital Note draws the three as toolbar buttons, the one shown pressed, and
`Mod+Enter` and Toggle Editor Mode step through those enabled, in that order; a page block draws them
as its header's toggle. The view chosen is kept: by a page block in its `view`, by a Digital Note from
page to page and to the next time the tab shows it.

A transcript of the page as it is offers no **Transcribe again**: a page is never transcribed twice at one key.
Ink that lands on the page shown asks the host again, which is how a transcript becomes stale; ink on
another page marks that page unseen. **New document** makes an ordinary untitled note named
`{note} — page {n}` holding a copy of the transcript, linked to nothing, and opens it in its own tab,
focused; while it is made the row says `Making a document…`, and `Could not make a document` if it
fails, in the row. No key reads a page or makes a document.

### A page drawn as a block

A page drawn anywhere but its notebook's own lens (in a question, in an answer, among other blocks)
has a header like a diagram's: its title, then its controls. While the page's notebook answers for
it, the title is the notebook's name and the page's place in it, worded as the notebook's pager
words a place and joined by ` · ` (`Untitled 04/12 · Page 2 of 2`; a named page
`Untitled 04/12 · Kitchen · 2 / 2`; a notebook with no name gives the place alone), and it follows
a rename of the notebook or the page and pages added, removed or moved as they arrive. A page with
no `origin`, or whose notebook could not answer, is titled by its block's `name` when it has one,
and has no title otherwise. While its ink is shown and drawn: `−` and `+` (on a whiteboard, zoom about the centre by
1.25; on a fixed page, the next smaller or larger of `25%` to `200%`, about the centre, disabled at
either end), between them the percentage it is drawn at (pressing it shows a whiteboard one grid
unit to one CSS pixel, a fixed page at `100%`; drawn pressed while it is so), and `Fit all` on a
whiteboard (frame all its ink and keep framing it, drawn pressed while it does) or `Fit` on a fixed
page (the whole page in its frame, drawn pressed while it is). Then the toggle reading `Page` and
`Transcript`; `↗` (**Open in notebook**) on a page naming its `origin` whose host can open an
address, which opens the page's notebook at that page (the host's open-container intent with the
page's `origin` as its address); and, while it has ink drawn or an image, the `⤢` expand button,
which opens the page in the lightbox as it is drawn: a copy of its drawing (a whiteboard's window
as shown), else its image. Every control acts on the pointer's press and takes no focus, so the caret stays where it
was; the toggle is the one header toggle a diagram's `Edit` / `Render` is too. They change how the
page is read and nothing of the page, so they stay live on a read-only page. Until a reader (the
toggle, `Mod+Enter`, the menu) or a host (`setMode`) chooses, a page shows its transcript while it
has one and its ink while it has none, so a page transcribed while it is on screen turns to its
transcript; once chosen, the mode holds through every update. A host that sets the mode moves the
toggle. `Page` shows the page's ink, its image, or `This page has not been drawn yet.` when it has
neither; `Transcript` shows its transcript's card (its heading, then the row, with the row's
**Transcribe this page**, **Transcribe again**, **Try again** or **New document** button, then the
blocks), never beside the ink. Copying the page copies its
transcript as markdown, and nothing for a page with none. A notebook shows no such header: the
lens draws the same controls in the workspace toolbar, as above, and holds the mode toggle itself.

**A page drawn as a block remembers its view.** The mode chosen, and a fixed page's scale (and its
scroll, when it was scrolled) or a whiteboard's window (fitting, or where the reader put it) are kept
in one attr of the block that holds the page, `view`, written as a diagram's mode is, on the host's
editor for the block's container, when a gesture ends: a run of the wheel settling (0.4 s after its last event), a
drag or a pinch released, a control pressed, the mode chosen; never for a wheel tick or a pointer
move, and only when the view changed. A page opens as its `view` left it; with none, a fixed page is
shown whole within its frame, a whiteboard framing its ink, and the mode is the default above. A
remembered mode is a chosen one, so a first transcript does not turn a page left on `Page`. A
whiteboard left fitting goes on following its ink; one placed by hand stays where it was put. A
read-only page, or one drawn with no provider, keeps its view while it is drawn and writes nothing.
The `view` is read when the page is drawn, not on each update. A notebook's page has no `view`: the
notebook takes no writes, and the lens carries the scale and the window across a page turn.

A page's ink is drawn by its renderer, which pans and zooms it, when its block names its `origin`
and the host can reach that page's notebook. A page naming no `origin` (a page made from an image)
draws its image on its sheet as a fixed page at the image's aspect, and zooms, pans, caps and
remembers its view as a fixed page of ink does. A page naming an `origin` whose notebook cannot be
reached shows its image plainly, and offers no zoom. Who owns a bare wheel and a bare drag is the host's
to say. A host that gives the page its whole surface — a notebook's Page view — has them move the
page, as the notebook's gestures below describe. As one block among others a page moves only with
Ctrl or Cmd held: Ctrl or Cmd with the wheel zooms a whiteboard about the pointer and steps a fixed
page's scale, Ctrl or Cmd with a drag pans it, and a trackpad pinch zooms as in a notebook; a bare
wheel and a bare drag pass through to what holds the page. Its sheet is fitted to the block's width
and capped in height at `60vh`, as a diagram's drawing is.

In a document a page is an atom block (`ink-page`, a caret stop) whose transcript is read and never
edited there. `Mod+Enter` with the page selected shows it the other way, as its toggle does
(`modEnterTogglesMode`; the matrix's ink-page row). Its block menu leads with its own items, under
its name or `Page`: `Show page` or `Show transcript`, `Open in notebook` while its header offers
it, and `Copy transcript` while it has one; then
`Expand` while it has ink drawn or an image, and every block's `Ask AI…`, `Explain` and `Delete`; then,
in place of a block's `Retry` / `Replay`, the page's own Transcribe item, worded, offered and done as
its **Transcribe this page**, **Transcribe again** or **Try again** is, and **Replay** once its
transcript is current and it can be asked (none while it is being transcribed or cannot be asked), so
a page whose notebook answers for it asks the notebook. A replay transcribes the page again whatever
it holds. A kind supplies that item through its
adapter's `retryItem(node, dom)` (`{label, act}`, or `null` for none); a kind without one gets the
framework's `Retry` while its job ended unfinished (`ERROR`, `TIMEOUT`, `STOPPED`) or is stale (`DISPATCHED`, its job
no longer reported by Go, and the `jobDeadline` Go stamped at the claim passed) and `Replay` once it
is `COMPLETE`. One rule
(`NodeViewRegistry`'s run-again item) offers it to a block and to an element in its host's menu
(*The host's menu over an element*, below). A page drawn as an element is read-only, offers no
Transcribe, and so gets no item there. It is moved by the gutter handle as
any block is. Find reaches its transcript and opens it for a match as below. A page naming no
`origin` that is in no notebook is transcribed from its `image`; with no image it fails, the page
saying `This page has no image, so there is nothing to transcribe it from.`

**Stop on an ai-block in a note.** While an ai-block's job runs (`DISPATCHED`, not given up on) and
the block is drawn writable, its footer shows **Stop** under its status ("thinking"): a square stop
icon on the Retry control's button face, whose tooltip and accessible name are "Stop" (`StopControl`,
`renderers/stop-control.js`); it claims no key. Pressing it
stops the job (`StopBlockJob` on the lens host's editor, naming the block's container and the
block): once its run has ended (until then it is drawn running, and a second
press changes nothing) the block settles `STOPPED`, keeping what its answer holds, with a
neutral badge and "Stopped. Right-click to Retry." (or, holding no answer, a body saying so), and its
block menu offers `Retry`. A block drawn read-only or as an element offers no Stop, and nor does a
block under a host with no editor (a draft's), which offers no Retry either.

A page block copied out of a note carries every attr a page has on its node (`name`, `origin`,
`strokes`, `image`, `drawing`, `bounds`, `template`, `transcript`, `transcript_key`, `status`, `error`,
`view`), a page with no `status` copied with none, so its `sieve/ink-page` view pasted back is the page
it was, a whiteboard included; Go makes the pasted page from that view, its id and its transcript's
element ids minted afresh. A recalled question (Up in the composer) puts a page it held back in the
draft as the page it was.

**A page whose notebook answers for it speaks for that page.** A page drawn anywhere but its own
notebook, naming its `origin`, is a copy of the notebook's page. Once its notebook answers for it,
it shows what the notebook holds of the page: its transcript, the state of its transcribing (under
way, failed and why, changed since), its name, its image and drawing, each followed as it changes
there, so a transcript landing in the notebook appears in the page and turns a page whose mode was
not chosen to it. Its **Transcribe this page**, **Transcribe again** and **Try again** ask the
notebook to transcribe that page, and are offered while the page is not read-only and the notebook
can transcribe (an AI is configured), as the notebook's own view offers them; copying the page
copies the transcript shown. A copy has no job of its own: nothing transcribes it where it is held.

**The copy caches what its notebook says.** Each time the notebook answers or says the page changed,
the page compares the transcript, name, image and drawing its block holds with the notebook's (the
transcript by its `transcript_key`; a block holding a transcript the notebook no longer holds is out
of date too). Out of date, or holding a job's `status` or `error`, the block is written once, as its
`view` is: the notebook's transcript, `transcript_key`, name, image and drawing,
and its `status` and `error` cleared. The state of the page's transcribing is never written: it is the
notebook's, and shown live. The notebook's answer is taken, the block written, and only then is the
page drawn, from the notebook's answer, so once the notebook answers the stale copy is never shown;
the block's echo of that write already says what is shown, and neither writes again nor redraws the
transcript. A read-only page, one drawn with no provider, and a page in its own notebook write
nothing. A page whose notebook stops answering keeps what it last showed and offers no Transcribe;
a page whose notebook never answered shows what its block caches, as above.

### The Live view lens

`LiveInkLens` presents the Live view, in its one mode, `mirror`: whichever note the tablet is
writing, on the page it is writing on. It is read-only as `DigitalNoteLens` is, and it is a strict
mirror: the reader cannot turn its pages, move or zoom its window, or scroll it away from the nib.

- **Keys.** None is claimed; no key moves the view.
- **Pointer.** In the workspace toolbar (Open this note at its start, Copy page at its end), and in
  the context menu a right-click or the menu key raises over the view (drawn from the same list, as
  the Digital Note lens's is, with no mode toggle), **Open this note** opens the note being mirrored in a tab of its own (disabled before the note
  has reached this Sieve). **Copy page** copies the page as the Digital Note lens's does, a
  whiteboard as the tablet's window frames it. There is no Open on device: the view is already the
  tablet's. There is no pager, no zoom or scale control, no Fit all and no edge mark; a drag and the wheel,
  Ctrl or Cmd held or not, move nothing.
- **What it shows.** The page the tablet writes on, changing as the tablet turns or changes note. A
  fixed page is shown whole in the surround, sized as a note's Fit page sizes it, so it gives way to
  whatever shares the window with it. Should the surround be too small to hold the page it
  scrolls, and while the stroke under the pen runs out of view the surround
  scrolls the least that brings the pen back within 48 px of its edge, unless the reader has
  scrolled it in the last 0.8 s. A whiteboard is shown through the tablet's window (one sheet at one
  to one, where the tablet says its view is, or where its last stroke began while it has said
  nothing), and moves with it. A Live tab opened, or returned to, after the tablet last moved is
  put on the tablet's window as soon as its page is drawn; while the tablet's window is not known
  at all, the sheet is shown at the origin, one sheet at one to one.
- **Readout.** The status bar says `Live`, the note's title, the page as `Page n of N` (or
  `Whiteboard`), its strokes and the device; while the tablet is not live and the view waits for
  it, `Waiting for the tablet` and the last page written. Thirty seconds after the last live note
  the view, and its tab, are gone.

### The chat lens

`ChatLens` presents a chat in its one mode, `chat`, as a conversation: each exchange is two
messages, my question then its answer, in the chat's order, newest at the bottom, read-only.
Nothing in it edits, removes, reorders, extracts or files an exchange, and nothing shows a version.

- **Keys.** None is claimed. Each message is a tab stop.
- **Messages.** My question sits at the right in the speaker surface; the answer sits at the left,
  open, at the column's width, with no bubble. There is no shell round the pair: spacing groups
  them, a question close to its own answer and clearly further from the answer before it.
- **Time.** Every message shows its own time under it, always: right-aligned under a question,
  left-aligned under an answer. A question's is when it was asked, an answer's when it was
  completed; an answer not yet complete shows none. Under a minute old it reads
  "a few seconds ago", up to five minutes "N minutes ago", after that the time of day in the
  platform's locale. The labels move on while the chat is shown, without redrawing a message.
- **Days.** The thread says the date once: a separator before the first message of each calendar
  day, "Today", "Yesterday", else the weekday and date (with the year when it is not this year).
  A question and its answer may fall either side of one. A message never shows a date.
- **Actions.** Each message has Copy and Quote, in the row with its time. They show on pointer
  hover **or** keyboard focus of that message, and stay shown on the latest answer; both paths are
  required, and the actions stay in the tab order while hidden, so focusing one shows them. Copy
  on a question copies the question; on an answer, the whole answer. Each block of an
  answer has its own Copy, shown while that block is hovered or focused, whatever the message is
  doing; one click copies that block. A copy holding a Sieve block is those blocks, so pasting it
  into a note makes the same blocks with everything they hold (a diagram's title and engine
  included), and pasting it anywhere else gives their markdown; a copy of prose alone is its
  markdown. Retry is offered on the answer of an exchange whose job
  failed, timed out or was stopped, and asks it again. Only the chat's last exchange can be asked
  again (Go refuses any other): each answer draws its Retry from its own state, and one rule of the
  thread's stylesheet (`ChatThreadSurface.EARLIER_RETRY`) hides it on every answer but the last
  child of the column, which is always the last exchange's answer, since a day separator only ever
  precedes a message. Nothing is stored or redrawn when a later exchange arrives. A block of an
  answer whose own job failed, timed out or was stopped shows its own Retry, which runs that
  block's job again (*An ELEMENT raises no menu of its own*, below), on every exchange; a block of
  a question shows none.
- **Stop.** While an exchange's job runs (`DISPATCHED`, not given up on) its answer shows **Stop**
  beside the pending slot: the same control as an ai-block's, a square stop icon named "Stop", on
  the face of the answer's Retry. A batch of questions runs
  under its last exchange, the only one `DISPATCHED`, so Stop is there. Pressing it stops the job
  (`StopBlockJob` on the lens host's editor); once its run has ended the exchange settles `STOPPED`, keeping what its answer
  holds (nothing the run writes after the press lands), and says
  "Stopped." with Retry in the neutral look of the row, not an error's. A queued exchange
  (`PENDING`) offers no Stop.
- **Quote.** Quote on a message is an action, and every press is a quote: it quotes the text
  selected inside that message when the selection lies within it, otherwise its opening (about
  200 characters, cut on a word boundary). The lens raises the `quote` surface intent carrying the
  exchange's id and the quoted text, and the Ask panel puts a quote into its draft (*A quote in the
  draft*, below). The quote does not move the selection. Nothing on the message is drawn pressed
  or quoted.
- **Selection.** The lens's selection is the chat and its last exchange, with no selected text,
  before, during and after a quote; an empty chat selects nothing. A chat puts forward no target
  for an ask, so the Ask panel draws no target chip over one. A command run from the Ask panel
  takes the selection as its context, after a quote as before one.
- **Open.** Activating an attachment chip under a question, and double-clicking a reference block
  in either message (a quote included), opens what its address names (`open-container` with the
  address). A quote's open also carries the text it quotes, as `seek`: what the opener is looking
  for at that address, handed to the lens that reveals it and read by nothing in between.
- **Taken to an exchange.** Opening an address that names an exchange of a chat (a quote
  double-clicked, a mention followed) brings that exchange into view. When the open seeks a text,
  the one message of the exchange that holds it is brought to the top of the thread and marked for
  a moment: the question when it holds the text, else the answer when it does. When neither holds
  it, or nothing is sought, the question is brought to the top and nothing is marked; the lens
  never guesses. A message holds a text when the text, a trailing ellipsis left off, is found in
  the message as drawn or in its text with structure markers left out, whitespace not compared, so
  a quote taken by the message's own Quote, of a selection or of its opening, is always held by
  it. The mark is the message's own face (the bubble, or the answer's body) tinted with the accent
  at about 10% to just past its edge, fading out over a second, once; under reduced motion there
  is no mark. The thread presented next by the open shows the same, and the scroll the tab
  restores does not undo it.
- **Quotes in a question.** A question shows the quotes it was asked with in place among its
  blocks, each drawn as the blockquote it is.
- **Scroll.** While the reader is at the bottom of the thread, an arriving exchange or answer block
  is kept in view; a reader who has scrolled up is left where they are. The tab remembers where the
  reader was, by the same session scroll a note's tab keeps: leaving the tab, and reopening the app,
  keeps the position, measured up from the newest message, and returning restores it. A reader who
  was at the newest (within the follow slack) returns to the newest and keeps following; a chat never
  opened opens there.
- **Waiting.** While an answer is being written its pending slot counts how long it has been awaited
  since the exchange was asked: "answering… 12s", whole seconds under a minute, then
  "answering… 1m 05s". The count moves on once a second while a pending slot is shown, and redraws
  no message.
- **Right-click.** Raises no menu of its own; the browser's is suppressed in the lens.
- **Width.** The thread is one column, the Chat width setting (characters, blank meaning 100);
  Line width does not reach a chat. Presenting, the thread takes the Presentation width. The Ask
  panel does not take the thread's width.
- **The Ask panel** is pinned open while the chat's tab is active, cannot be dismissed there, and
  has the caret when the chat opens. It is otherwise unchanged: the workspace's one panel, in its
  pinned presentation, with its grab handle and the height the user dragged it to, its `/`
  commands, their cue, the target chip and the badges. Leaving the tab returns it to what the user
  had: pinned, or floating and open or closed as it was; the user's pin is never written by it.
  Its draft, while pinned for the chat, is the chat's own: leaving the tab keeps it unsent,
  returning brings it back, another chat has its own, and the floating panel's draft over notes is
  not touched by any of them. Drafts are held in memory only and go on restart, and a chat's goes
  when its tab closes or it is deleted. `Mod+Enter` sends; an ask is asked of the chat as a new
  exchange, and the draft is cleared with the caret left in the next one. `ArrowUp` in the empty
  draft recalls this chat's own questions, from its exchanges (above). Escape and Mod+Shift+A jump out without hiding
  it, and Escape does not unpin a panel the user pinned. Explain is not offered.

## Policy declaration (revised 2026-07-29)

A kind opts into behaviour **by name**. `DEFAULT_POLICY`
(`lens/document-editor/interaction-policy.js`) is the complete list of flags; a kind declares
a `Partial` of it as `interactionPolicy`, and `policyFor` merges the two.

| Flag | Behaviour |
|---|---|
| `tabIndents` + `indentWidth` | Tab/Shift+Tab indent/de-indent each touched line |
| `smartHome` | Home column above (1st press → first non-ws char, 2nd → column 0) |
| `enterInsertsNewline` / `autoIndentOnEnter` | Enter column above |
| `modEnterTogglesMode` | Mod+Enter routes to the kind's `onModEnter` |
| `readOnlyText` | caret may enter; typing/Backspace/Delete consumed, and NO transaction may change the block's text (`filterTransaction`) |
| `caretStop` (`true` \| `'render'`) | block is a single caret stop for arrows |
| `expandable` | Mod+Alt+E / header button / context-menu item |
| `surroundSelection` | typing a pair character over a selection wraps it |
| `autoClosePairs` | typing an opener inserts the pair (+ type-over, + Backspace-deletes-pair) |
| `expandPairOnEnter` | Enter inside an empty pair expands to a block |
| `blockTextSubstitution` | cancel OS text substitution (macOS smart dashes/quotes) |
| `literalGlyphs` | no ligature shaping — every character renders as itself |
| `suppressTriggers` | no trigger picker (`@`, `{`, `/`) ever arms in this block's text |

**`suppressTriggers` (added 2026-08-19, #38) is in `CODE_TEXT_POLICY`**, so one
line covers `code` AND `diagram` and every code-ish kind that spreads the preset
after them. `@Override`, `@media` and `@Component` sit at a line start after
whitespace, so they satisfy the `@` trigger's boundary rule and would open the
picker only to flash shut when the library search came back dry. A `{` opening a
scope is the same case and far more common, and the same one line covers it.
Eligibility is
an INTERACTION POLICY decision and not a host judgement: a host that adjudicated
it would be a second declaration mechanism beside `interactionPolicy`. The
chip-like kinds need nothing — `ai-block`, `web-clip`, `smart-image`,
`smart-card` and `attachment` are all `caretStop: true`, so no caret enters their
text and no trigger can arm there in the first place.

**`CODE_TEXT_POLICY` is a declaration-time preset, not a genre.** Kinds whose
content is literal source text spread it (`{ ...CODE_TEXT_POLICY }`) and
override individual keys after it — `code` takes it whole, `diagram` adds
`modEnterTogglesMode`/`caretStop: 'render'`/`expandable`. There is deliberately
**no** `genre`/`textType` field: a category would be a second declaration
mechanism beside the flags, and it lies as soon as one kind wants code-style
autoclose with prose-style Enter. The preset gives the "yep, this is code"
ergonomics while `policyFor` still only ever sees plain flags.

**Flags are born with their reader.** Never add a flag here before something
consumes it, and never leave one whose declarers have gone. `readOnlyText` sat
in `DEFAULT_POLICY` with a live branch that no shipped kind switched on — log's
declaration had lost it while both its comment and its guard plugin claimed
otherwise — so log's Backspace/Delete were unguarded and only a test FakeBlock
exercised the branch. Fixed 2026-07-29; the same commit split the old `rawText`
flag (which meant three things and implemented one) into `tabIndents` +
`smartHome`.

**A checkbox in a read-only region cannot be ticked.** A task item inside a body whose kind
declares `readOnlyText` or `caretStop: true` (an ai-block's answer, a web clip) draws its checkbox
disabled, with no pointer or hover (`ReadOnlyTaskItem`). Neither wall above covers it: a checkbox is a
DOM control, not typed text, and a tick there would change the drawn body and never be saved. A
checklist in the note's own prose ticks as ever. A checklist drawn outside the editor (a chat message)
is drawn with disabled boxes too. A ticked item is greyed and struck through only where its box can be
ticked, since there the tick means done; where it cannot, the tick shows and the text stays readable.

**A block header's text field is not the block's text.** A field in a block's header (a diagram
or code block's `Title…`) keeps every key it is given: none reaches ProseMirror, so no
policy flag applies to it. The title field commits on `change`: Enter commits it and blurs the
field, as leaving it does; Escape puts back the committed title and blurs. A rename is one push
and one undo step, never one per keystroke.

## Autoformat input rules (revised 2026-09-15, #138)

On-type substitutions: a token typed at the **start of a textblock**, closed by a
**space**, converts the block. WYSIWYG only — the markdown breakglass surface is a
raw `<textarea>` where a literal `#` is what the user means.

| Token | Result | Owner |
|---|---|---|
| `# ` / `## ` / `### ` (and `#### `–`###### `) | Heading 1–6 | StarterKit `Heading` |
| `h1. ` / `h2. ` / `h3. ` — **case-insensitive**, so `H1. ` too | Heading 1/2/3 | `HeadingShortcuts` (`lens/extensions.js`) |

The `hN.` aliases are Confluence muscle memory. Levels **1–3 only** — the set the
toolbar exposes; `h4.`–`h6.` are ordinary text.

Rules for every autoformat:

- **Space is the only boundary character.** Enter and Tab after the token leave it
  as typed.
- **Start-anchored.** The token must be the whole textblock prefix — `see h1. `
  mid-line is text.
- **Suppressed where the target is not schema-legal**, and never inside a `code`
  textblock (a fence, native or sieve) — so a `h1.` in a PlantUML source stays.
- **One tracked transaction**, so one undo puts the block back.
- The Ask composer reuses the WYSIWYG surface, so the same rules apply there.

Trade-off recorded: `HeadingShortcuts` is a raw `handleTextInput` plugin, not a
registered prosemirror-inputrules rule (the vendor bundle exports neither
`InputRule` nor `textblockTypeInputRule`). Undo reverts it; an immediate Backspace
does not.

## Pair characters (decided 2026-07-29)

The pair table is shared and frozen: `"` `'` `` ` `` `(` `[` `{`. Markdown
emphasis (`*` `_`) is deliberately excluded — Mod+B/Mod+I own bold/italic and a
literal asterisk is common enough that surrounding it would fight the user.

| Behaviour | Flag | Rule |
|---|---|---|
| Surround | `surroundSelection` | Typing a pair character over a NON-EMPTY selection wraps it instead of replacing it. The selection is preserved inside the pair, so the gesture nests. Implemented as two INSERTIONS, never a replacement — a prose range carries marks, and rewriting it would flatten bold/links. |
| Autoclose | `autoClosePairs` | Typing an opener at a collapsed caret inserts the pair. NOT when the next character is a word character (it would strand the closer); for symmetric pairs, also not when the PREVIOUS character is one (`don` + `'`). |
| Type-over | `autoClosePairs` | Typing a closer already sitting at the caret moves past it. Checked BEFORE autoclose, since `"`/`'`/`` ` `` are their own closers. |
| Backspace-deletes-pair | `autoClosePairs` | Backspace between an empty pair removes both halves. Not optional — autoclose without it strands orphaned closers and is worse than no autoclose. |
| Enter expansion | `expandPairOnEnter` | Enter between an empty pair expands to opener line / indented blank line with the caret / closer line at the original indent. This is where a brace style like `if x {` ⏎ lives; it subsumes auto-indent for that keystroke. |

**Who declares what.** `code` and `diagram` take all five via `CODE_TEXT_POLICY`.
`prose` declares `surroundSelection` ONLY: auto-pairing a `(` mid-sentence is the
first thing anyone disables, and `'` would fight every apostrophe. The markdown
breakglass textarea declares surround + guard + glyphs, but NOT autoclose — it
holds the whole document, prose and fences together, and cannot tell which the
caret is in. Autoclose stays where the policy can be sure.

**Both surfaces, one rule.** The transforms are pure functions over
`(text, from, to, char, policy)` returning positional ops; the PM surface applies
them as a transaction, the markdown textarea via `applyTextEdit` + `execCommand`
(so each surface's native undo stack records one step). Two call sites, one rule
— a divergence would be a keyboard behaviour that silently stops working when you
switch to markdown mode.

## OS text substitution + ligatures (decided 2026-07-29)

Two different problems that both make `--` stop being `--`, with two different
fixes. Kinds declaring `blockTextSubstitution` cancel `beforeinput` events whose
`inputType` is `insertReplacementText` — the type reserved for
spellcheck/autocorrect/substitution, so ordinary typing (`insertText`) and
deliberate pastes (`insertFromPaste`, including a genuine em dash) are untouched.
This matters because macOS WebKit rewrites `--` + space to `–` inside
contentEditable AND textareas; it is a real character mutation that corrupts a
PlantUML or mermaid fence. WebKitGTK does not do it. Confirmed on macOS
2026-07-29, in markdown mode.

Kinds declaring `literalGlyphs` get `font-variant-ligatures: none`, applied as a
ProseMirror **Decoration** (`.sieve-literal-glyphs`) by the policy extension —
one read site, and the sanctioned way to style native PM nodes, which revert a
directly-set class. The bundled mono families all ligate `--` into a single long
dash, making `--`, `---` and `----` visually identical when PlantUML treats them
as three different things.

**The dividing line: the policy owns input events, renderer styles own glyphs.**
`literalGlyphs` is declared in the policy but realised in CSS; that is the one
place appearance reads the policy, deliberately kept to a single site.

## Table selection (decided 2026-09-16, #147)

**A table selection is prosemirror-tables' `CellSelection`, unchanged.** Sieve
adds no selection primitive of its own; what it adds is the skin that makes one
visible and a verb per axis for building one.

| Gesture | Result |
|---|---|
| Drag from one cell across others | native: a cell selection over the rectangle they span |
| Shift+click another cell | native: extends to the rectangle between anchor and target |
| Shift+Arrow from a cell | native: extends the text selection first, and becomes a cell selection once it would leave the cell |
| Context menu → Row → **Select Row** | the whole row the caret's cell sits in, first cell to last |
| Context menu → Column → **Select Column** | the whole column the caret's cell sits in, top to bottom |

A row or a column is a **rectangle of the table's grid**, not a row node's
children: a cell with a `rowspan` occupies slots in rows whose child list does
not hold it, and a `colspan` puts one cell in several columns. Both verbs
resolve their range through `TableGrid`, so a selection through a merged cell
covers every slot that cell spans.

**Every cell of a selection is visibly marked.** prosemirror-tables sets
`selectedCell` on each; `editor.css` paints it as an **overlay** (`::after`) with
accent borders, never a `background` — the header row and the even rows already
paint backgrounds of their own, and a competing one would make the same selection
read differently over each. The browser's own highlight is suppressed while a
cell selection is up (`.ProseMirror-hideselection`), so the rectangle reads as a
region rather than as a ragged text drag.

**Copying a cell selection copies every selected cell, however it was made**
(the Mod+A table rung, a drag, Shift+click, Select Row or Select Column). Its
DOM range is anchored on the selected cells' text, as the ladder describes
above, so the native copy reads the cell selection and not a stale text range.

**Backspace and Delete over a cell selection clear the cells' CONTENT and leave
the structure**, with ONE exception: when the selection covers **every** cell of
the table, TipTap's Table extension binds both keys to `deleteTable` and the
table goes. Select Row on a single-row table, and Select Column on a
single-column one, reach that state in one click. Removing a row or a column is
otherwise Delete Row / Delete Column, a deliberate act one entry away. Both
halves are pinned in `frontend/test/interaction-policy.editor.test.js`.

**A cell selection survives the right-click that opens a menu over it.** A
right-click in a `contenteditable` is a caret-placing gesture, so without a guard
the selection an entry acts on is a `TextSelection` in the one cell clicked by
the time it runs — Delete Row appears to work, because the caret is still in the
row, while a multi-row range or Merge Cells silently acts on one cell.
`CellSelectionGuard` therefore refuses the gesture — the right button, or macOS's
Ctrl+left (that form on macOS alone: elsewhere Ctrl+left is Mod+click) — when it
lands on a cell the selection covers. Landing **outside** the selection is not
claimed, and collapses it as any click does.

**A selection covers its ranges, not the span between its endpoints.** A cell
selection is a rectangle of separate ranges whose `from` and `to` enclose its
head cell alone, so everything the menu does with a selection reads the ranges:
the caret snap that moves onto a right-click outside the selection leaves a
right-click on ANY selected cell alone, and Copy and Cut take every selected
cell — Cut deletes all of them, and taking `from`..`to` would have copied one.

**A table carries a gutter number but no drag handle.** Every other top-level
block offers one; a table does not, because the handle's hover reveal is written
for a prose row and a table's DOM matches it only for some pointer positions —
an intermittent grab cursor over a surface whose pointer gestures already mean
selection. Reordering a table is cut and paste.

**Mod+A escalates cell → table → document** (#153, shipped with #171) — see the
select-scope ladder under *Key matrix*.

**Not shipped:** row/column grips or a header strip (styles first — a grip is a
much larger affordance to add speculatively), column resizing (`resizable:
false` stays, widths having no GFM representation), and a skin of its own for a
`NodeSelection` on a whole table — the editor-wide `.ProseMirror-selectednode`
outline already marks one.

## Caret contract

1. No dead-ends: every position reachable by arrows alone; a trailing
   paragraph is guaranteed after a final structured block (trailing-node).
2. Entering an editable raw-text block from above: text caret on FIRST line,
   column preserved. From below: LAST line. Never a NodeSelection, never
   skipped.
3. Leaving a block never modifies its content (no phantom newlines).
4. Read-only blocks (web-clip, ai-block, diagram-render, smart-image,
   smart-card, attachment) are a single caret stop: arrow onto → whole-block selection; arrow again → past
   it. Enter or Shift+Enter while selected inserts a paragraph after (this is
   how prose is added between two adjacent read-only blocks).
5. Click-to-own-selection (framework-uniform, every kind): a click anywhere in
   a block makes it the caret/selection owner — never silent nothing.
   - Click in editable text (a block's `contentDOM`) → text caret there.
   - Click on any non-editable region (a custom render area, the log Explore
     table, an image) → whole-block `NodeSelection` + editor focus, so keyboard
     chords (Mod+Enter mode toggle, arrows, escape) route to the block.
   - Interactive controls and the header/gutter chrome own their own clicks and
     do NOT move the document selection (the gutter handle drives its own
     block-selection/reorder).
   - A drag that leaves a text selection inside the block is preserved (copy);
     it does not collapse into a block selection.
   Owned by `shouldClaimBlockSelection` + the `mouseup` seam in
   `sieve-block-extension.js` — never per-renderer.
6. Typing always goes somewhere visible after entering a block.
7. Diagram edit↔render round-trip restores cursor position (block-start if
   content changed).
8. **Double click OPENS an attachment block** (#38, 2026-08-19). Single click on
   it is rule 5 unchanged — it selects the block, because a block sits in the
   editing flow and must behave like one. The ai-block's FOOTER chip stays
   single-click to open: it is not in that flow (it is provenance under an
   answer), and the two differing is deliberate rather than an accident. The
   footer is the ONLY place an ai-block draws a chip — its question draws none,
   because a reference the question names is either an attachment, which the
   footer shows, or a target, which is pointing and has no entry of its own.
   What opening means is decided by ONE rule, off the block's single address:
   whether the block points at something or holds a file, its address goes to
   the lens host's `tabs.open` (the workspace's `openAddress` → the bound
   desktop's `Open`, which resolves it through the Router and decides what
   opening it is: a container's tab, a held file with the system's handler, a
   web page in the browser) — the same path ai-block chips take. The renderer
   names no mechanism and the lens never parses the address. A held file's
   context menu also offers Show in Files and Export, the desktop's `reveal`
   and `export`.

   The chevron ON the chip is not an open gesture: it reveals `summary` in
   place, and it swallows the double click that lands on it. Reading the asset
   inside Sieve is its job, which is what lets opening stay this simple.

## Block insertion placement (decided 2026-07-04)

Additive block creation (toolbar insert, AI-block create, extract, smart-paste,
paste-slice, drop) places the new block **after the caret's top-level block —
never splitting it**. ONE uniform exception:

**An empty paragraph is a placement target, not an anchor.** If the caret's
block is a bare empty paragraph (type `paragraph`, empty or whitespace-only),
the new block **takes its index and the paragraph is consumed** — no orphan
blank line above the insertion. Empty headings/list items/table cells are NOT
consumed (their emptiness carries chosen structure). Sole-block documents keep
the paragraph — it becomes the paragraph after the new block.

Mechanism (no replace op, no backend emptiness-sniffing): at COMMIT time the
frontend deletes the paragraph as an ordinary tracked prose edit (the same
delete-block op a backspace emits), flushes the block-sync so Go's shadow
applies the delete first, then sends create-block at the freed index — two
existing primitives, run in order on the container's one call chain (a call to
Go for a container runs only after the one before it has settled). Capture-time never consumes: a
cancelled dialog must not eat the blank line (known gap: the async image-upload
dialog path commits outside the editor and does not consume — acceptable).

A paste or drop instead PEEKS the anchor and consumes it only once Go confirms a
block, in the same transaction that places the block, so one undo removes the
block and restores the blank line however late the block arrives after the
confirmation. A block already in the document at confirmation consumes it then.

**The Assets tab's Insert** is a `place` paste of the asset's entries (matched
like `smart`, never marked a smart paste) placed by this rule at the caret,
with one difference: when the editor has not held focus since it mounted there
is no caret, and the asset is placed at the end of the document. Every asset can
be placed, an image and any other file alike, and a placement never writes bytes
into its own document:

- An asset held by a block whose kind places its held assets (a smart-image for
  an image, a reference for any other file) is sent as that block's view. The
  placed block names the same file and carries that block's description, where
  a paste of the block would copy the file under a new key.
- Any other asset is sent as its absolute address. An image is adopted by a
  smart-image; any other file is adopted by a reference whose face (title,
  type, size, excerpt) is read from the stored bytes, within the attachment
  size ceiling. The same address pasted as text stays text.

## Undo and redo of blocks

`Mod+Z` and `Mod+Shift+Z` change the top-level block list in place, as any edit
does, and the block-sync states the result to Go the same way whatever the
kind: a block the step shows again is created at its place, a block it takes
away is deleted, and a block whose kind it changes (the undo or redo of a
transform) is replaced. Go puts back the block exactly as it stored it when the
block left the document — attrs the editor does not hold, aliases and job status
included — so a saved file matches what the editor shows, and a block that had
finished its job does not run it again. A block Go created and the editor
placed is never stated back. The undo history lives as long as the tab's
editor: switching to another tab or closing the note discards it.

## Converting a prose link (decided 2026-07-27, #67)

A link is ordinary markdown, so it is a **mark over a text range**, not a block:
it has no id, and its enclosing block is the whole paragraph. Right-clicking one
offers the same Convert items every other source gets (smart-card, web-clip —
one discovery path, `detectAndAppendExtractions`), but the in-place block
TRANSFORM those offers normally mean would replace the paragraph and destroy the
sentence around the link. The playback for a **range source** is instead, uniform
for every target kind:

> Remove the link's own range from the prose, place the new block **after** that
> paragraph, and drop the paragraph if the delete left it empty.

- Link alone in its paragraph (the common case after a URL paste) → behaviourally
  identical to the block Transform: the paragraph goes, the block takes its slot,
  no blank line left behind.
- Link mid-sentence → the link is consumed, the block lands below, the sentence
  survives with a gap where the link was.

Mechanism — **no new server operation**: the two deletes are ordinary TRACKED
prose edits (the same undo sanctity as the empty-paragraph consume above), the
block-sync is flushed so Go's shadow applies them before the create, which runs
after them on the container's call chain, and the create is the existing additive `extract` at the freed
index. `NoteEditor.extract` owns it (`sourceRange` ⇒ `#consumeSourceRange`);
the MENU keeps the user-facing verb it was offered ("Convert to …") — which wire
op carries it is not the user's concern. This is the frontend twin of Go's
`SupportedActions.asAdditive` demotion for a source nested inside a composite.

The link's ContentEntry views MUST include `text/html` (`<a href>`): a rendered
link's plain text is the label alone, so a text/plain-only entry set carries no
URL and every processor declines — zero offers, silently.

## Converting a node inside a multi-node prose block (#336)

A native block node (a fence, an image) inside a multi-node prose block — a
`proseGroup`, as a markdown document loaded from disk is held — has no id of its
own, so the menu names the enclosing block. Converting it first **lifts the node
to a top-level block**: the holder is replaced in place by the part before the
node (keeping the holder's id), the node (a new id) and the part after (a new id),
an empty part dropped. The lift is one TRACKED prose edit, flushed before the
transform, and the transform names the lifted node, so only it is replaced. The
transform is sent only once the container holds the lifted node (Go's echo of its
create, a round trip after the flush; Go refuses a call naming a block it does
not hold); if that echo never comes, no transform is sent and the split
stays. Undo is two steps: the conversion, then the split. `NoteEditor.extract`
owns it (`sourcePos` ⇒ `#liftToBlock`, then `#whenHeld`).

## Copy and cut matrix

Copy and cut are served by the interaction-policy extension in ONE place — no
kind declares anything here, and there is no clipboard handler anywhere else.
That is about the copy and cut GESTURE: Mod+C, Mod+X and the menu's Copy / Cut.
The menu items, the editor menu's and the ai-block node menu's alike, run
`document.execCommand('copy' | 'cut')` on the editor's selection (the ai-block's
first selects its node), so the real ClipboardEvent reaches the same handler and
the clipboard is the keyboard's, view for view.
A kind may still offer a **named verb** that writes the clipboard — `Copy Link`,
`Copy URL`, and `Copy source` on code and diagram (an ink lens's `Copy page` and
smart-image's `Copy Image` write a PNG the same way) — and those are not a second
mechanism: each writes one `text/plain` payload it names in its own label, picks
no views and reads no selection. `Copy source` takes the block's inner text
alone, no fence and no language line, and survives `readOnly`, because it
mutates nothing.

What a PM selection MEANS decides the views: a range covering only part of a
block's content names exactly those characters and no view of the block; a
range covering a block whole (or a NodeSelection of it) names the whole block. Atoms (smart-card,
reference, smart-image) never have a partial range — a NodeSelection is the
only selection they can hold — so they always read as whole-block. **Cut is
the copy plus a delete of what the copy took, dispatched as an ordinary
transaction** — no kind has a cut rule of its own. Read-only text survives a
cut because `readOnlyText`'s `filterTransaction` wall refuses the delete, not
because anything in the clipboard path knows about it.

A block whose content HOSTS BLOCKS is a CONTAINER, and its content is a list of
blocks exactly as the document top level is. A range lying inside one therefore
names its ELEMENTS, not the container: each covered element is composed as a
block in its own right, by the same rules as a top-level node. Whether a kind is
a container is read off the schema — its content admits the `sieveBlock` group
ANYWHERE, not merely in its first position, so a kind declaring a caption before
its blocks is one too — and declaring that content is the whole declaration. Only
`ai-block` is one today.

| Selection | Result |
|---|---|
| Partial PM range inside a LEAF block's content (code, diagram, log, prose, web-clip — any non-atom, non-container kind) | text/plain + text/html are the selected CHARACTERS, and NOTHING else: no `sieve/slice`, no `sieve/<kind>`. For a native prose node (a paragraph, a list, a `codeBlock`), text/html is ProseMirror's clipboard serialization of the covered slice (`view.serializeForClipboard`), structure and marks kept, with its `data-pm-slice` open depth; for a sieve kind it is the escaped characters. A paste reads them as it reads the same text copied from any other application — prose, or a block where smart paste is confident (R-3). NEVER deferred to native PM copy — a slice inside a `defining`/`code` block re-wraps the whole node, so native copied everything. |
| A range over several blocks, some covered only in part | When NO block is covered whole, it is characters only: text/plain + text/html, no `sieve/slice`, so the paste is ProseMirror's own (inline at the caret, a code block as one). Otherwise one `sieve/slice` item per block. A block covered whole carries its own views; a block covered in part carries its characters as PROSE (`sieve/prose` + text/plain: a prose node cut to the range, or a paragraph of another kind's covered characters), never a view of the block it was cut from. |
| Partial PM range inside a CONTAINER's content (ai-block) | Each covered ELEMENT is composed by the rows above, one per ProseMirror node of the body (an answer's prose element renders as several — a `<p>`, a `<pre>` for its fence). Its text/html is each element's own text/html in order, a prose element's being ProseMirror's clipboard serialization of the slice of it covered, structure and marks kept; the first element's `data-pm-slice` governs a native paste. An element is covered whole when the range covers the element itself OR all of its text: a text position cannot lie between two elements, so a range over the answer (Mod+A inside it) starts or ends at the edge of the text of the first or last element that holds text, and that element is still covered whole. A range starting or ending part-way through an element's text covers it in part. When some element is covered whole there is one `sieve/slice` item per element — whole is its own kind, in part is its characters as prose — and the container contributes no item of its own, so a paste rebuilds the elements, not the container. The text/plain of a structured element covered whole is the element as the container shows it (an answer's: its source fenced by its kind), for a FOREIGN application. When none is, it is characters only, as above. |
| A highlight in a block's READ-ONLY region (contentEditable=false DOM PM cannot track — the ai-block question title, the log Explore table) | text/plain + text/html follow the highlight. The highlight names the whole block only when its text IS the block's whole text view; otherwise it is part of the block, and the rows above apply. A container is NOT descended into, because a highlight PM cannot track names no range to pick elements by. PM's own selection stays on whatever block last held the caret, so where PM's selection is elsewhere the visited range is re-targeted onto the highlighted block (`BlockSelection.blockRange`). A CUT here still writes the clipboard, but removes nothing — the highlight is real selected content that is simply not PM's to delete. |
| A highlight PM DOES own, spanning more than one block or element | Each block's text views follow the DOCUMENT range, so each contributes its own covered characters exactly once. The DOM highlight is read only where PM owns no position for it — `contentEditable=false` DOM, and the whole highlight confined to one such region (`BlockSelection.unownedText`). Read off the DOM anywhere else, one highlight reports itself in full for the first block and every later block adds its share again. |
| Single whole sieve block (gutter / NodeSelection) | text/plain + text/html + `sieve/slice` + `sieve/<kind>` + renderer custom views |
| Gutter block-range | `sieve/slice` = ordered ContentEntry sets, one per block |
| Smart-image node selection | a whole sieve block like any other: text/plain + text/html + `sieve/slice` + `sieve/smart-image` (with `context.container`), so an in-app paste copies the asset verbatim with its name and description. A PNG bitmap for OTHER applications is the block's context-menu **Copy Image** (`renderers/copy-image.js`), never Ctrl/Cmd+C — WebKit accepts only `image/png` there, so any other type is re-encoded, an SVG without an intrinsic size at 1024px wide. |
| Collapsed caret, no live DOM highlight | COPY still composes the caret's block, as above. CUT is NOT handled — a collapsed PM selection with nothing highlighted names no content to take, so the handler declines and native ProseMirror cut serves it (a no-op, as it always was on an empty selection). The user's existing clipboard is left untouched. |
| Pure prose | deferred to native ProseMirror copy/cut |

**text/plain is readable plain text with its structure kept** (R-5), rendered in
ONE place, `ClipboardText` (`lens/document-editor/clipboard-text.js`): the policy
plugin's `clipboardTextSerializer` for native copy, and every text view
`ClipboardSlice` composes. Table rows are separated by a newline and cells by a
tab (a cell selection: only the selected cells); a list item carries `- `, `1. `
(numbered from the list's start) or `- [x] ` / `- [ ] `, a nested list two spaces
in per level; a hard break is a newline; blocks are separated by one blank line;
marks and links are their text; a code block is its source. A sieve block covered
whole is its kind's own `text/plain` view, else its content, else the address its
`text/uri-list` view names, and never the chrome its node view draws (gutter
number, handle, badge). The surface switches TipTap's core
`clipboardTextSerializer` off (`enableCoreExtensions`): it is a priority-100
plugin, and would answer before the policy's.

## Paste matrix

| Target | Content | Outcome |
|---|---|---|
| Prose | URL / HTML / image / matchable | silent smart conversion (Go FirstPasteMatch) — by design |
| Prose | `text/html` | a smart-image only when the html IS one image: a single `<img>` with an image URL, alone or wrapped in elements holding no text (a browser's Copy image). Html holding text, or more than one image, is declined and pasted natively as prose with its marks, a `<pre>` as a native `codeBlock`. In that native paste every remote image (an `http(s)` src) becomes a link to its URL labelled with its alt text or the URL, and one already inside a link becomes its alt text (`transformPastedHTML`), because a native paste stores no asset; an image Sieve serves itself (`data:`, its own routes) stays an image. |
| Prose | anything Go declines (outcome `none`) | ProseMirror's own paste of the ORIGINAL clipboard, as an unclaimed Ctrl+V: the text/html view when there is one (`view.pasteHTML`), so a copied slice keeps its open depth and context (a word lands inline, a list item or task item stays one, a blockquote stays a blockquote); otherwise the text as an ordinary text paste, through the view's `clipboardTextParser`, so markdown source renders and `->` stays `->`. Never `insertContent`. The context-menu Paste, the Link rung and a failed round-trip replay the same way. The literal paste is Paste as plain text's (below). |
| Prose | markdown-shaped prose (a `> ` quote line, `**bold**`, a heading, an inline code span), or anything shorter than 30 characters | never a code block: markdown is evidence of prose, and smart paste claims code only when it is at least as certain as language guessing (`minSourceLength`) |
| Table cell (`tableCell` / `tableHeader`) | anything, `sieve/slice` included | native ProseMirror paste into the cell (prosemirror-tables merges a copied cell as its contents, never a nested table). Smart paste and the context-menu Paste step aside, so no block is ever created outside the cell the caret is in. One exception, for Mod+V and the context-menu Paste alike: a `text/plain` that is a single bare `http(s)` URL once trimmed (no whitespace inside) is pasted as one link (`ProseLink.pasteURL`) whose text and href are the URL, replacing the selection and leaving the characters around it untouched; a URL among other text is text. TipTap's Link paste rules are switched off everywhere, so no paste derives a link from the text it inserted. "Anywhere" below means anywhere but a cell. |
| Anywhere | the context-menu **Paste** | a TEXT paste: the clipboard's `text/plain`, and its `text/html` where `navigator.clipboard.read()` offers it (no engine exposes a custom type there, and `execCommand('paste')` is refused by the webview), down the same smart path as a Mod+V holding only those views, then ProseMirror's own paste. A block is rebuilt from its `sieve/*` view by Mod+V alone. |
| Anywhere but a read-only region | **Paste as plain text** — Mod+Shift+V, or the context-menu item | the clipboard's `text/plain`, LITERAL, at the caret: no smart paste, no markdown parse, no paste rule. One paragraph per line, the first and last joining the caret's paragraph; in a code block or a table cell, inside it. The transaction carries `paste` but not `uiEvent: 'paste'`, which is what TipTap's paste rules (`**b**` → bold) run on. The chord arms a one-shot flag and is left to the browser: the paste event the engine delivers for it is consumed and its text/plain pasted; with no paste event within 250 ms the clipboard is read through `navigator.clipboard.readText()`. |
| Raw-text block (code/diagram-edit) | anything | literal text (PM `code: true` on the node — NOT a policy read; the old `rawText` flag claimed this and never implemented it) |
| Anywhere | `sieve/slice` (>1) | Go paste-slice reconstructs blocks — whether `getData` answers it or WebKitGTK delivers it only among the clipboard's string items |
| Anywhere | `sieve/<kind>` (a single block) | The kind's own processor rebuilds it from that view (`FirstPasteMatch` pass 1), never by detecting what its text looks like. The copy is a NEW block: a kind whose job OUTPUT is its own — a diagram's render, a smart-card's fetched image — drops that output so the copy produces its own, rather than reading an asset stored under the original block's id. |
| Anywhere | ```` ```ai-block ```` fence | ai-block re-import |
| Anywhere | a `text/uri-list` of `file:` URIs (a file-manager COPY) | A `native-clipboard` paste: Go reads the OS clipboard itself, at the CARET index. A paste never reads a file a pasted text view names, and never takes the drop bucket. |
| Anywhere | **nothing at all** (see below) | `native-clipboard`: Go reads the OS clipboard itself. |
| Read-only region: a body inside a kind declaring `readOnlyText` or `caretStop: true` (log, web-clip, ai-block) | anything | consumed by the region's node view; Go is never asked. |
| A smart-pasted block | **Undo Smart Paste** (its context menu) | the pasted text back verbatim, as one prose paragraph in the block's place: a hard break per line, a blank line kept as an empty line, every markdown-significant character escaped so nothing is read as markdown (`__init__` stays `__init__`), and indentation and runs of spaces kept as no-break spaces (a tab as four). |
| Anywhere | HTML carrying `data-id` / `data-block-id` | the identity markers are stripped before the parse (`transformPastedHTML`): ids are minted, never copied, so a pasted block or paragraph gets a fresh id and its source keeps its own. |

### The empty clipboard (2026-08-21, #87)

WebKitGTK delivers a paste event whose `DataTransfer` **exists and is completely
empty** — no types, no items, no files — for a screenshot copied by an ordinary
desktop tool, while any normal GTK process reads the same offer fine. Nothing the
page can do salvages that, so **the emptiness is the signal**: the surface claims
the gesture, peeks the caret index, and sends a `native-clipboard` paste carrying
no clipboard at all. Go reads the OS clipboard natively (GTK, in the UI process,
outside the webview's sandboxed proxy) and probes it in one order — a raster
image first, then a file-copy's uri-list — feeding whichever it finds to the
pipeline that already exists.

"Empty" is judged conservatively: a transfer that answers `getData` while
exposing no `types` still HAS content and takes the ordinary pipeline. Only a
genuinely empty offer routes natively, and a clipboard the server makes nothing
of answers `none` — leaving the caret's blank line where it was, with nothing to
replay, because the page never held the content.

## Drop matrix (revised 2026-08-21, #86)

External drops have ONE mechanism on every platform, and it is the same ethos
as the empty-clipboard paste (#87): the gesture pages the backend. The page's
own view of a drop is NEVER consulted — WebKitGTK starves it and every source
app starves it differently (measured 2026-08-21: Dolphin leaves one readable
lens with the URI as a style-only anchor's text, VSCode a dialect the page
cannot see at all, and async reads land after the store is emptied). Instead
the window takes a file drop natively: the app (`App.filesDropped`, on Wails'
`WindowFilesDropped`) puts its paths in the native drop bucket
(`nativedrop.Default`) and tells the page `app:files-dropped` with the point it
landed at, which the workspace hands to the active editor's `placeFileDrop`.
The surface resolves that point to an index exactly as it resolves a DOM
drop's, takes the drop cursor down, and makes a `native-drop` paste carrying
ONLY the index: "there was a drop at this position — take it from the bucket
and place it here". With WebKitGTK 6 the page never receives the DOM `drop` of
a file drag at all. Where a platform delivers it as well, a DOM drop whose
`DataTransfer` carries `Files` is claimed and places nothing, while the editor's
host delivers file drops (`fileDropsArriveNatively`): one gesture is one
placement, and the bucket is redeemed once. Multi-file drags are one event, one
paste, several blocks in drag order.

| Drop | Outcome |
|---|---|
| Any external file drag, any source app | Claimed; placed at the point the app tells of; `native-drop` paste with the index only; **Go redeems the bucket** and ingests — one block per file, the registry picking each kind as for any paste. |
| External text or link drag | Claimed. With no file in the bucket, Go reads the files the text the page could read names — `file:` URIs and bare absolute paths, each kept only when it is a regular file on disk — and otherwise pastes that text as a paste of it would be. WebKitGTK often lets the page read nothing of these, and then nothing happens. |
| A row dragged from the Assets tab (`application/x-sieve-asset`, carrying the row's paste entries) | Claimed. While it is over the editor, an insertion line (a widget decoration) marks the top-level block boundary nearest the pointer — the half of the block under it picks before or after — and the stock drop cursor is hidden. The drop sends the row's entries as a `place` paste — matched like `smart`, sharing rather than copying a file a block already holds, and never marked a smart paste — anchored after the boundary's block; it never lands inside a block and never consumes an empty paragraph. |
| Internal PM drag (`slice`/`moved` set) | Not claimed — PM handles it natively (block reorder, moved selections). |

An external file drop's placement follows the block-insertion rule above, at
the DROP coordinate rather than the caret: the index is PEEKED (side-effect-free) before the round trip and
the empty-paragraph anchor is consumed only once Go confirms a block — a drag
naming a file this machine no longer has answers `none`, and the caret's blank
line has to survive that.

## Keyboard shortcut taxonomy (decided 2026-09-17, #39)

**NORMATIVE.** Every chord in Sieve belongs to one of four command classes, and
the class decides the modifier. Two of the classes are **inherited** — their
chords arrive with the platform or with ProseMirror/TipTap, so Sieve conforms to
them and mints no new command in them:

| Class | Who owns the chord | Modifier |
|---|---|---|
| 1. File / OS verbs (New, Save, Close, Find, Quit, Settings, text size) | the platform | bare `Mod` |
| 4. Editor verbs (bold, italic, undo, lists, headings, link) | ProseMirror / TipTap | bare `Mod`, `Mod+Shift+{Z,7,8,9,B}`, `Mod+Alt+1–6` |
| 2. View / appearance — how things look, what is shown | Sieve | **`Mod+Alt`** |
| 3. Generate — AI and insertion, anything that changes what the document *says* | Sieve | **`Mod+Shift`** |

**The rule, in one line: if Sieve invented the command, it is never on bare
`Mod`.** Bare `Mod` means "you already know this chord from somewhere else."

**Sub-rule: `Shift` on an inherited `Mod` chord is that chord's variant or
reverse, and stays inherited** — `Mod+Shift+Z` redo, `Mod+Shift+G` find previous,
`Mod+Shift+F` find in notes, `Mod+Shift+O` open library, `Mod+Shift+N` new chat
(the variant of `Mod+N`, new note). This is what lets
`Mod+Shift` be the generate tier without an exception list.

**`Mod+Shift+Alt` is the reserved fourth pattern and is empty.** A command that
fits none of the three tiers goes there, and the command is probably wrong.

### Placing a new chord — four questions, in order

1. Does this command exist in other apps, or does PM/TipTap already bind it?
   → their chord, bare `Mod`. Stop.
2. Does it change what the document *says*? → **`Mod+Shift`**.
3. Does it change how things *look* or what is shown? → **`Mod+Alt`**.
4. None of the three → `Mod+Shift+Alt`, and question the command.

### Which modifier patterns exist at all

A native menu accelerator is evaluated **before** the webview sees the key on
every platform (Linux: a window-level `GtkAccelGroup`, `gtk_window_activate_key`
before `gtk_window_propagate_key_event`; macOS: `NSMenu performKeyEquivalent:`
before the responder chain; Windows: `TranslateAccelerator` before
`TranslateMessage`). **Binding a chord therefore does not add a gesture, it
removes that keystroke from typing** — which is the constraint that prunes the
space, not the OS's own grabs.

For a **printable base key** (a letter, digit or punctuation mark), `Mod` is the
only modifier that lifts the keystroke out of the text stream on all three
platforms:

| Pattern | Verdict |
|---|---|
| `Mod+CHAR`, `Mod+Shift+CHAR`, `Mod+Alt+CHAR` | available — the three tiers above |
| `Shift+CHAR` | **never**: `Shift+B` *is* `B`; the user could no longer type a capital |
| `Alt+CHAR` | **never**: macOS Option is the character layer (`Option+e/i/u/n/\`` are dead keys, `Option+c/p/v/5` give `ç π √ ∞`); Windows' mnemonic/alt-code layer |
| `Shift+Alt+CHAR` | **never**: macOS's fourth character level; Windows' input-language switcher |
| `Mod+Ctrl+CHAR` | **does not exist**: Wails' `SuperKey` is commented out and both the Linux and Windows backends map `ControlKey` and `CmdOrCtrlKey` to the same mask, so `keys.Combo(k, CmdOrCtrlKey, ControlKey)` silently *becomes* `Ctrl+k` and aliases an existing chord |

**Non-printable base keys** — `F1`–`F24`, `Escape`, `Tab`, `Enter`, `Backspace`,
`Delete`, `Home`/`End`/`PageUp`/`PageDown`, the arrows, `Space` — type nothing,
so they are available bare and with any modifier. **They are class 1 only:** bind
one only where a cross-platform convention already assigns it (`F3` find-next,
`Escape` dismiss, `Enter`/`Mod+Enter` commit, `Tab` indent). Sieve mints no new
verb on a function key; laptops hide them behind `Fn` and macOS defaults them to
brightness and volume, so a Sieve-invented command placed there is one nobody
finds.

**Growth valve.** If a tier fills, the next step is leader chords
(`Mod+<leader>` then a letter), never a fourth modifier: unbounded, and it costs
the text stream nothing. `Mod+K` is the link chord, so a leader needs another
key. Not implemented.

**Enforcement.** `TestBuildMenu_ChordTaxonomy` (`app_test.go`) walks `buildMenu`'s
whole tree against `menuTaxonomy` and fails the build when a chord is unlisted, in
the wrong tier, bound twice, or binds a printable key without `Mod`. `buildMenu`
branches on `goruntime.GOOS`, so a run covers the host platform's branch; rows are
pinned to a branch by `menuChord.only`. Editor-owned chords are bound in JS,
invisible to that test, and pinned by the editor-chord list below.

## App-Level Chords

**Ownership rule (NORMATIVE).** The native menu (`main.go` `buildMenu`) is the
**single owner** of every app-level chord. A menu item declares the accelerator
and, in its callback, **calls the component API directly**
(`window.sieveWorkspace…` — with optional-chaining guards) or runs an
`htmx.ajax` call. The `sieve:*` `CustomEvent` hop is gone for the migrated rows
(P2.C); remaining `sieve:*` events are in-page seams, not menu transport. This
is the only reliable ownership on both platforms — on macOS native menu
accelerators intercept chords **before** the webview, so any editor/DOM keydown
binding on the same chord is silently shadowed; on Linux GTK the webview sees
keys first. Owning them in the menu makes the resolution identical everywhere.

Consequences:

- The TipTap editor keymap (`extensions.js`) may bind **only caret-contextual
  chords the menu does not claim** (currently `Mod+Shift+X` Explain —
  `Mod+Shift+A` Ask LEFT the editor keymap in P4.E, see below; no menu item
  exists for either).
- **Document-level DOM `keydown` shortcut listeners are FORBIDDEN.** Insertion
  and app gestures ride the menu → event path, never a global `keydown`.
- Never bind the same chord in two places, even to the same action — the menu
  wins on Mac and the duplicate is dead weight.
- Dev-browser note: with no native menu, menu-owned chords are simply absent —
  since P2.C this includes markdown-mode `Mod+S`/`Mod+Alt+J`, whose quarantined
  transitional `keydown` listener is removed. The transitional P2.B exception
  is gone. The `Mod+Shift+A` **Ask** chord is now the ONE sanctioned document-level
  `keydown` listener: it is owned by the **AskPanel** (a Workspace child, not the
  editor), because the Ask panel is chrome that must toggle regardless of which
  editor or block has focus, and the menu deliberately does not claim the chord.
  This is the P4.E landing of the formerly-ledgered `editor.js` ask-focus router —
  the editor keymap no longer binds Ask at all (`AiShortcuts.onAsk` removed), so
  there is no double-binding; the listener is no longer transitional.

### Menu accelerator table

An item that only writes the session or the settings, and About and Quit, act in Go (`app.go`); every other item raises the `MenuCommand` event, whose `MenuVerb` the page's `MenuCommands` (`shell/menu-commands.js`) maps to the action below.

| Chord | Menu item | Action |
|---|---|---|
| Mod+N | File › New Note | `window.sieveWorkspace.newNote()`, which calls the bound `Editor.NewContainer('buffer')` and opens the buffer |
| Mod+Shift+N | File › New Chat | `window.sieveWorkspace?.newChat()`, which calls the bound `Editor.NewContainer('chat')` and opens the chat |
| Mod+S | File › Save | `window.sieveWorkspace?.activeTab?.editor?.flushSave()` |
| Mod+W | File › Close Tab | `window.sieveWorkspace.closeActiveTab()`, which calls the bound `Editor.CloseTabs` |
| (menu-click only) | File › Export › Clipboard (Markdown) | `window.sieveWorkspace?.copyDocumentAs('markdown')` |
| (menu-click only) | File › Export › Clipboard (Confluence Data Center storage) | `window.sieveWorkspace?.copyDocumentAs('confluence')` |
| (menu-click only) | File › Export › Clipboard (Confluence Cloud storage, experimental) | `window.sieveWorkspace?.copyDocumentAs('confluence-cloud')` |
| Mod+Shift+O | File › Open Library… | `LibraryActions.open()`: the bound desktop's `ChooseDirectory`, then the bound library's `OpenLibrary` |
| Mod+, | File › Settings/Preferences | open settings dialog |
| Mod+Q | File › Quit (non-Mac) | `wailsruntime.Quit` |
| Mod+Alt+S | View › Toggle Sidebar | Go: `StateService.UpdateSession`, `Session.TogglePanel` |
| Mod+Alt+I | View › Toggle Meta Panel | Go: `StateService.UpdateSession`, `Session.TogglePanel` |
| (menu-click only) | View › Toggle Line Numbers | Go: `StateService.UpdateSession`, `Session.TogglePanel` |
| Mod+Alt+M | View › Toggle Editor Mode | `window.sieveWorkspace?.activeTab?.editor?.toggleMode()` |
| Mod+F | Edit › Find › Find and Replace… (mac: Find › …) | `window.sieveWorkspace?.toggleFind()` |
| F3 (non-mac) | Edit › Find › Find Next | `window.sieveWorkspace?.findNext()` |
| Mod+G (mac) | Find › Find Next | `window.sieveWorkspace?.findNext()` |
| Shift+F3 (non-mac) | Edit › Find › Find Previous | `window.sieveWorkspace?.findPrev()` |
| Mod+Shift+G (mac) | Find › Find Previous | `window.sieveWorkspace?.findPrev()` |
| Mod+Shift+F | Edit › Find › Find in Notes… (mac: Find › …) | `window.sieveWorkspace.findInNotes()` |
| Mod+Alt+J | View › Toggle AI Blocks | `window.sieveWorkspace?.activeTab?.editor?.toggleAiBlocks()` |
| Mod+Alt+P | View › Toggle Presentation Mode | `window.sieveWorkspace?.togglePresentation()` |
| Mod+P | View › Quick Switcher | open quick-switcher dialog |
| Mod+Alt+B | View › Show Toolbar | Go: `StateService.UpdateSession`, `Session.TogglePanel` |
| Mod+= | View › Increase Editor Font | Go: `StateService.UpdateSettings`, `StepEditorScale` |
| Mod+- | View › Decrease Editor Font | Go: `StateService.UpdateSettings`, `StepEditorScale` |
| Mod+0 | View › Reset Editor Font | Go: `StateService.UpdateSettings`, `StepEditorScale` |
| Mod+Shift+M | Tools › Smart Metadata | `Workspace.fileContainer('metadata')` |
| Mod+Shift+E | Tools › Smart File | `Workspace.fileContainer('file')` |
| Mod+Shift+Return | Tools › Keep & Smart File | `Workspace.fileContainer('keep-and-file')` |
| Mod+Shift+W | Tools › Insert WebClip | `window.sieveWorkspace?.openWebClipDialog()` |
| Mod+Shift+L | Tools › Insert URL Card | `window.sieveWorkspace?.openUrlCardDialog()` |
| Mod+Shift+D | Tools › Insert Diagram | `window.sieveWorkspace?.activeTab?.editor?.createBlock('diagram', {})` |
| Mod+/ | Help › Shortcuts | open help dialog |

The two Confluence exports differ only in PlantUML diagrams. Data Center storage writes
each as the `plantuml` structured macro; Cloud storage writes each as the PlantUML Forge
app's `<ac:adf-extension>` node, with a fresh `local-id` per diagram and no
`embedded-macro-context`, since the page, space and site it names are unknown at export.

Every export writes an asset's stored address, never the route the editor serves it
through: the Markdown export writes an image as `![alt](sieve://{document}/{key})`.
Both Confluence editions write an image that is not a web (`http(s)`) image as the
text `[image: name]` in its place, where name is the alt text, else the title, else
the asset key, because a Sieve asset would need a page attachment and a clipboard
paste cannot carry one. A web image stays an image attached by URL.

Editor-owned caret chords (NOT in the menu, and NOT visible to
`TestBuildMenu_ChordTaxonomy` — this list is what pins them):

| Chord | Action | Bound in |
|---|---|---|
| Mod+Shift+X | Explain block (generate tier): the mounted lens's `explain`; a lens without one (the composer) explains nothing | `lens/extensions.js` (`AiShortcuts`) |
| Mod+K | edit/create a link | `lens/document-editor/interaction-policy.js` |
| Mod+Alt+E | expand the block into the lightbox (appearance tier) | `interaction-policy.js`, plus a render-mode diagram's own listener |
| Mod+A | select the caret's scope, escalating (see *Key matrix*) | `interaction-policy.js`, called pre-core from `wysiwyg-surface.js`; the document rung is PM's own `baseKeymap` |
| Mod+Shift+V | paste as plain text (an inherited chord: the platform's plain-paste variant of Mod+V) | `interaction-policy.js` (`PlainPasteChord`); see *Paste matrix* |

`Mod+E` is **TipTap's inline-code toggle** (the `code` mark; `codeBlock` is
disabled but the mark is not) and is not Sieve's to take. Explain held it until
#39, colliding with `toggleCode`.
(`Mod+Shift+A` Ask is NOT editor-bound — the AskPanel's document-level listener
owns it; see "Consequences" above.)

**Why find sits with the editing verbs, and why its home differs per platform.**
Find/Replace is an editing concern, not a View one (View is for what you look at,
not what you operate on). Where the Find submenu hangs is forced by a Wails
v2.12.0 limitation:

- `menu.EditMenu()` is a bare *role marker* with a nil `SubMenu` — the native
  backend expands it, so nothing can be appended to it.
- The individual role helpers (`Undo()`/`Cut()`/`Copy()`/`Paste()`/`SelectAll()`)
  **and their `Role` constants** are commented out in `pkg/menu/menuroles.go`, and
  no platform backend reads `Role` at all — so a hand-built Edit menu cannot
  supply native editing items either.

So macOS keeps the role Edit menu (native Undo/Cut/Copy/Paste) and gets **Find as
its own top-level menu** — a normal Mac text-editor idiom (Sublime Text, BBEdit).
Linux/Windows have no role Edit menu today, so they get the conventional
**Edit ▸ Find**. If a future Wails release un-comments the role items, collapse
macOS onto Edit ▸ Find too.

Each verb gets ONE row with ONE platform-appropriate accelerator: F3/Shift+F3 on
Windows/Linux, Mod+G/Mod+Shift+G on macOS (where Ctrl+G conventionally means
"go to line" on the former, so binding it there would be actively wrong). Do NOT
"restore" the other platform's chord as a second hidden row: `menu.MenuItem`
carries exactly one `Accelerator`, and `Hidden: true` short-circuits *before*
accelerator registration on all three backends (confirmed in the Wails v2
source), so a hidden duplicate silently never binds.

`FindDialog` exposes the real verbs (`next()`/`prev()`, mirroring the ↓/↑
buttons including the "n of m" refresh) via
`window.sieveWorkspace.findNext()`/`findPrev()` — when the bar is closed these
OPEN it (conventional "start searching") rather than silently advancing a hidden
search. Replace is inside the bar rather than a menu row of its own: one chord
opens the whole find-and-replace surface, as every editor's Mod+F does.
Mod+F with the bar open and the keyboard elsewhere, in the editor say, gives
the bar the keyboard with its term selected, and searches nothing again; with
the keyboard already in the bar it closes it, as Escape does.
Mod+F opens the bar only where the active container's abilities say `find`,
and the Replace row is shown only where they say `replace`: a chat is
searched and highlighted, never rewritten. The count and the order the verbs
walk are the backend's result, held by the lens's `MarkCursor`. A new search
stands on its first match (`1 of N`); a result arriving never scrolls, only
`next`/`prev` do. **The first `next` after a search shows match 1** and does not
move on, wherever match 1 is: on screen, down the page, in text that is not
showing, or on another page of a notebook. The one after goes to match 2. A
match stays shown while the results go on holding it, so typing in the document
does not ask for it again. `prev` always moves. `next` and `prev` do nothing where the container does not
offer `find`, and a bar left open does not arm such a container on a tab change.
A bar left open searches any other container the reader goes to for the term in
it, as soon as that container has loaded.

**Find searches the text a block can show**: prose, code, a log, a diagram's
script, a web clip's address, title and content, a link card's site, title,
description and address, an image's description, and a reference's title and
summary or its quote. Text that is not showing (an image description that is off,
a closed reference summary, the script of a diagram showing its picture, the
transcript of a page showing its ink) opens
while a match that `next`, `prev` or a followed search result brought the reader
to is in it, and closes when they move on. Nothing is saved and no mode changes,
and neither takes focus. A page's toggle follows: it reads `Transcript` while the
transcript is open for a match and `Page` again once the ink is back. In a notebook
the surface has already turned to the transcript, so nothing changes there. Writing in a script opened that way puts the diagram in
edit mode, the caret where it is, so it stays open; `Render` closes it.

**Replace writes prose, code and a diagram's script in a note**, a script that is
not showing included. Replace writes only a match the reader has been shown: on
one not yet brought into view it shows the match, as the first `next` does, and
writes nothing; the next Replace writes it. Replace all is not held to this. Every other kind is read and never written, as is anything
inside an AI block; a chat and a notebook offer no Replace.

**A sidebar search result found in the content** of a note, a buffer or a chat
opens it with the first match in view. Find does it: once the container has
loaded and the reader's place is restored, it is searched for the query, and the
first match is shown as `next` would show it, without stepping. An open bar takes
the query as its term and reads `1 of N`; a closed one stays closed, and the
marks go after 3 seconds. Where find has no match, the container opens where the
reader left it. An ordinary tab switch scrolls to no match.

**Library Search (`#sidebar-search-input`) navigates results from the keyboard.**
No result starts highlighted when results load. `ArrowDown` highlights the first
result, advances through `.store-search__item` rows, and wraps from last to first;
`ArrowUp` highlights the last result from unselected, steps backward, and wraps
from first to last; both scroll the active row into view. `Enter` opens the
highlighted result through the same path as a click and leaves Library Search
open; with no row highlighted, `Enter` does nothing. Typing (`input`) clears the
highlight immediately so `Enter` cannot open a stale result during the input
debounce. `Escape` closes Library Search and returns the sidebar to the library
tree. Modified chords (`Ctrl`, `Meta`, `Alt`, `Shift`) and IME composition are
ignored.

**The bar's own keys never reach the editor.** Enter (next), Shift+Enter
(previous) and Escape (close) are handled on the bar's own inputs, which live
outside `#tiptap-mount` — so nothing in this document's editor-surface rules is
involved, and the bar needs no `interactionPolicy`. A Tab chord is deliberately
left alone and passed to the browser's own focus order; it is recognised by
`keyCode === 9`, because WebKitGTK delivers Shift+Tab as `ISO_Left_Tab` and
`event.key` reads as neither 'Tab' nor a shifted one.

## Context menu (revised 2026-08-28, #118)

**A right-click is resolved to the MOUNT it happened in.** The host walks the
lenses it has mounted — the active tab's lens and the Ask panel's draft — and
claims the gesture for the one whose fixture contains the target. A lens
publishes the element it was mounted in, so the resolution names no mount and a
third arrangement needs no third listener. Inside a claimed mount the browser's
own menu is always suppressed; a sieve block raises its own menu instead and the
editor menu stands down. A lens that draws its own surface (the ink lenses) raises
its own menu the same way: its surface asks its lens with the `context-menu`
surface intent, the lens supplies the entries from its `ActionList`, and the
shell shows them through the supplied-items path — no second menu exists.

**An ELEMENT raises no menu of its own.** A sieve node living inside another
sieve block's content — the blocks an ai-block's answer is composed of, projected
into its body — has no controls of its own but one. It is a block, addressed by its own
id, but the editor's block verbs act on the blocks of the container's top-level
order, and what a person does to an element is done through the block hosting it.
A right-click on one is left to bubble, and the block HOSTING it raises the menu.
The same suppression covers the click that makes a block the selection owner. This is a
framework decision taken once, at the NodeView factory, from the node's position;
no kind opts in or out of it.

**A failed element of an answer shows one Retry.** While an element's own job has
failed, timed out or been stopped (`ERROR`, `TIMEOUT`, `STOPPED`), the view composing it places one small
Retry control with it ("This block failed." / "This block timed out." / "This block was stopped.",
then **Retry**), and takes it away once the element is no longer unfinished. Pressing it
runs that element's own job again (`RetryBlockJob` on the lens host's editor, naming the
container and the element; Go finds the element inside the block holding it). It is placed
kind-blind, by the composer (the NodeView factory here, `BlockRecordView` in the
chat), except that a kind drawing a Retry of its own (a web clip) keeps its own
and gets no second one. A question's elements are a record of what was asked and
show none, and a transcript's in a notebook show none. Beyond this and the
run-again item its section of its host's menu ends with (below), an element has
no menu, no chrome, no identity and no other verb.

**The host's menu over an element leads with that element.** When the right-click
lands on what an element of a block that hosts blocks draws — a sieve node of the
answer, or a native prose node of it, which is prose — the menu opens with a
**FROM ⟨element⟩** section (`FROM CODE`, `FROM DIAGRAM`, `FROM TEXT`), then the
host's own items, then the host's section, named for the whole block it acts on
(`FROM THE WHOLE ASK AI`: Embed in Document). The element section is the
element's own views (`sieve/<kind>` and its kind's custom views), every entry
stamped `context.parentId` = the host's id, so detection offers only additive
EXTRACTs and offers the element's OWN kind too. That offer reads **Add to
Document**: a copy of the element — a new id, the same kind and content (a
diagram's source and engine, drawn again) — created by Go and placed as an
ordinary top-level block directly after the host; the answer is untouched, undo
removes the copy and redo puts it back. The menu opens once both sections' offers have arrived,
so nothing moves under the pointer.

**A block holding its elements in its attrs is a host by the same rule.** A page in a document draws
its transcript's elements itself, and they are no nodes of the document; its node view answers which
element is drawn at the pointer (`heldElementAt`), and `NodeViewRegistry.holdsElements` reads such a
block as a host. A right-click on a diagram or the text of a page's transcript opens with that
element's section (`FROM DIAGRAM`: Extract as Image), every entry stamped with the page's id, then the
page's own items, then `FROM THE WHOLE PAGE` (Convert to Image, back to its photo). A right-click on
the page's own drawing names the page alone. An element held this way offers no run-again item.

The element section ends with the element's **run-again item**, by the one rule a
block's own menu follows, whatever its kind: the kind's own `retryItem` when it has
one, else **Retry** while the element's job failed or is stale and **Replay** once
it is `COMPLETE`; nothing while it runs. Retry and Replay run that element's own job
again (`RetryBlockJob(container, element)` on the lens host's editor); Go runs a
finished element again as it does a finished block. A host with no editor (a draft's)
offers no run-again item, to an element or to the block holding it. An element with no extraction offer but a run-again
item still gets its section, headed and holding that item alone; one with neither
gets none. Only an element of the ANSWER is named this way: a question's elements
are drawn in the host's title, outside its content, so a right-click there names the
host. The host's own `Retry` / `Replay` stays in its items and runs the host.

What the right-click landed on is decided structurally, for every kind alike. A
fence, image or link is a sub-source of its own — the unchanged FROM IMAGE / FROM
LINK section after the host's items, with no element section — only where it is
content of PROSE: inside a native prose element of the answer, or inside a prose
child of a structured element (a web clip's body). Anywhere in a structured
element's own drawing — a smart image's `<img>`, a diagram's SVG, a code or log
listing, a reference chip — names that element. A press on a structured
element's ROOT itself counts as its drawing only where the root paints (a
background or a visible border, as a code, log, diagram, web clip or card box
does); where it paints nothing — the row beside a smart image's frame — it is
empty space. Empty space of the host, that row and the answer's padding and gaps
included, gives the host's menu alone: its items, then **FROM THE WHOLE ASK AI**.
A popup command's answer raises no context menu; its blocks carry their own Add
to Document control.

**A whole ai-block is not converted.** Each consuming processor judges its
input, and asks the entries one question, `ContentEntries.Convertible`: a whole
ai-block (its own `sieve/ai-block` view among entries none of which names a
`parentId`) cannot be converted, and neither can a whole block whose entries carry
`context.readOnly: true`. Every processor but prose then declines it, so the
exchange's own section — on its chrome, or under an element — offers **Embed in
Document** alone: prose's in-place replacement of the exchange by its markdown,
which is what making a read-only record ordinary document content is. The
ai-block names no other kind. Content nested in the answer — an element, or a
fence, image or link inside its prose — carries `parentId`, is convertible, and is
offered as a copy placed after the exchange as before. No Go guard refuses an
in-place transform; the offer is the rule.

**A block of a popup answer offers Add to Document too.** A popup command's
answer is held by the command, not by a block of the document, so each of its
blocks carries its own **Add to Document** button in the popup rather than a menu.
It is the same additive extract of the block's own kind, its `sieve/<kind>` view
stamped `context.parentId` = the popup block's id, and Go builds the copy with an
id of its own. With no host block to follow, the copy lands **directly after the
top-level block the caret is in, or at the end of the document** when there is no
caret, and only in the document the command was run over while it is the active
editor. The popup's **Copy** takes the whole answer as text; Add to Document takes
one block, whole.

**What is offered follows the mount, not the mount's name.** Three gates, and
only three:

| Gate | Read | Effect |
|---|---|---|
| capability | the lens's published spec (`blocks`) | a verb that MAKES a block — Ask AI, Explain, `==` Highlight Target — is absent where none can be made |
| lens host | the lens host's `editor` (`DetectExtractions`) | Extract / Transform / Embed-in-Document are absent where the host carries no editor (a draft's) |
| data | what the caret is actually in or on | the table, fence and attachment sections appear only over their subject |

`==` is gated with Ask AI deliberately: it names an ask TARGET, so it means
nothing in a mount whose message becomes a block elsewhere.

**Submenus are one level, and one mechanism.** An entry carrying children opens a
flyout beside itself, flipped to its other side near the window edge and clamped
so its bottom never passes the window's — the main menu clamps the same way, so a
menu raised near either edge behaves identically to one raised anywhere else — and
is itself inert — it opens rather than acts.

| Key | On a parent entry | Inside the flyout |
|---|---|---|
| ArrowRight / Enter / Space | opens it and focuses the first child | — |
| ArrowDown / ArrowUp | — | moves within, wrapping at both ends |
| ArrowLeft | — | closes it, focus back on the parent |
| Escape | closes the whole menu | closes the flyout; a second one closes the menu |
| Enter, click | opens it | accepts, and the WHOLE menu closes |

**The structured sections.** A caret inside a table adds Row → (Select Row · Add
Above · Add Below · Delete Row), Column → (Select Column · Add Left · Add Right ·
Delete Column) and Delete Table. Select Row / Select Column lead their submenus
and name what the rest of the section acts on (#147, see *Table selection*). The
others are
the stock TipTap table commands, offered in every wysiwyg mount because
rearranging a table is editing and not authoring. Add Header Row joins them only
while the table has none: `toggleHeaderRow` only ever adds one, and the OFF
direction is deliberately absent, so once a header exists the entry is gone.
Delete Table replaces the generic Delete Block there: one act, one entry.

**What a table is on disk.** Its content chooses the form (#162). A table with a
header row, exactly one paragraph in every cell and no merged cells is a GFM pipe
table. Every other table — a cell holding a fence, a list, a heading, a blockquote
or a second paragraph; a merged cell; no header row — is an HTML skeleton whose
cells hold MARKDOWN, each cell's content separated from its `<td>`/`<th>` by blank
lines so that a fence stays a real fence in the file. Both forms load back as the
same one table node, and a table read in either form is rewritten in whichever the
rule then chooses. A caret inside
a fence adds Language →, whose entries are **the languages the highlighter is
registered for** (`getLowlight().listLanguages()`, never a hand-written list),
sorted, with Plain — the absence of a tag — first and a tick on the fence's
current one. It is the discoverable route to what `{fence=go` types.

**Format (#168).** A fence and a Sieve code block each offer Format beside their
Language entry, on a mount that may be written to and only while the formatting
service supports the node's language — so a language nothing can format has no
entry rather than a failing one. The formatter COMPUTES A STRING; the menu writes
it into the node's own range as one TRACKED change, so undo reverts a format like
any other edit and it reaches the server by the path that already carries typing.
A source that does not parse is reported and nothing is written.

**The draft's own two verbs.** Right-clicking on a `@Title` token that the draft
has attached offers Remove Attachment, which does exactly what the chip's ✕ does
— detaches the document and takes the token with it, because the two are one
object. The title comes from the MARK under the caret, which is drawn from the
manifest, so a mount that keeps no manifest is offered nothing without a gate to
remember. Clear Draft retires the whole draft — container, lens and undo history
— so it is styled as the destructive verb it is; the panel stays open and the
caret lands in the fresh message.

## Trigger picker (revised 2026-09-22, #74 P4/P5/P6 + #38 + #157)

**ONE picker, two hosts.** The `@`/`/` picker is a single `TriggerPopover` over a
`TriggerHost`. Both hosts are now ProseMirror carets (`ProseMirrorHost`, a
caret-anchored placement); what tells them apart is whether the mount can HOLD A
BLOCK, which is the host CLASS it is given — `BlockMakingProseMirrorHost` for a
document, the plain one for a draft. The keyboard model, the token scan, the
abandonment state machine and the scroll-into-view fix are written ONCE and are
identical in both — which is the point, and the reason a second popover was
refused. What differs is stated where it differs: the composer's half is the rest
of this section, the document's is *The same picker in the document* at the end
of it.

**Every row is the same set of columns.** A row is a left-aligned flex row of
slots — an optional icon column, the name, the description — and the widths that
make them line up (the icon gutter, the name's floor width) are declared once, by
the row constructor every provider draws through (`TriggerProvider.renderRow`).
Whether the icon column exists at all is a PROVIDER TRAIT (`providesIcons`),
declared like the two token predicates beside it and stable for the whole
interaction: a column inferred from whichever candidates a query happened to
return would shift the list sideways under a user mid-word. Where a provider
declares one, every row of that picker carries the slot — empty for an entry with
no icon — so the names stay in a column. `/` and `@` declare none and run flush
left; `{` declares one.

**A picker is a LIST or a GRID, and the provider declares which** (2026-09-22,
#157). The shape is DATA the provider states — `columns`, how many `rows` are
visible before it scrolls, and whether it carries a `hasCaption` footer
(`TriggerProvider.layout`, a `TriggerLayout`) — not a second popover and not
drawing a provider does itself. The default is the one-column list every trigger
had before there was a choice; `:` declares nine columns, eight rows and a
caption. Two rules follow from the shape and are NORMATIVE:

- **↑/↓ step by a whole ROW**, which in a one-column list is one candidate. Both
  wrap at the ends, as they always have.
- **←/→ belong to the CARET in a list and to the PICKER in a grid.** A completion
  being narrowed is still text being typed, so a one-column picker must let the
  horizontal arrows through; a grid claims them because there is another column
  to reach. The claim is read off `layout.columns > 1` and nowhere else.

**A caption names the selected candidate** for a layout that declares one: a grid
of bare glyphs cannot say what is selected, so the name goes in a sticky footer,
and the selected CELL carries its own affordance (a filled inset border) rather
than the list row's left bar. What the caption says is
`TriggerProvider.caption(candidate)` — overridable, defaulting to whichever name
the candidate already carries.

**A provider MAY require characters past its trigger before opening at all**
(`TriggerProvider.minPrefixLength`, default 0). It is a SCANNER rule: below the
floor there is no token, so nothing is searched and nothing is abandoned, and
backspacing to the bare trigger leaves the next keystroke free to open the picker.
`/` and `{` keep the floor at 0 — the bare trigger is their browse gesture — and
`:` sets it to 1, because a colon at the start of a line is punctuation far more
often than it is an emoji. **`:` therefore has no browse gesture.**

### In the composer (revised 2026-08-28, #118)

The Ask panel's message is written in a **composer mount** — the document-editor
lens over an in-memory draft — so the whole key matrix above applies inside it,
narrowed only by that mount's one claim (`Mod+Enter`) and by what a draft can
hold. Three owners intercept keys, in this order:

- **`TriggerPopover`** (`frontend/src/static/shell/trigger-popover.js`) — a
  capture-phase `keydown` on the editable root, active **only while the picker is
  open**;
- **the composer mount's claim** — `Mod+Enter` sends; a bare `ArrowUp` / `ArrowDown` recalls a
  question the current editor says was asked of it, only in an empty draft or an unedited recall (*Per-mount key claims* above);
- **`AskPanel`** (`frontend/src/static/shell/ask-panel.js`) — a bubble-phase
  `keydown` on the panel, owning `Escape` alone.

Everything else is the editing surface's, unchanged.

| Key | While the picker is open |
|---|---|
| ↓ / ↑ | move the selection by a row (wraps; scrolls the active row into view — #63) |
| ← / → | not claimed — the composer's pickers are all lists (see the layout rule above) |
| Tab | accept the selected candidate |
| Enter (no Shift, Mod held or not) | accept the selected candidate — the mount's `Mod+Enter` send claim is **not** reached, even when Mod is held |
| Escape | **abandon the token** — the picker closes and does not reopen as you type on; the panel's dismiss is **not** reached |
| Shift+Enter | falls through (newline), picker stays open |

Accept and dismiss both `stopImmediatePropagation`, which is what keeps a
completion from also sending the message.

| Key | In the composer, picker open or shut |
|---|---|
| Mod+Enter | send (picker shut) — while the picker is open, Enter of any kind accepts the candidate above instead |
| Escape | dismiss the panel |

**Two triggers, one picker.** `/` (slash commands) and `@` (document mentions)
are PROVIDERS on the one popover, not two popovers: the keyboard model, the
positioning and the dismissal are written once. A provider contributes only its
trigger character, its two token predicates, its candidate search and what
accepting does. There is no key handling in a provider.

**The token predicates** — one per side of the trigger, and the reason the scan
is a token-under-caret walk rather than a `value.startsWith()` test. Each trigger
overrides exactly one; neither is an if-branch in the scanner.

| | `acceptsBoundary` — what precedes the trigger | `acceptsPrefix` — how far the token runs past it |
|---|---|---|
| `/` | **position 0 only** — a command is a whole-line verb | *(default)* ends at the first whitespace |
| `@` | *(default)* start of text or after whitespace, so `me@example` is an address and never a mention | **spans up to 4 words / 60 chars**, never a newline |

`@` is sticky because a document is named in words: `@sprite sheet an` is still
one token narrowing towards "Sprite Sheet Analysis". `/btw hello` is a command
plus an argument, so the picker closes at the space — but moving the caret back
inside the command name (`/bt|w hello`) re-offers it, which is the one
intentional difference from the pre-#74 popover.

**Abandoning a token.** A sticky token must be able to stop, or an `@` typed in
an ordinary sentence would query on every keystroke and ambush the typist with a
picker that swallows Enter. Three things abandon the token under the caret:

- **it goes dry** — a query returns zero candidates. Nothing is lost: both
  providers narrow monotonically, so a prefix that matched nothing cannot match
  more once it grows;
- **Escape**;
- **acceptance** — otherwise the completed `@Sprite Sheet Analysis ` is itself a
  legal token that matches the candidate just accepted, and the picker reopens on
  top of its own result.

Abandonment is keyed to **(trigger index, the prefix at which it stopped)**.
Typing forward stays abandoned; backspacing to a shorter prefix re-arms it, so a
typo is recoverable. A blank prefix is never recorded — a bare `@` has asked
nothing.

The record is **forgotten when the composer clears** (`TriggerPopover.reset()`,
called from the panel's `#clearComposer`). It is keyed to an index in text that a
send has just destroyed, and a document *created* mid-session would otherwise
stay unfindable behind a prefix that went dry before it existed.

**An attachment exists only if a candidate is ACCEPTED.** `@` followed by prose
that matches nothing stays plain text: no chip, no best guess, no auto-attach.

### A quote in the draft

**A quote is a reference, and a block of the draft.** A lens raises the `quote` surface intent
carrying what was quoted: `blockId`, the block quoted, and `text`, the quoted text. The workspace
hands both to the Ask panel with the uuid of the container its active tab holds: the panel mints
one `reference` block — `uri` the absolute address of that block (`sieve://{container}/{blockId}`,
through `QuestionList.quotation`), `rel: target`, `displayAs: quote`, and the text under
`cache.quote` — and the composer mount
puts it into the draft **after the block the caret is in**, **before it when that block is an empty
paragraph** (so no empty line is left above the quote, and the paragraph is where writing goes on),
or last when the caret is in no block of the draft. The caret goes on into the block after it; when the quote is last, that is the editor's
trailing paragraph. A draft may hold several quotes, each where it was put.

**It is drawn, and it is not text.** The surface paints a `rel` reference only when it declares
`displayAs`, so a quote is drawn in the body as its renderer draws it — a blockquote of the quoted
text, plain text and never markdown, with a quiet line saying where it is from — while an attach
reference is still not drawn there and shows only as its footer chip. A quote is a whole block:
the arrows select it as one stop, Backspace or Delete on it removes it as any block of the draft is
removed, and its text cannot be edited (to quote less, select less). Double-click opens what it
quotes, seeking there the text it quotes, exactly as a quote double-clicked in a chat's thread does
(the workspace's `openAddress(uri, seek)`; the chat lens's *Taken to an exchange*). The harvest carries every quote in place, in order, with its attrs; the question as asked
draws them where they were written.

### A pasted image in the draft

**A pasted image is a smart-image block of the draft.** A paste the draft's container cannot
place (an image, or a clipboard the page reads as empty) is built by Go as a note's paste builds
it (the bound `DraftPaste`): a smart-image whose bytes are an asset of the container being asked, COMPLETE,
since no job runs on a draft. It goes into the draft where a quote would, after the block the
caret is in, several in paste order. It is a block like any other: the arrows select it as one
stop, Backspace or Delete removes it, undo puts it back, and its size can be set in the draft and
is the size the thread draws. Nothing is attached: no `@` token and no footer chip. The harvest
sends it as a smart-image element of the question, and Up recalls it as the same block. In the
thread the sent question draws it in its image row, below the bubble and outside it; a question
of images alone has no bubble.

**Only the lens says a quote happened, and a quote is not a selection.** A selection that moves,
whatever text it carries, puts nothing into the draft: the `quote` intent is the one signal, and
the panel answers it the same way whatever the container is. Raising it does not move the lens's
selection, and the panel neither reads the selection context to find the quote nor changes what
its target chip shows, so a send after a quote acts on the ordinary context.

### The chip is a view of the token (#74 P6)

**The `@Title` tokens in the message are the truth; the chips are that data
drawn.** The text is what you edit — there is no second place to edit it. The
invariant is one-way and is what makes a silent drop impossible:

> **A chip implies a token. A token does not imply a chip.**

So `@Auth Design` typed as prose and never accepted is just prose (above), while
a chip can never outlive the token it claims to represent. Reconciliation runs on
**every change to the draft**, not at send: breaking a token removes its chip the
moment it stops matching, rather than the UI claiming "attached" until send drops
the attachment with no answer and no explanation.

| Gesture | What it does |
|---|---|
| select-through-and-delete, cut, paste-over, retype | the chip goes as soon as the token stops matching |
| the chip's ✕ | deletes the `@Title` token from the message as well — the same disagreement pointing the other way — and **forgets the document** (below) |
| undo, or retyping the title | **re-attaches** *unless the document was ✕'d*: matching is on exact title text, and every candidate accepted since the composer was last cleared is retained, so the chip comes back with its token |

**The ✕ forgets; editing the text does not.** Both gestures remove the chip and
its token and differ only in INTENT, which is the whole difference. ✕ means "I do
not want this attached", so it is final: its document leaves the retained pool and
writing that title again later — `as @Auth Design says…` — is ordinary prose, not
a silent re-attach of what the user just refused. A text edit means "I am editing
my sentence", so its document stays pooled and the token coming back re-attaches
it. A ✕'d document returns the normal way: accept it from the `@` picker again.
Forgetting is per-URI, never per-title — with two "Notes" attached, ✕ on one cuts
only its token and leaves the survivor resolving to the other document.

Two more consequences worth naming:

- **A send forgets everything.** `clear()` empties the retained pool, so a title
  typed after a send is prose, not a resurrected attachment.
- **The pool is insertion-ordered**, and that order is the order tokens are
  handed out in. With two attachments sharing a title (`@Notes and @Notes`), ✕ on
  one takes exactly its own token and leaves the survivor resolving to the other
  document; accepting a document again puts it at the back, so it pairs with the
  token just written for it.

### The header shows the subject; the footer shows the context (#74)

**The panel header is a view of the composer text**, derived on the same change
event and for the same reason as the chips: a label set when the panel opened
goes on claiming "Ask About Document" over a `/btw` the user has already typed.
You are not asking *about* the target there — you are invoking a command that
merely receives it.

| Composer text | Header |
|---|---|
| anything that is not a known command | `Ask About <target label>` (or `Ask Follow-up`) — unchanged |
| an **exact** match against a known command, args or not (`/btw`, `/btw what did I miss`) | `/btw` |
| a partial or unknown slash word (`/b`, `/bt`, `/nosuch`) | the target label — **no** swap |

The exact-match rule is what stops the header flickering through `/b`, `/bt` on
the way to `/btw`; "known" is `CommandService.resolve()`, the same predicate
dispatch uses, so a header can never name a command a send would not run. It
reverts the moment the token goes — no send, no selection event required — and a
selection change never stomps it: the two are different questions.

**The target renders as a chip in the footer**, left of the attachment chips, so
that a message aimed at a command still shows what it will act on.

- **View-only.** The editor owns the selection; the panel draws it. A target chip
  has **no ✕** — the cross keeps exactly one meaning in this footer, *drop an
  attachment* — and the difference is said with the missing button and an
  outline-instead-of-fill, never with contrast.
- **Not an attachment.** It never enters the manifest or the persisted attrs, and
  a send leaves it standing: the selection outlives the message. Both are
  coordinate chips and share one appearance (`.ask-chip, .ask-target-chip`) —
  one points at another document, one at the local target.
- **One chip today.** It carries `SelectionContext.target.label`, the string the
  header used to show. A chip **per block** of a multi-block selection is
  deliberately *not* shipped: `blockIds` are ids and `blockKind` is the primary
  block only, so per-block labels would need a new per-block noun rule, a new
  `SelectionContext` field and a ruling on whether label churn belongs in the
  meaningful diff — and `blockIds` is the selection SPAN, not the target extent,
  so a caret in flowing text (target: the whole document) would chip the one
  paragraph it sits in and misdescribe what a send does. Tracked separately.

### The same picker in the document (#38)

The editor hosts the SAME popover, with three triggers: `@` (mention a document),
`{` (insert a block, #91) and `:` (insert an emoji, #157). `/` is a composer verb
— a slash command runs against the message being written, and a document has no
message.

**`:` inserts an EMOJI.** Its boundary is the trigger default, so `Note: this`,
`10:30` and `https://x` are literal colons; it opens only once a character
follows (above), and never on a bare `:`. It is drawn as a nine-wide grid of
glyphs with the selected one named underneath, filtered on a curated table of
names and keywords — the old-school sequences are keywords in that table, so `:)`
and `:D` narrow to their face and Enter inserts it. Accepting one is a plain text
completion: the glyph is a character in prose, and no block is made.

**Where the picker's keys sit in the precedence order.** The popover binds
`keydown` in the CAPTURE phase on `view.dom`. ProseMirror installs exactly one
BUBBLE-phase listener on that same element and dispatches every keymap from
inside it — core, the pre-core `editorProps` Enter family, and the priority-50
interaction-policy backstop alike. A capture listener on the same element
therefore runs first, and the popover's `preventDefault()` +
`stopImmediatePropagation()` mean ProseMirror never sees the key at all. So the
picker's claim on the keyboard is a PRECEDENCE fact, not a policy flag, and no
kind declares anything for it.

| Key | While the picker is open in the editor |
|---|---|
| ↓ / ↑ | move the selection by a ROW — the caret does not move, and no block's arrow behaviour (caret stops included) is reached |
| ← / → | in a GRID picker (`:`), move the selection by one cell. In a LIST picker (`@`, `{`), **not claimed** — they move the caret, and the picker follows the token |
| Tab / Shift+Tab | accept the selected candidate. Shift+Tab is matched as Tab **or** `ISO_Left_Tab` **or** keyCode 9 — WebKitGTK reports the X11 keysym where Chrome says 'Tab', and matching the name alone let Shift+Tab fall through to the policy's Tab backstop |
| Enter (no Shift) | accept — the paragraph is **not** split, and `policyEnterKeydown` is never reached |
| Shift+Enter | falls through: the universal block escape keeps its meaning even with a list up |
| Escape | **abandon the token** — the picker closes, the text is left exactly as typed, and **the block-escape behaviour behind it is not reached**. It does not merely hide: a picker the user dismissed must not reappear on the next keystroke |
| anything else | falls straight through to the editor |

A SHUT picker intercepts nothing whatsoever — every key above behaves as the
matrix at the top of this document says.

**The picker never arms where `suppressTriggers` is declared** (Policy
declaration, above), so a `@Override` — or a `:` in a Python dict literal — in a
code or diagram block is text. It is a PER-BLOCK policy, not a per-provider one,
so a new trigger inherits it.
Elsewhere the token rules are the composer's, unchanged: `@` keeps the default
boundary (so `me@example` is an address), spans up to 4 words / 60 chars, and
abandons on Escape, on going dry, and on acceptance.

**`{` runs a MACRO.** Both its token predicates are the trigger defaults: `{`
opens at the start of the text or after whitespace — so `${code` and `fn(){` are
literal braces — and the token ends at the first whitespace, because a macro is
named in one word. A bare `{` lists everything, which is the browse gesture; a
prefix filters on the entry's label and its second name alike, so `co` and `code`
both reach Code.

**An entry MAY take an ARGUMENT, carried after `=` in the same token** — `{fence=go`
matches the Fence entry on `fence` and hands `go` to what it runs. `=` needs no
scanner change: it is not whitespace, so it already passes the token's default
`acceptsPrefix`, and MATCHING is unaffected — only the text before `=` (the
HEAD) is compared against an entry's label/name, so `{fen=go` and `{f=go`
(while unambiguous) reach Fence exactly as `{fen`/`{f` would with no argument at
all. The argument is read off the TOKEN at accept time, not off the candidate
that matched it, so it survives a partial-head match undamaged. `{fence` with
no `=` at all carries no argument (`undefined`); `{fence=` with nothing after
the separator carries an empty one — an entry that ignores the argument (every
entry but Fence and Now, today) is unaffected either way.

**THE SEPARATOR MAY NEVER BE A TRIGGER CHARACTER** (revised 2026-09-22, #157 —
it was `:` until `:` became the emoji trigger). The scan stops at the trigger
character NEAREST the caret whatever that provider then answers, so a separator
that is also a trigger claims the scan from inside this token, fails its own
boundary test on the letter before it, and closes the `{` picker in the middle of
its own argument.

**MACROS ARE TO THE FRONTEND WHAT COMMANDS ARE TO THE BACKEND.** A command is a
backend verb: declared in Go beside the logic it runs, enumerated to clients,
dispatched over the wire. A macro is a frontend verb: declared beside the
capability it fronts, enumerated to whatever renders verbs, invoked with the
caret's token. A new verb picks its side by WHERE ITS LOGIC HAPPENS — mutating
domain state is a command, driving a frontend capability (a dialog, native
editing) is a macro.

The picker offers three kinds of entry, each declared where its capability lives:

| Entry | Declared by | Accepting it |
|---|---|---|
| Code, Diagram, Log | the renderer class, as `static insertSpec()` | the token is deleted and the server creates an empty block of that kind |
| Web Clip | the document lens (`NoteEditor.insertVerbs`), its own `insertWebClip`, which owns the URL dialog | the token is deleted, then the dialog opens |
| Attach File | the document lens (`NoteEditor.insertVerbs`), its own `attachFile` — the verb its toolbar button runs | the token is deleted, then the anchor is captured and the host's `desktop.PickFile` opens the native file chooser; the chosen file is pasted through the lens's paste, on its host's editor, after the anchor, and the paste pipeline decides the block |
| Table, Quote, Divider | the WYSIWYG surface, as class-level presets — the toolbar's native insert group, offered through a second door | the token is deleted, then the surface runs the toolbar's own command (`insertTable`, `toggleBlockquote`, `setHorizontalRule`) |
| Slide marker | the WYSIWYG surface, a class-level preset (`{slide`) | the token is deleted, then the surface inserts a `slideMarker` node at the caret |
| Fence | the WYSIWYG surface, as a class-level preset — a NATIVE code block, distinct from the Sieve Code block above it | the token is deleted, then the surface runs `setCodeBlock`, tagged with the token's argument as `language` when one was typed (`{fence=go`), untagged otherwise |
| Now | the workspace, as a `TextMacro` formatted by `NowStamp`; requires `markdown`, so it is offered wherever Table is | the token is replaced by the current moment as text, local time, caret directly after: the locale's short date for `{now`, `{now=d` or an unknown argument (`04/12/2026` in `en-IE`), `HH:MM` for `{now=t`, `HH:MM on <date>` for `{now=dt`. The clock is read on acceptance |

The BLOCK KINDS offered are the ones a keystroke can make out of nothing. Every
other kind is born another way — prose is typed, `ai-block` comes from Ask,
`reference` from `@`, the smart kinds from a paste, `command-result` from a
command — and declares no insert. A kind is in the list because its RENDERER
CLASS declares a `static insertSpec()`
(`frontend/src/static/renderers/block-kinds.js`, `listInsertableKinds`), so the
declaration sits with the class rather than in a table that can drift from it.

Nothing REGISTERS with the picker. The workspace composes its catalog once
(`shell/macro-catalog.js`), a surface declares its presets at class level, and
each mount READS both — so two mounts of the same surface can never double an
entry.

**Accepting makes a BLOCK, not text.** This is the one behaviour that genuinely
differs between the two hosts, and it differs because the hosts do: a draft mints
no blocks, so the composer echoes `@Title` and draws a chip beside it; a document
does, so the token is deleted and a block takes its place —
a `reference` carrying the `uri` for `@`, an empty block of the named kind for a
`{` kind entry, created with NO index and NO anchor because the editor owns all
id→index math. There is no `@Title` text left behind to reconcile — the chip in
the document IS the reference.

A `{` insert starts the block on the server's own defaults (`InitAttrs`): the
picker sends no attrs, so language detection, status, timestamps and a
source-less diagram's edit mode are all settled backend-side, as they are for
every other create.

**THE TOKEN GOES FIRST, ALWAYS.** For a kind entry the deletion and the create
are one host boundary (delete, flush, create). For a verb entry the deletion is
its own tracked edit and lands BEFORE the verb runs — because the verb may be a
dialog the user then dismisses, and a dismissal must leave the line clean rather
than a stranded `{web`. A verb creates nothing itself: whatever it opens owns
that.

**Where it lands is the ordinary rule, not a new one**: the caret is left where
the token was, so a line the token had to itself becomes the block, and a line
with prose still on it puts the block on the next one (Block insertion
placement, above). A Table is inserted by ProseMirror at that same caret and is
synced back by the block-sync spine like anything else typed — no server create.

### Gestures on a block chip (#38)

| Gesture | On a `reference` block | On the ai-block's FOOTER chip |
|---|---|---|
| single click | selects the block, like any other block | opens the coordinate |
| double click | opens: a `uri` opens its container, a `src` reveals the file where it lives | — |

The footer row is the only chip site an ai-block has: the documents its question
attached. The question itself draws no chip — a reference it names is either one
of those attachments or a target, and a target is POINTING, which is shown by
the lineage affordances on the block it points at rather than by a mark inside
the question.

The two columns differ deliberately and it is recorded here so it does not later
read as an accident. A block sits in the editing flow, so a single click must
place the caret and select it exactly as it would for any other block — which
leaves double click for opening. The footer chip is NOT in that flow (there is
no caret in it and nothing to select), so single click can mean open there
without ambiguity.

Reading the asset is the chevron's job rather than double click's: expanding
shows the summary, and for a text asset a preview. The open gesture is an INTENT
the renderer emits, never a call to a mechanism — the desktop build answers it by
revealing in the OS file manager, and a hosted build answers it differently
without reopening the contract.

## Slide markers and Presentation Mode (decided 2026-10-23, #178)

A **slide marker** is a block-level prose atom, `slideMarker`, written to markdown
as `<!-- SLIDE MARKER -->` (read leniently: `<!-- slide -->`, any case and
spacing). It is a native prose node, so it owns a block id and saves as its own
prose span; Go sees an HTML comment and nothing more. While editing it draws as a
dashed rule labelled `slide N`, N being the slide it starts as Presentation Mode's
counter numbers it; a marker that starts no counted slide (nested, or before an
empty slide) is labelled `slide` alone.

| Gesture | Result |
|---|---|
| `{slide` + accept | inserts a marker at the caret and leaves the caret on the line below it — the next textblock, or a new paragraph when none follows — never on the marker |
| Click / vertical arrow onto a marker (editing) | NodeSelects it, as for a horizontal rule |
| Backspace / Delete with the marker selected, or across it | removes it, as for a horizontal rule — no key handling of its own |
| Markdown mode | the comment is typed by hand; it becomes a marker on the flip back |

**Presentation Mode** (View › Toggle Presentation Mode, Mod+Alt+P) is a view state of
the WYSIWYG surface, not an editor mode. While presenting, only the slide holding
the caret is drawn, in larger type, and the document stays editable. A slide runs
from just after one marker to the next; whatever precedes the first marker is the
first slide. The slide is derived from `selection.head` on every state and stored
nowhere, so any caret move that crosses a marker — arrows, click, find, undo —
changes the slide. Turning it on from markdown mode flips to WYSIWYG first. In a
document with no slide markers the toggle does nothing: it neither presents nor
flips the mode. Turning it off always works.

**Hidden-marker rule.** While presenting, markers are hidden and must never hold
the selection: a NodeSelection on a marker is moved to the nearest text position
past it in the direction of travel. One ArrowDown at the end of a slide therefore
lands on the first line of the next.

**Boundary rule.** A marker is a slide boundary when it is a top-level node or a
direct child of a `proseGroup` (a prose block that parsed to several nodes: a
hand-written file opened without block handles, an embedded answer or clip). A
group holding a marker is split at it while presenting, in the view only — the
document, the block's identity and its save are untouched. A marker nested deeper,
in a list item, blockquote or table cell, is not a boundary: it keeps its editing
look and, like every marker, is hidden while presenting. Every block kind hides
and shows as one unit with its slide; a renderer must never set `display` inline
on its root, because an inline style beats the `.slide-hidden` rule.

**Chrome while presenting (#184).** Presenting belongs to the document, as markdown
mode does: the Workspace mirrors the active editor's state onto `body` as the
`presenting` class, and while it is set the sidebar, meta panel, ask panel, editor
toolbar, table toolbar, tab bar and status bar are hidden, together with their
resize handles; the left block gutter (numbers, rule and padding) goes as it does
with Toggle Line Numbers off, keyed on the editor's own `presenting` class. No session panel flag is written: a panel toggled while presenting changes
the session and stays hidden, and on exit the chrome shows whatever the session
says at that moment. Switching to a document that is not presenting brings the
chrome back; switching back hides it again. The state is recorded on the session's
tab (`set-presenting`), so a restart reopens a presented document presenting.

While presenting, the slide is centred at the presentation width (Settings › Presentation
width, `--theme-presentationMeasure`, 72ch when unset, independent of Line width), spell-check squiggles and empty-paragraph placeholders are not
drawn, and a muted `n / N` counter sits in the bottom-right corner. The counter and
slide turning count only non-empty slides: an empty slide holds no caret, so it is
skipped. Exports drop the markers where the target has no comment form: Confluence
writes none; the markdown export keeps `<!-- SLIDE MARKER -->`, which renders as nothing.

| Gesture | Result |
|---|---|
| Mod+Alt+P / View › Toggle Presentation Mode | enters or leaves Presentation Mode — the only ways out, since the tab bar is hidden; there is no Esc binding |
| Toggle in a container that is no document, or a document with no markers | nothing happens and nothing is sent |
| PageDown / Mod+ArrowDown while presenting | caret to the first position of the next slide; on the last slide, swallowed |
| PageUp / Mod+ArrowUp while presenting | caret to the first position of the previous slide; on the first slide, swallowed |
| Mod+Home / Mod+End while presenting | caret to the first position of the first / last slide; a bare Home/End still moves along the line |

## Deferred (recorded, not shipped)

- Bracket/quote auto-pairing in code blocks (`autoPair` policy flag) —
  deferred; must not fight PM input rules.
- Per-language indent width — uniform 2 until proven insufficient.
- Table row/column grips — see *Table selection*. (Mod+A escalation, the other
  half of #153, shipped with #171.)
