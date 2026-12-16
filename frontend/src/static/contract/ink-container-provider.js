// @ts-check
// What a host hands the lens of a Digital Note: the note's own attrs, its pages
// as its blocks — each page's transcript and its state among the page's attrs,
// read and changed as any block's are — and the ink drawn on each page. A page's
// ink is asked for whole; every later change to it arrives on the container's
// feed as one stroke added or one removed, each naming the seq of the log record
// that made it. And what a host hands a renderer to draw one page's ink from the
// page's address alone, wherever the page is shown (InkPagePort).

/**
 * One sampled pen point, in page units.
 * @typedef {object} InkPagePoint
 * @property {number} x
 * @property {number} y
 * @property {number} pressure   0..1
 * @property {number} tMillis    ms since the stroke's first point
 * @property {number} tiltX      degrees
 * @property {number} tiltY      degrees
 * @property {number} size       always 0
 */

/**
 * One committed stroke, as a page holds it.
 * @typedef {object} InkPageStroke
 * @property {string} id
 * @property {'pen'|'pencil'} tool
 * @property {1|2|3} widthClass
 * @property {number} startMillis   ms since the note's created
 * @property {ReadonlyArray<Readonly<InkPagePoint>>} points
 */

/**
 * A page in the export shape: the note's header, with the template this page is
 * drawn with, and the note's properties; the page's id and properties; and the
 * page's strokes in the order they were added. A properties object maps each key
 * to its values, `{}` when there are none.
 * @typedef {object} InkPage
 * @property {Readonly<{id: string, created: string, title: string, pageAspect: number,
 *   template: Readonly<{id: string, params: Readonly<Record<string, number>>}>|null,
 *   device: Readonly<{id: string, name: string, model: string}>,
 *   properties: Readonly<Record<string, ReadonlyArray<string>>>}>} note
 * @property {Readonly<{id: string, properties: Readonly<Record<string, ReadonlyArray<string>>>}>} page
 * @property {ReadonlyArray<Readonly<InkPageStroke>>} strokes
 */

/**
 * A page and the seq of the last record of the note's log it reflects. A lens
 * holding it drops every stroke event for the page at or below `seq`. The page
 * comes as `page` or, to an asker that named its renderer, as `drawing`: the SVG
 * document that renderer kept of it, whose root element carries `data-ink-key`,
 * `data-ink-renderer`, `data-ink-strokes` (how many strokes it draws) and
 * `data-ink-newest` (the latest `startMillis` among them, -1 with none). Exactly
 * one of the two is set. `key` names the note's whole log as it stood at `seq`.
 * @typedef {Readonly<{page: Readonly<InkPage>|null, drawing: string|null, seq: number, key: string}>} InkPageAnswer
 */

/**
 * What `loadPage` rejects with while the note has no published log: its first
 * records are still arriving from the tablet. The feed delivers a
 * `log-restarted` when they are published, and the page can then be asked for
 * again.
 */
export class InkNoteSyncing extends Error {
  /** @param {string} pageId the page asked for */
  constructor(pageId) {
    super('ink-page ' + pageId + ': the note is syncing from its tablet')
    this.name = 'InkNoteSyncing'
    /** @type {string} */
    this.pageId = pageId
  }
}

/** The `type` of each event an ink container's feed delivers. */
export const InkFeed = Object.freeze({
  STROKE_ADDED: 'stroke-added',
  STROKE_REMOVED: 'stroke-removed',
  LIVE: 'live',
  LIVE_PAGE: 'live-page',
  LOG_RESTARTED: 'log-restarted',
})

/**
 * A stroke now present on a page.
 * @typedef {Readonly<{type: 'stroke-added', pageId: string, seq: number, stroke: Readonly<InkPageStroke>}>} InkStrokeAdded
 */

/**
 * A stroke gone from a page.
 * @typedef {Readonly<{type: 'stroke-removed', pageId: string, seq: number, strokeId: string}>} InkStrokeRemoved
 */

/**
 * One record about the stroke under the pen on the live page, or about the
 * window a whiteboard is viewed through, in page units. `record` selects which
 * fields mean anything; the rest are 0:
 *
 *   begin   stroke, tool, widthClass, x and y the stroke's origin
 *   point   stroke, x and y its place, pressure, tMillis since its begin, tiltX, tiltY
 *   end     stroke
 *   remove  stroke — the stroke under the pen is abandoned
 *   view    x and y the top-left of the window on an unbounded page
 *
 * `stroke` numbers a stroke within one connection to the tablet; it is not the
 * stroke's id, and the committed stroke arrives later as a stroke-added. A point
 * whose begin the lens did not hear is drawn from the next begin.
 *
 * @typedef {Readonly<{record: 'begin'|'point'|'end'|'remove'|'view', stroke: number,
 *   tool: 'pen'|'pencil'|null, widthClass: number, x: number, y: number,
 *   pressure: number, tMillis: number, tiltX: number, tiltY: number}>} InkLiveRecord
 */

