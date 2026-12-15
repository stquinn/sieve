// @ts-check

/**
 * The names of the events the app emits, as the generated bindings export them.
 * @typedef {object} AppEventNames
 * @property {string} AppClosing the window was asked to close; no data
 * @property {string} AppFilesDropped files were dropped on the window; its data is a `FileDrop`
 * @property {string} MenuCommand a menu item the page acts on was clicked; its data is a `MenuCommand`
 * @property {string} EditorBlockChanged a job changed a block of the active container; its data is a `BlockChanged`
 * @property {string} EditorMarks inspection found one feature's marks in the active container; its data is a `MarksFound`
 * @property {string} EditorCommandResult a command run by the bound editor's `RunCommand` took a step after its first; its data is a `CommandResult`
 * @property {string} NotebookInk the ink of a notebook, or of the Live view, changed; its data is an `InkEvent`
 * @property {string} ContainerUpdated what a stored container now is; its data is a `ContainerUpdated`
 * @property {string} ContainerDeleted a container is gone; its data is a `ContainerDeleted`
 * @property {string} SessionUpdated the session was written; its data is a `SessionUpdated`
 * @property {string} JobsChanged a job changed; its data is a `JobsSnapshot`
 * @property {string} WorkspaceInvalidate a subject the views show went stale; its data is an `Invalidation`
 * @property {string} NotebookDrawPage a page of a note is asked of the page to draw; its data is a `PageDrawRequest`
 */

/** @typedef {import('../container/container-model.js').BlockChanged} BlockChanged */
/** @typedef {import('../container/container-model.js').MarksFound} MarksFound */
/** @typedef {import('../container/document-service.js').InkEvent} InkEvent */
/** @typedef {import('./command-service.js').CommandResult} CommandResult */

/**
 * What a stored container now is, as the app tells every view of it: the
 * container's report, what changed about it (a generated `ContainerChange`
 * value), whether a save is owed it, and whether the write made it.
 * @typedef {object} ContainerUpdated
 * @property {{uuid: string, kind: string, name: string, meta: Record<string, string>}} container
 * @property {string} change
 * @property {boolean} edited
 * @property {boolean} [created]
 */

/**
 * A container gone, and the kind it was.
 * @typedef {object} ContainerDeleted
 * @property {string} uuid
 * @property {string} kind
 */

/**
 * A write of the session: the parts of it the write changed (generated
 * `SessionPart` values), empty for a write that changed none.
 * @typedef {object} SessionUpdated
 * @property {string[]} parts
 */

/**
 * Every job the page can see: those running and those waiting.
 * @typedef {object} JobsSnapshot
 * @property {object[]} active
 * @property {object[]} queued
 */

/**
 * A drawing of one page of a Digital Note asked of the page, answered through
 * the bound notebooks' `PageDrawn` under `request`.
 * @typedef {object} PageDrawRequest
 * @property {string} request
 * @property {string} container
 * @property {string} pageId
 * @property {string} pageKey
 * @property {string} bounds  'fixed' or 'unbounded'
 * @property {import('../renderers/ink-renderer.js').InkPage} page
 */

/**
 * Where on the page a file drop landed: the point under the pointer, in CSS
 * pixels relative to the viewport, as a DOM event's `clientX`/`clientY` are.
 * @typedef {object} FileDrop
 * @property {number} x
 * @property {number} y
 */

/**
 * What a menu item asks of the page: `verb`, one of the generated `MenuVerb`
 * enum's values, and for `MenuVerb.MenuOpenRecent` the `path` of the library to
 * open ("" for every other verb).
 * @typedef {object} MenuCommand
 * @property {import('../generated/bindings/sieve/models.js').MenuVerb} verb
 * @property {string} path
 */

/**
 * What the bridge needs of the Wails runtime and the event names generated over
 * it; ServiceContext hands it over.
 * @typedef {object} DesktopRuntime
 * @property {AppEventNames} names
 * @property {{On: (name: string, callback: (event: {data?: any}) => void) => () => void}} events
 */

/**
 * What the desktop app tells the page, as ServiceContext's `events`: the
 * window's close request, a file drop on it, a click of a menu item, a job's
 * change to a block, inspection's marks, a command's later steps, a notebook's
 * ink, a page to draw, and what every view is told: a container's update or
 * deletion, a session write, the jobs, and a subject gone stale.
 */
export class DesktopBridge {
  /** @type {DesktopRuntime} */ #runtime

