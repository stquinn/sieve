// @ts-check
// What a HOST implements and hands a lens at mount, pre-bound to ONE container.
// Possession is authorization: a lens cannot remount itself, and only a host
// gesture re-targets.

/**
 * One block, as JSON-shaped data — a frozen copy, never a live reference.
 * @typedef {object} BlockData
 * @property {string} id
 * @property {string} kind
 * @property {Record<string, any>} attrs   the opaque kind payload; carries `id`
 * @property {string} [text]   the block's Go-serialized form, present only when the host had one; cannot be asked for or refreshed, and never travels back
 */

/**
 * One content view of a paste, a drop or a picked file: `context` is where the
 * entry came from as opposed to what it is (a picked file's name, the parent a
 * transform ran inside), absent for a plain clipboard string.
 * @typedef {import('../generated/bindings/sieve/sieve/block/models.js').ContentEntry} ContentEntry
 */

/**
 * What a paste is, as DATA: one paste, five kinds, each carried by its own verb
 * of the host's editor.
 *
 * - `smart`            — a clipboard the page could read; `entries` is it.
 * - `place`            — content the host chose to place (an asset from the
 *                        Assets tab); `entries` is it. Matched like `smart`, but
 *                        the block made is never a smart paste.
 * - `slice`            — a multi-block Sieve selection; `slice` is [][]ContentEntry.
 * - `native-drop`      — a file drop landed; `entries` is the page's readable
 *                        text, a HINT the server consults only when the OS-level
 *                        drop bucket misses it.
 * - `native-clipboard` — a clipboard the page CANNOT read at all (the empty
 *                        `DataTransfer` WebKitGTK hands over for a desktop
 *                        screenshot). It carries no data, and that emptiness IS
 *                        the payload — the server reads the clipboard itself.
 *
 * @typedef {{kind: 'smart', entries: ContentEntry[]}
 *   | {kind: 'place', entries: ContentEntry[]}
 *   | {kind: 'slice', slice: ContentEntry[][]}
 *   | {kind: 'native-drop', entries: ContentEntry[]}
 *   | {kind: 'native-clipboard'}} PastePayload
 */

/**
 * Outcome of one paste round trip. A declined paste surfaces no error.
 *
 * - `OutcomeBlock`   — a block was created server-side; nothing further to do here.
 * - `OutcomeContent` — Go composed a fragment for the caret; insert `content`.
 * - `OutcomeNothing` — not a Sieve concern; the caller replays the clipboard natively.
 *
 * @typedef {object} PasteDecision
 * @property {PasteOutcome} outcome
 * @property {string} [content]   present only when the outcome is `OutcomeContent`
 */

/** @typedef {import('../generated/bindings/sieve/sieve/block/models.js').PasteOutcome} PasteOutcome */

/**
 * One kind Go can extract/transform a source block's content into, and the
 * operations it supports for that kind.
 * @typedef {import('../generated/bindings/sieve/sieve/block/models.js').SupportedActions} ExtractionOffer
 */

/**
 * Read-only minimum every mounted container offers, and EXACTLY what a
 * `?version={n}`-pinned mount returns. Reads are SYNC and return frozen copies —
 * never a round trip.
 *
 * @typedef {object} ContainerProvider
 * @property {() => string} getUuid
 * @property {() => string} getKind                    the container's kind as a DATA word, the noun the server states ('note', 'chat', 'digital-note', or for a node served as its one block that block's kind, …); affordances read it, nothing subclasses on it
 * @property {() => Readonly<{[word in import('../generated/bindings/sieve/sieve/domain/models.js').AbilityWord]?: boolean}>} getAbilities  what can be done with the container's text, by ability word; an absent word is false, and it does not change while the container is open
 * @property {() => boolean} canTranscribe  whether its abilities say `transcribe`: the container can transcribe the pages it holds
 * @property {() => string} getName                    what the container is called; '' when it has no name. A new name arrives as an `onChanged` naming no block
 * @property {() => Readonly<Record<string, string>>|null} getMeta  the container's .meta, what it is apart from its blocks (for a notebook, its facts), each value a string; null when none was loaded. A change arrives, with the name, as an `onChanged` naming no block
 * @property {() => ReadonlyArray<string>} getOrder     child ids in container order
 * @property {(id: string) => Readonly<BlockData>|null} getBlock
 * @property {(listener: import('./container-update-listener.js').ContainerUpdateListener) => void} subscribe
 *   cues the listener with the whole container immediately: bootstrap IS the first `onChanged`
 * @property {(listener: import('./container-update-listener.js').ContainerUpdateListener) => void} unsubscribe
 * @property {(listener: import('./container-feed-listener.js').ContainerFeedListener) => void} subscribeFeed
 *   hears the container's feed from now on; nothing that happened before is delivered
 * @property {(listener: import('./container-feed-listener.js').ContainerFeedListener) => void} unsubscribeFeed
 */

/**
 * A container whose blocks a lens edits. The provider is the MODEL: it adds no
 * verb. A lens edits the container on its host's `editor` (LensHost.editor),
 * naming this provider's uuid — `ApplyOp` to add, change, replace, remove or
 * order blocks, `Paste` and its siblings for a clipboard or a drop, `Extract`
 * to play back an offer `DetectExtractions` made, `ReplaceText` to write one
 * anchored run — and what the call changed reaches every lens as `onChanged`.
 *
 * Anchoring is by BLOCK ID, never an index (EditorCall.anchor): the editor
 * resolves the anchor against the container it holds, so an id this lens has
 * not seen yet still travels. A block the lens already drew passes the UUIDv7
 * it minted as `attrs.id`; one it has not drawn omits it.
 *
 * An order is stated COMPLETE, so a duplicate or late statement is idempotent.
 * A lens names only what it paints, so `mergeOrder` reads the container's whole
 * order implied by the children it names: `held` is false when it names a block
 * the container does not hold, which makes the statement unusable, and `order`
 * is null when there is nothing to state.
 *
 * Spelling is checked in every document or in none: `isSpellChecked` says
 * which, and `requestSpellCheck` turns it on or off for them all. What it found
 * arrives as the marks of the spelling feature.
 *
 * @typedef {ContainerProvider & {
 *   mergeOrder: (order: ReadonlyArray<string>) => {held: boolean, order: string[]|null},
 *   isSpellChecked: () => boolean,
 *   requestSpellCheck: (checked: boolean) => void,
 * }} BlockContainerProvider
 */

/**
 * The whole-container-as-text extension. The projection is Go-serialized; never
 * re-implement serialization client-side.
 *
 *   setContents(text)  — hand the entirety back. Go RE-PARSES, and the deltas
 *                        arrive down `onChanged`. Resolves once Go has taken it.
 *
 * The text is entered, and a buffer handed over as it stands, on the host's
 * `editor`: `EnterMarkdown` answers the authoritative whole projection, from
 * when Go treats the text as the truth, and `UpdateMarkdown` keeps a buffer
 * without re-parsing it. Never use `setContents` for a half-typed buffer:
 * re-parsing takes Go out of verbatim mode mid-keystroke.
 *
 * @typedef {ContainerProvider & {
 *   setContents: (text: string) => Promise<void>,
 * }} WholeContentProvider
 */

/**
 * The DataTransfer type of a host drag that places an asset in a container. Its
 * data is a JSON `ContentEntry[]`; a lens that takes the drop pastes those entries
 * at the drop boundary exactly as it would a clipboard holding them. The type is
 * private, so no other drop target reads it.
 */
export const ASSET_DRAG_TYPE = 'application/x-sieve-asset'