/**
 * Live records, in the order the tablet sent them.
 * @typedef {Readonly<{type: 'live', records: ReadonlyArray<InkLiveRecord>}>} InkLive
 */

/**
 * Which page of this note the tablet shows as being written, and the uuid of
 * the Live view mirroring it; `live` false and `pageId` and `view` null when
 * none is any more. Live records arrive only while one is.
 * @typedef {Readonly<{type: 'live-page', live: boolean, pageId: string|null, view: string|null}>} InkLivePage
 */

/**
 * The note's log started again from its first record: every page answer and
 * seq held is void, and a page is asked for again to be drawn as it now stands.
 * @typedef {Readonly<{type: 'log-restarted'}>} InkLogRestarted
 */

/** @typedef {InkStrokeAdded|InkStrokeRemoved|InkLive|InkLivePage|InkLogRestarted} InkFeedEvent */

/** What came of asking the tablet the note came from to open it. */
export const InkOpening = Object.freeze({
  /** the tablet shows the note, live */
  OPENED: 'opened',
  /** no tablet is connected */
  NO_TABLET: 'no-tablet',
  /** a tablet is connected that the note did not come from */
  OTHER_TABLET: 'other-tablet',
  /** the tablet refused, for a reason */
  REFUSED: 'refused',
  /** the tablet did not answer in time */
  NO_ANSWER: 'no-answer',
})

/** The reasons the tablet gives for refusing; it may give another. */
export const InkRefusal = Object.freeze({
  /** SieveInk is not the app in front on the tablet */
  NOT_FOREGROUND: 'not-foreground',
  /** the note is not in a folder the tablet shares with this Sieve */
  NOT_OFFERED: 'not-offered',
})

/**
 * What came of asking the tablet to open the note: one of InkOpening, and the
 * tablet's reason ('' unless refused).
 * @typedef {Readonly<{outcome: string, reason: string}>} InkOpeningResult
 */

/**
 * The read minimum and the feed, plus the pages, plus a query that asks the
 * tablet the note came from to open it at a page — a command to the tablet that
 * names the note and the page alone and changes nothing here — plus the jobs
 * that transcribe its pages.
 *
 * - `loadPage` REJECTS for a page the note does not have, and when the host
 *   cannot answer; while the note has no published log it REJECTS with an
 *   InkNoteSyncing, whatever page is asked. Given `renderer`, the version of the asker's ink renderer, it
 *   may answer with the drawing that renderer kept of the page in place of the
 *   page; without one it answers the page.
 * - `noteSyncing` resolves true while the note has no published log, which a
 *   lens whose note lists no page asks; it resolves false when the host has no
 *   note to ask or no answer, and never rejects.
 * - `keepDrawing` hands over the drawing made of a page from the answer whose
 *   key is `key`, for a later `loadPage` to answer with while the note stands as
 *   it did. Nothing answers it, and a drawing of a note that has moved on is
 *   dropped.
 * - `pageViewed` says the reader has stayed on the page `pageId` names, in Page
 *   view with the window showing. Nothing answers it: the host decides whether the
 *   page is transcribed, and a transcript arrives as the page's attrs changing.
 * - `openOnTablet` asks for the note at the page `pageId` names, the page shown
 *   here; a page the note does not have leaves the page to the tablet. It
 *   REJECTS when nothing could be asked: the container holds no note from a
 *   tablet, or the host did not answer.
 * - `canTranscribe` and `canDescribe` say whether the host can transcribe a
 *   page and name the note, which it can while an AI is configured; each is
 *   fixed while the container is open.
 * - `requestRetry` runs the job of a page the note holds again, which is its
 *   transcript; the outcome arrives as the page's attrs changing. A page it does
 *   not hold is dropped, and while no AI is configured the host refuses it.
 * - `requestRetryHeld` is refused, always: a notebook runs only a page's job,
 *   never the job of a block a page holds.
 * - `newDocumentFromTranscript` makes an ordinary new document holding a copy of
 *   the page's transcript, linked to nothing, and resolves its uuid; it REJECTS when
 *   the page has no transcript, and when the host cannot answer. Nothing of the
 *   note or its transcript changes.
 * - `refreshDescription` asks for the note to be named now — its name, summary,
 *   keywords and categories described again from its pages, whether or not they
 *   are of the note as it stands — and resolves once the host has accepted the
 *   request (one already under way included). It REJECTS with an Error whose
 *   message is the host's words, fit to show a person, when nothing could be
 *   asked: no AI is configured, the note has no ink, nothing can draw its pages,
 *   or the host did not answer. The new name arrives as the container's name.
 *
 * @typedef {import('./container-provider.js').ContainerProvider & {
 *   loadPage: (pageId: string, renderer?: string) => Promise<InkPageAnswer>,
 *   noteSyncing: () => Promise<boolean>,
 *   keepDrawing: (pageId: string, key: string, drawing: string) => void,
 *   pageViewed: (pageId: string) => void,
 *   openOnTablet: (pageId: string) => Promise<InkOpeningResult>,
 *   canTranscribe: () => boolean,
 *   canDescribe: () => boolean,
 *   requestRetry: (blockId: string) => void,
 *   requestRetryHeld: (holderId: string, blockId: string) => void,
 *   newDocumentFromTranscript: (pageId: string) => Promise<string>,
 *   refreshDescription: () => Promise<void>,
 * }} InkContainerProvider
 */

