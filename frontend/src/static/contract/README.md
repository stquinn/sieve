# contract/ — the Lens↔Host wall

The settled facade design for issue #96 (epic comment 1694). Every type here
is a JSDoc typedef under `// @ts-check`; nothing runs at import time. This
package is a LEAF — it imports nothing, from anywhere — so both the lens side
and the host side can depend on it without depending on each other, and so the
same shapes can later cross a real process boundary (an IPC bridge) unchanged.

Registry formalization (a runtime-checked schema) is explicitly **deferred**
until the boundary crosses a process; until then `tsc --noEmit --checkJs` is
the drift-catcher.

## Model, editor, view

A provider is the MODEL of one container: what a view reads and hears. It
carries no verb that edits the container. A view edits on its host's
`editor` (`LensHost.editor`), naming the provider's uuid, and what the call
changed is in the provider's model before the call answers; the same change
reaches every view as `onChanged`, which names what changed and never who
asked. The host's editor is the bound Go `Editor`, its ordered verbs queued
per container (`shell/ordered-editor.js`); a draft's host carries the draft's
own editor, which applies a block op to the draft's model at once.

| traffic | grammar | semantics |
|---|---|---|
| reads | `get*`, `mergeOrder`, sync | answered by the follower model; frozen copies, never references |
| editor calls | `host.editor.Verb(uuid, …)` → `Promise` | Go may refuse; a view does not wait on one it only states (`EditorCall.settle`), and one whose answer it needs (a paste's decision) reads it |
| provider verbs | `requestSpellCheck`, a chat's `nameNow` / `rename` | what is not an edit of the container's blocks: spelling on or off for every document, a chat's name |

## Editing a block container

| editor verb | what it says |
|---|---|
| `ApplyOp(uuid, op)` | a block op: create (anchored, `EditorCall.anchor`), update by a delta, replace whole, delete, or the order complete |
| `Paste`, `Place`, `PasteSlice`, `Drop` | what should be made of this clipboard / placed asset / Sieve slice / drop; `AbstractEditor.paste` picks the verb by the `PastePayload`'s kind |
| `Extract(uuid, targetKind, entries, operation, blockId)` | play back an offer the editor's `DetectExtractions` produced |
| `ReplaceText(uuid, edit)` | this is what belongs where that mark points |

`ReplaceText` is the one edit whose target is not a block but a run inside
one, and it names that run the way a mark does — quote plus occurrence, never
a range. Go resolves the anchor in the block's current text, so an edit that
displaced the run costs nothing and a run since typed over is not written to
at all.

Order IS stated whole: a set-order op names every child in the order it
should be in. That is idempotent, it refuses to be half-applied, and it is the
same statement `order-changed` echoes back. A view names only the children it
paints, so it reads the whole order first from the provider's `mergeOrder`.

A paste is one `PastePayload`, a data union whose kind picks the verb. The
empty-`DataTransfer` screenshot case is `{kind:'native-clipboard'}`: data, not
a method.

## `WholeContentProvider` — the container as text

| member | what it says |
|---|---|
| `setContents(text)` | this text is the container now — re-parse it; resolves once Go has taken it |

A DOCUMENT's provider carries this extension AND the block one: the mode flip
is one lens speaking both vocabularies about one container. No other
container's provider carries it.

## Birth identity

**A block is born with its durable identity, wherever it is born.** Ids are
UUIDv7 — unique without coordination — so whoever creates a block names it.

| born in | named by | Go's role |
|---|---|---|
| Go (paste, AI, transform, extract) | `ident.New` | mints |
| a lens (prose typed into existence, a split) | `ident.mint` (`ident/`) | validates |

Validation has exactly two answers, and both are refusals rather than
corrections: the id is malformed, or the container already uses it. Silently
substituting one would leave the creator addressing a block that no longer
answers to the name it gave.

The consequence is that there is no pending identity anywhere — no transient
handle, no swap-on-ack, no correlation. A lens's node carries `data-id` from the
first keystroke, and it recognises the block's arrival by the plain id it chose.

## Red lines

1. **Interface-only.** A lens depends on the shapes here, never on a concrete
   host or model. Nothing in `contract/` names `Editor`, `Workspace`, or any
   other implementation.
2. **Serializable at the stream, copies at the reads.** Everything crossing
   the wall is JSON-shaped — it must survive `structuredClone`. No
   ProseMirror types, no DOM nodes, no live object references, in either
   direction.
3. **A view never writes to the model.** Its edits are editor calls; the
   host applies what each answered to the model, and every view reads it back
   from `onChanged` — a lens is told that A change happened, never that ITS
   change happened.
4. **Follower, never leader.** A lens never applies a structural change
   optimistically: it states the edit and draws what the model then holds.

## Files

- `container-provider.js` — the business half: `ContainerProvider` (read-only
  minimum) → `BlockContainerProvider` (adds `mergeOrder` and the spelling
  switch; its edits are the host editor's) and `WholeContentProvider` (the
  container-as-text handoff a markdown lens and the mode flip speak).
- `container-update-listener.js` — the inbound channels: `onChanged`
  (post-fold, origin-blind) and the optional `onMarksChanged`, one block's
  complete set of the host's derived text marks. `onChanged` carries nothing
  and is re-read from; `onMarksChanged` carries its answer, because marks are
  not container state there is anything to read back.
- `container-feed-listener.js` — `onFeed`, the inbound channel for what happens
  to a container that is not its state: events whose shape the container's kind
  defines, never replayed, never part of a load, safe to miss, in order. Every
  provider has `subscribeFeed`/`unsubscribeFeed`; a kind with no feed delivers
  nothing.
- `ink-container-provider.js` — `InkContainerProvider`, a Digital Note's
  provider: the read minimum plus `loadPage(pageId)` (a query: the page in the
  export shape and the seq it reflects, rejecting with `InkNoteSyncing` while
  the note has no published log) and `noteSyncing()`; its feed delivers Go's
  ink events as they came (the generated `InkEvent`, by its `InkChange`: a
  stroke added or removed above that seq, the live records, the live page).
- `chat-container-provider.js` — `ChatContainerProvider`, a chat's provider:
  the read minimum plus `getExchanges()` (every exchange, an ai-block, in
  order) and its naming (`nameNow`, `rename`). A question is asked as a new
  exchange with the `LensHost`'s `editor` (`AppendExchange`), and an
  exchange's job, like any block's, is run again and stopped there too.
- `selection-listener.js` — the one channel that flows the other way: a
  lens's selection/focus/caret advertisement, host-consumed.
- `lens-host.js` — `LensHost`, what a host hands every lens it mounts and the
  lens every renderer it draws: only what any lens may need, as six
  services. `desktop` is the bound `Desktop` service itself (a lens types it, never imports it):
  `RevealAsset`, `ExportAsset` and `PickFile` (a paste's content entry, null when cancelled, a
  rejection when Go refuses the file); `editor` is the bound `Editor` the same way, whole (every
  verb, named by its container's uuid; the verbs Go declares ordered are queued per container by
  the host, so a lens calls each as it is and none waits on another it should not, as a Stop does
  not wait on a save; what a call changed is in the provider's model before it answers), a
  draft's own editor in a draft's host (`ApplyOp` alone: a view asks whether a verb is there
  before calling it), and null where nothing edits; `tabs` opens an opaque address (`open(address, seek?)`);
  `look` is the version of
  the host's look and the `subscribe` / `unsubscribe` signal that what was
  drawn from it is stale; `ask` opens the host's Ask panel; `help` shows its
  shortcuts. `INERT_LENS_HOST` is the host of what is mounted with none, with no `editor`.
  `EditorCall` is how a view states an editor call it does not wait on (`settle`: a refusal is
  logged, never thrown at the gesture) and where a new block lands (`anchor`).
- `lens-capabilities.js` — the words a lens publishes about itself and an
  offerable entry names as its requirement: `markdown`, `mentions`,
  `commands`, `blocks`, and `ask` (the lens can be asked: `askAi` puts a
  question to it, and the exchange it starts is held in its container). A lens
  that can be asked may also offer `questionsAsked()`, the questions already
  asked in its container, oldest first, each as the element list `askAi` takes;
  a read of its provider, frozen, holding nothing.

## Package DAG

```
generated/   the bindings' models and events     → a leaf every package may import
contract/    the wall                             → imports generated models only
container/   host data plane: ContainerModel, ProviderAdapter, DocumentService
                                                   → imports contract, generated
renderers/   PM-free block look-and-feel          → imports contract, generated
lens/        the lenses and their surfaces        → imports contract, renderers, generated
shell/       the host: workspace, tab, MountBinding
                                                   → imports contract, container, lens, renderers, generated
```

`PACKAGE_DAG` in `frontend/test/lens-isolation.test.js` pins each row, and the
same file pins `lens/` transitively.
