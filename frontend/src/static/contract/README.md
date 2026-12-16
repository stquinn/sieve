# contract/ — the Lens↔Host wall

The settled facade design for issue #96 (epic comment 1694). Every type here
is a JSDoc typedef under `// @ts-check`; nothing runs at import time. This
package is a LEAF — it imports nothing, from anywhere — so both the lens side
and the host side can depend on it without depending on each other, and so the
same shapes can later cross a real process boundary (an IPC bridge) unchanged.

Registry formalization (a runtime-checked schema) is explicitly **deferred**
until the boundary crosses a process; until then `tsc --noEmit --checkJs` is
the drift-catcher.

## The three traffic classes

| class | grammar | semantics |
|---|---|---|
| reads | `get*`, sync | answered by the nearest follower model; frozen copies, never references |
| queries | plain name → `Promise` | decisions/offers only, never document content; host-routed |
| verbs | `request*`, void | Go may decline silently; effects arrive via `onChanged`, which names what changed and never who asked (or, for the host's derived readings, via `onMarksChanged`) |

Rule: void ⇒ `request*`; a `Promise` return ⇒ a plain name (async is already
visible in the signature, so the prefix would be redundant). `flush` is the
one deliberate exception — see `container-provider.js`.

## `BlockContainerProvider` — the block-writing vocabulary

| member | class | what it says |
|---|---|---|
| `requestAddBlock(kind, attrs, afterBlockId?)` | verb | put a new block of this kind into the container, after this one |
| `requestSetBlock(blockId, patch)` | verb | change this block's state by this delta |
| `requestRemoveBlock(blockId)` | verb | this block should leave the container |
| `requestSetOrder(order)` | verb | this is the order the container's children should be in |
| `requestTransform(blockId, targetKind, operation, entries)` | verb | play back an offer `detectExtractions` produced |
| `requestReplaceText(blockId, anchor, replacement)` | verb | this is what belongs where that mark points |
| `requestPersist()` | verb | put what you already hold on disk, now |
| `paste(payload, afterBlockId)` | query | what should be made of this clipboard/drop/gesture? |
| `detectExtractions(sourceKind, entries)` | query | which kinds can this content become? |
| `flush(blockId, text)` | handoff | here is the in-flight text I have been holding |

Removal is a verb of its own rather than a consequence of some larger
statement about the container's contents: a lens that can delete should not
have to be able to describe the whole container to say so, and deletion is the
one mutation that would otherwise have no way to be asked for.

`requestReplaceText` is the one verb whose target is not a block but a run
inside one, and it names that run the way a mark does — quote plus occurrence,
never a range. The host resolves the anchor in the block's current text, so an
edit that displaced the run costs nothing and a run since typed over is not
written to at all.

Order, by contrast, IS stated whole: `requestSetOrder` names every child in the
order it should be in. That is idempotent, it refuses to be half-applied, and
it is the same statement `order-changed` echoes back — complete in both
directions, one mechanism.

`paste` stays ONE query whose payload is a four-kind data union — `smart`,
`slice`, `native-drop`, `native-clipboard` — mirroring the wire's own "one
frame, four kinds". The empty-`DataTransfer` screenshot case is
`{kind:'native-clipboard'}`: data, not a method.

## `WholeContentProvider` — the container as text

| member | class | what it says |
|---|---|---|
| `getContents()` | read (async) | give me the whole container as its authoritative text |
| `setContents(text)` | handoff (async) | this text is the container now — re-parse it |
| `flushContents(text)` | handoff | here is my buffer as it stands; keep it, do not re-parse |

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
3. **Verbs never return results.** A `request*` call's only visible outcome is
   a later `onChanged`; there is no ack channel in this contract, and no
   correlation either — a lens is told that A change happened, never that ITS
   change happened. (Wire-level opId acks are transport plumbing far underneath
   this wall, where they settle a promise; they do not surface through it.)
4. **Follower, never leader.** A lens never applies a structural change
   optimistically — it forwards an intent and waits for Go's echo. The one
   sanctioned exception is in-flight text (`flush`), which is why `flush` is
   spelled differently from every verb around it.

## Files

- `container-provider.js` — the business half: `ContainerProvider` (read-only
  minimum) → `BlockContainerProvider` (adds block verbs + paste/extraction
  queries + flush) and `WholeContentProvider` (the container-as-text trio a
  markdown lens and the mode flip speak).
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
  order) and `requestAsk(question)` (a list of blocks asked as a new exchange).
  An exchange's job, like any block's, is run again and stopped through the
  `LensHost`'s `editor`, not the provider.
- `selection-listener.js` — the one channel that flows the other way: a
  lens's selection/focus/caret advertisement, host-consumed.
- `lens-host.js` — `LensHost`, what a host hands every lens it mounts and the
  lens every renderer it draws: only what any lens may need, as six
  services. `desktop` is the bound `Desktop` service itself (a lens types it, never imports it):
  `RevealAsset`, `ExportAsset` and `PickFile` (a paste's content entry, null when cancelled, a
  rejection when Go refuses the file); `editor` is the bound `Editor` the same way, as
  `RetryBlockJob` and `StopBlockJob` (a block's job run again or stopped, named by its
  container's uuid and its id; neither is ordered with the container's edits, which is why it is
  not the provider's), and null where no block has a job to run (a draft's host); `tabs` opens an opaque address (`open(address, seek?)`);
  `look` is the version of
  the host's look and the `subscribe` / `unsubscribe` signal that what was
  drawn from it is stale; `ask` opens the host's Ask panel; `help` shows its
  shortcuts. `INERT_LENS_HOST` is the host of what is mounted with none, with no `editor`.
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