/**
 * What a sheet asks of the ink it draws: a page, whether its note is syncing,
 * and the drawing kept of a page. Each is as InkContainerProvider says.
 * @typedef {Pick<InkContainerProvider, 'loadPage'|'noteSyncing'|'keepDrawing'>} InkPageSource
 */

/**
 * One page's ink as the host follows it for one holder, from InkPagePort.page
 * until `release`.
 *
 * - `pageId` is the page's id in its notebook, the id its feed's events and
 *   `loadPage` name it by; null until `ready` has resolved.
 * - `facts` is the notebook's `.meta` as it now stands; null until `ready` has
 *   resolved, and when the notebook has none.
 * - `notebookName` is what the notebook is called now; '' when it has no name,
 *   until `ready` has resolved and once the link ended.
 * - `pages` is the notebook's pages in its order now, each its id and its name
 *   ('' unnamed); empty until `ready` has resolved and once the link ended.
 * - `attrs` is the page's attrs as its notebook holds them now, its
 *   transcript and the state of its job among them; null until `ready` has
 *   resolved and once the link ended.
 * - `notebook` is the uuid of the page's notebook; null until `ready` has
 *   resolved and once the link ended.
 * - The holder's `onNotebookChanged`, when it has one, is called from the
 *   first read of `notebookName`, `pages` or `attrs` after `ready` to `release`
 *   or `lost`, each time one it has read changed and at no other time; it reads
 *   them again from the link. A holder that reads none is told nothing.
 * - `canTranscribe` says whether the page's notebook can transcribe it
 *   (InkContainerProvider.canTranscribe); false until `ready` and once the link
 *   ended.
 * - `transcribe` asks the page's notebook to run the page's job again, which
 *   is its transcript (InkContainerProvider.requestRetry); the outcome arrives
 *   as `attrs` changing. Before `ready` and once the link ended it is dropped.
 * - `ready` resolves once the host knows the page and the holder hears its
 *   notebook's feed; it is already resolved, and `pageId` already set, when the
 *   host knew the page at once. It never rejects.
 * - `lost` resolves when the host can no longer answer for the page: its
 *   address resolves to nothing, its notebook cannot be reached or does not
 *   hold it, or the notebook was deleted or let go while the page was followed.
 *   The holder hears nothing more, and every ask after it rejects. A release by
 *   the holder never resolves it.
 * - The InkPageSource asks REJECT until `ready` and after `lost`.
 * - `release` stops the holder hearing the feed and lets the host close what it
 *   opened for the page. Idempotent.
 *
 * @typedef {InkPageSource & {
 *   readonly pageId: string|null,
 *   readonly facts: Readonly<Record<string, string>>|null,
 *   readonly notebookName: string,
 *   readonly pages: ReadonlyArray<NotebookPage>,
 *   readonly attrs: Readonly<Record<string, any>>|null,
 *   readonly notebook: string|null,
 *   readonly ready: Promise<void>,
 *   readonly lost: Promise<void>,
 *   canTranscribe: () => boolean,
 *   transcribe: () => void,
 *   release: () => void,
 * }} InkPageLink
 */

/**
 * One page of a notebook as a link lists it: its id and its name, '' unnamed.
 * @typedef {Readonly<{id: string, name: string}>} NotebookPage
 */

/**
 * The holder of an InkPageLink: it hears the notebook's feed, and, when it
 * implements `onNotebookChanged`, that the notebook's name, its pages or the
 * page's attrs changed.
 * @typedef {import('./container-feed-listener.js').ContainerFeedListener & {onNotebookChanged?: () => void}} InkPageListener
 */

/**
 * What a host hands a renderer so a page of a notebook draws wherever it is
 * shown: given the page's own address in its notebook (its block's `origin`,
 * opaque to the asker), a link to that page's ink whose notebook `listener`
 * hears from `ready` to `release` or `lost`.
 * @typedef {object} InkPagePort
 * @property {(origin: string, listener: InkPageListener) => InkPageLink} page
 */