  /** @param {DesktopRuntime} runtime */
  constructor(runtime) {
    this.#runtime = runtime
  }

  /**
   * Calls `handler` each time the app's window is asked to close. The app holds
   * the window open until the page answers with the bound desktop's
   * `ClosingAck` and then `Quit`.
   * @param {() => void} handler
   * @returns {() => void} stops hearing it
   */
  onClosing(handler) {
    return this.#runtime.events.On(this.#runtime.names.AppClosing, () => handler())
  }

  /**
   * Calls `handler` with the point each file drop on the app's window landed at.
   * The app holds the dropped files for a `native-drop` paste to take; the page
   * places them there.
   * @param {(at: FileDrop) => void} handler
   * @returns {() => void} stops hearing it
   */
  onFilesDropped(handler) {
    return this.#runtime.events.On(this.#runtime.names.AppFilesDropped, (event) => handler({ x: event.data.x, y: event.data.y }))
  }

  /**
   * Calls `handler` with what each click of a menu item the page acts on asks
   * of it. The app tells no command before a library is open.
   * @param {(command: MenuCommand) => void} handler
   * @returns {() => void} stops hearing it
   */
  onMenuCommand(handler) {
    return this.#runtime.events.On(this.#runtime.names.MenuCommand, (event) => handler({ verb: event.data.verb, path: event.data.path || '' }))
  }

  /**
   * Calls `handler` with each change a job made to a block of the active
   * container: the block whole, and the block whose slot it took, if any.
   * @param {(changed: BlockChanged) => void} handler
   * @returns {() => void} stops hearing it
   */
  onBlockChanged(handler) {
    return this.#runtime.events.On(this.#runtime.names.EditorBlockChanged, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with each feature's marks found in the active container.
   * @param {(marks: MarksFound) => void} handler
   * @returns {() => void} stops hearing it
   */
  onMarks(handler) {
    return this.#runtime.events.On(this.#runtime.names.EditorMarks, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with each step a command took after the one its
   * `RunCommand` call answered, under the id the page gave it.
   * @param {(result: CommandResult) => void} handler
   * @returns {() => void} stops hearing it
   */
  onCommandResult(handler) {
    return this.#runtime.events.On(this.#runtime.names.EditorCommandResult, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with each change to the ink of a notebook, or of the Live
   * view, that a page of it was asked of (the bound notebooks' InkPage).
   * @param {(event: InkEvent) => void} handler
   * @returns {() => void} stops hearing it
   */
  onInk(handler) {
    return this.#runtime.events.On(this.#runtime.names.NotebookInk, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with what each stored container now is, each time its
   * service writes it, the session holding it open has taken the write in, or
   * whether a save is owed it changes.
   * @param {(update: ContainerUpdated) => void} handler
   * @returns {() => void} stops hearing it
   */
  onContainerUpdated(handler) {
    return this.#runtime.events.On(this.#runtime.names.ContainerUpdated, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with each container deleted.
   * @param {(deleted: ContainerDeleted) => void} handler
   * @returns {() => void} stops hearing it
   */
  onContainerDeleted(handler) {
    return this.#runtime.events.On(this.#runtime.names.ContainerDeleted, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with the parts of the session each write of it changed.
   * @param {(updated: SessionUpdated) => void} handler
   * @returns {() => void} stops hearing it
   */
  onSessionUpdated(handler) {
    return this.#runtime.events.On(this.#runtime.names.SessionUpdated, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with every job after each change of one.
   * @param {(snapshot: JobsSnapshot) => void} handler
   * @returns {() => void} stops hearing it
   */
  onJobsChanged(handler) {
    return this.#runtime.events.On(this.#runtime.names.JobsChanged, (event) => handler(event.data))
  }

  /**
   * Calls `handler` with each subject the views show that went stale, a
   * generated `Topic` value.
   * @param {(topic: string) => void} handler
   * @returns {() => void} stops hearing it
   */
  onInvalidate(handler) {
    return this.#runtime.events.On(this.#runtime.names.WorkspaceInvalidate, (event) => handler(event.data.topic))
  }

  /**
   * Calls `handler` with each page of a note the app asks the page to draw.
   * The app waits for the answer under the request's id.
   * @param {(request: PageDrawRequest) => void} handler
   * @returns {() => void} stops hearing it
   */
  onPageDrawRequested(handler) {
    return this.#runtime.events.On(this.#runtime.names.NotebookDrawPage, (event) => handler(event.data))
  }
}
