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
 */

/** @typedef {import('../container/container-model.js').BlockChanged} BlockChanged */
/** @typedef {import('../container/container-model.js').MarksFound} MarksFound */
/** @typedef {import('../container/document-service.js').InkEvent} InkEvent */
/** @typedef {import('./command-service.js').CommandResult} CommandResult */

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
 * change to a block, inspection's marks, a command's later steps and a
 * notebook's ink.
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
}
