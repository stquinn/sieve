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
 * What a paste is, as DATA: one query, five kinds.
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
 * Adds block intents to the read-only minimum. Every `request*` verb is VOID: Go
 * may decline silently, and the only visible effect is a later `onChanged`.
 *
 * Anchoring is by BLOCK ID, never an index. `afterBlockId` omitted appends;
 * `null` means the front of the container; an id the container does not hold
 * appends. A block the lens already drew passes the UUIDv7 it minted as
 * `attrs.id`; one it has not drawn omits it.
 *
 * `requestSetBlock` sends a DELTA under the kind the container holds;
 * `requestReplaceBlock` states a block WHOLE under a kind the lens names, for a
 * block the lens holds as another kind than the container does.
 *
 * `requestSetOrder` states the COMPLETE child order rather than moving one block
 * relative to another, so a duplicate or late request is idempotent.
 *
 * `requestPersist` commits what the container already holds; `flush` hands over
 * one block's in-flight text. Neither implies the other.
 *
 * `requestRetryHeld` runs again the job of `blockId`, a block held inside the
 * top-level block `holderId` (an element of its answer, at any depth). A holder
 * the container does not hold is dropped; whether the held block exists and may
 * run again is the host's to judge, and the outcome arrives as the holder
 * changing.
 *
 * `requestStop` stops the running job of `blockId`, a block the container
 * holds. The outcome arrives as the block changing to STOPPED, keeping what the
 * job wrote; a block with no job running is declined by the host.
 *
 * `requestReplaceText` writes one anchored run of a block's text — the write the
 * host's marks made possible, where a lens points at text it was shown and says
 * what belongs there instead. The anchor is the MARK, not a range: the host
 * resolves it in the block's current text, so an edit that displaced the run
 * costs nothing and a run that has been typed over is not written to at all. The
 * corrected block arrives as an ordinary `onChanged`, and a run that no longer
 * resolves arrives as nothing.
 *
 * Spelling is checked in every document or in none: `isSpellChecked` says
 * which, and `requestSpellCheck` turns it on or off for them all. What it found
 * arrives as the marks of the spelling feature.
 *
 * @typedef {ContainerProvider & {
 *   requestAddBlock: (kind: string, attrs: Record<string, any>, afterBlockId?: string|null) => void,
 *   requestSetBlock: (blockId: string, patch: Record<string, any>) => void,
 *   requestReplaceBlock: (blockId: string, kind: string, attrs: Record<string, any>) => void,
 *   requestRemoveBlock: (blockId: string) => void,
 *   requestSetOrder: (order: ReadonlyArray<string>) => void,
 *   requestTransform: (blockId: string, targetKind: string, operation: string, entries: ContentEntry[]) => void,
 *   requestRetry: (blockId: string) => void,
 *   requestRetryHeld: (holderId: string, blockId: string) => void,
 *   requestStop: (blockId: string) => void,
 *   requestReplaceText: (blockId: string, anchor: Readonly<import('./container-update-listener.js').SieveTextMark>, replacement: string) => void,
 *   requestPersist: () => void,
 *   isSpellChecked: () => boolean,
 *   requestSpellCheck: (checked: boolean) => void,
 *   paste: (payload: PastePayload, afterBlockId: string|null) => Promise<PasteDecision>,
 *   detectExtractions: (sourceKind: string, entries: ContentEntry[]) => Promise<ExtractionOffer[]>,
 *   flush: (blockId: string, text: string) => void,
 * }} BlockContainerProvider
 */

/**
 * What a host hands the view drawing a block's child blocks so that a child whose
 * job failed can be run again, and nothing else of it can be done: `retry` asks
 * for the job of the child block `blockId` to run again. The port is bound to the
 * block holding the children, so a child names only itself. Void, like every
 * request: the outcome arrives as the holder changing.
 * @typedef {object} BlockRetryPort
 * @property {(blockId: string) => void} retry
 */

/**
 * The whole-container-as-text extension. The projection is Go-serialized; never
 * re-implement serialization client-side.
 *
 *   getContents()      — the authoritative whole projection. On a container the
 *                        editor holds open this IS the hand-over: Go starts
 *                        treating the text as the truth.
 *   setContents(text)  — hand the entirety back. Go RE-PARSES, and the deltas
 *                        arrive down `onChanged`. Resolves once Go has taken it.
 *   flushContents(text)— keep this buffer, do NOT re-parse. Never use
 *                        `setContents` for a half-typed buffer: re-parsing takes
 *                        Go out of verbatim mode mid-keystroke.
 *
 * @typedef {ContainerProvider & {
 *   getContents: () => Promise<string>,
 *   setContents: (text: string) => Promise<void>,
 *   flushContents: (text: string) => void,
 * }} WholeContentProvider
 */

/**
 * The DataTransfer type of a host drag that places an asset in a container. Its
 * data is a JSON `ContentEntry[]`; a lens that takes the drop pastes those entries
 * at the drop boundary exactly as it would a clipboard holding them. The type is
 * private, so no other drop target reads it.
 */
export const ASSET_DRAG_TYPE = 'application/x-sieve-asset'
