// @ts-check
// command-service.js — CommandService: slash-command discovery, resolution,
// dispatch and cancellation, through the bound workspace's RunCommand and
// CancelCommand.

import { ContractViolation } from '../contract/sieve-block.js'
import { Status, Word } from '../generated/bindings/sieve/sieve/command/models.js'
import * as AppEvent from '../generated/bindings/events/index.js'

/** @typedef {import('../generated/bindings/sieve/sieve/command/models.js').Info} CommandDescriptor */
/** @typedef {import('../generated/bindings/sieve/sieve/command/models.js').Block} CommandBlockResult */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').CommandResult} CommandResult */

/**
 * @typedef {object} CommandServiceOptions
 * @property {CommandDescriptor[]} [commands]
 */

/**
 * What CommandService needs of the page's services: the bound workspace's command
 * verbs and the events that tell a command's later steps.
 * @typedef {object} CommandServices
 * @property {{
 *   RunCommand: (inv: Record<string, any>) => Promise<CommandResult>,
 *   CancelCommand: (id: string) => Promise<void>,
 * }} workspace
 * @property {Pick<import('./desktop-bridge.js').DesktopBridge, 'on'>} events
 */

/**
 * The AI filing verbs, as Go registers them in the `ai` family. A mismatch
 * produces only an ERROR result nobody is watching for.
 */
const FILING_VERBS = Object.freeze([
  Word.WordFile,
  Word.WordMetadata,
  Word.WordKeepAndFile,
])

/**
 * One dispatch of a command, as its caller holds it: the badge lifecycle
 * (command-badges.js) tracks a dispatch by this handle, NOT by a CommandResult.
 * Its id is Go's, known once `RunCommand` answers; a cancel asked before then
 * is sent once it is known.
 */
export class DispatchHandle {
  /** @type {Set<(res: CommandResult) => void>} */ #listeners = new Set()
  /** @type {(id: string) => void} */ #cancelRun
  /** @type {string|null} the run's id, null until Go answers */ #id = null
  #cancelled = false

  /**
   * @param {(id: string) => void} cancelRun cancels the run Go named id
   * @param {(res: CommandResult) => void} [onResult]
   */
  constructor(cancelRun, onResult) {
    this.#cancelRun = cancelRun
    if (onResult) this.#listeners.add(onResult)
  }

  /** @returns {boolean} whether the caller cancelled the dispatch */
  get cancelled() { return this.#cancelled }

  /** @param {(res: CommandResult) => void} fn told each step of the run from now on */
  onResult(fn) {
    this.#listeners.add(fn)
  }

  /** Cancels the run and tells nothing more of it. */
  cancel() {
    this.#cancelled = true
    this.#listeners.clear()
    if (this.#id !== null) this.#cancelRun(this.#id)
  }

  /**
   * Takes the id Go named the run; a dispatch already cancelled cancels it now.
   * @param {string} id
   */
  named(id) {
    this.#id = id
    if (this.#cancelled) this.#cancelRun(id)
  }

  /** @param {CommandResult} res a step of the run */
  tell(res) {
    this.#listeners.forEach((fn) => fn(res))
  }
}

export class CommandService {
  /** @type {CommandServices} */ #services
  /** @type {CommandDescriptor[]} */ #commands
  /** @type {Map<string, DispatchHandle>} run id -> its dispatch */ #running = new Map()
  /** @type {Map<string, CommandResult>} run id -> the latest step told before its call answered */ #early = new Map()
  /** the RunCommand calls not yet answered */ #awaiting = 0

  /**
   * @param {CommandServices} services
   * @param {CommandServiceOptions} [options]
   */
  constructor(services, options = {}) {
    if (!services || !services.workspace || typeof services.workspace.RunCommand !== 'function' ||
        !services.events || typeof services.events.on !== 'function') {
      throw new ContractViolation('CommandService requires the bound workspace and its events')
    }
    this.#services = services
    this.#commands = options.commands || []
    services.events.on(AppEvent.EditorCommandResult, (res) => this.#settle(res))
  }

  /**
   * Tells a step to the dispatch of its run, and forgets the run on a terminal
   * status. A step of a run whose call has not answered is kept, the latest per
   * run, while any call is unanswered; any other step is dropped.
   * @param {CommandResult} res
   */
  #settle(res) {
    if (!res) return
    const run = this.#running.get(res.id)
    if (!run) {
      if (this.#awaiting > 0) this.#early.set(res.id, res)
      return
    }
    if (res.status === Status.StatusComplete || res.status === Status.StatusError) this.#running.delete(res.id)
    run.tell(res)
  }

  /**
   * Takes up a run once its call answered with its first step: a step told
   * before the answer supersedes it.
   * @param {DispatchHandle} run
   * @param {CommandResult} first
   */
  #answered(run, first) {
    const early = this.#early.get(first.id)
    this.#early.delete(first.id)
    if (--this.#awaiting === 0) this.#early.clear()
    run.named(first.id)
    if (run.cancelled) return
    this.#running.set(first.id, run)
    this.#settle(early || first)
  }

  /** @param {string} id the run to cancel */
  #cancel(id) {
    this.#running.delete(id)
    this.#services.workspace.CancelCommand(id).catch((err) => console.warn('[command] cancel', id, err))
  }

  /** @param {CommandDescriptor[]} commands the commands the page may run, as it read them at boot */
  setCommands(commands) {
    this.#commands = commands
  }

  /** @returns {CommandDescriptor[]} descriptors available for autocomplete/hinting */
  list() {
    return this.#commands
  }

  /**
   * Resolves a user input string to a command descriptor + remaining args, or null.
   * Input must start with `/`. Matching is case-insensitive.
   * @param {string} input
   * @returns {{ cmd: CommandDescriptor, args: string } | null}
   */
  resolve(input) {
    if (!input || !input.startsWith('/')) return null
    const line = input.slice(1).trimStart()
    const spaceIdx = line.indexOf(' ')
    const name = (spaceIdx >= 0 ? line.slice(0, spaceIdx) : line).toLowerCase()
    const args = spaceIdx >= 0 ? line.slice(spaceIdx + 1).trim() : ''

    const cmd = this.#commands.find((c) => c.name.toLowerCase() === name)
    if (!cmd) return null
    return { cmd: cmd, args: args }
  }

  /**
   * Runs a command. Go names the run: its first step, the PENDING answer
   * carrying the run's id, is what `RunCommand` answers, and each later step is
   * told by the desktop's events under that id. A refusal rejects the call, and
   * reaches `onResult` as an ERROR result saying why.
   * @param {string} commandName
   * @param {string} text
   *   — the message after the verb as the caller's raw text/plain. `text` and
   *   `body` are TWO PROJECTIONS of the ONE message, both authored by the
   *   caller; neither is derived from the other anywhere. A text-born caller
   *   (a filing verb, a menu) sends text alone and no body.
   * @param {Record<string, any>|null} context
   *   — the lens-authored context, or null when there is none.
   * @param {(res: CommandResult) => void} [onResult]
   * @param {Array<{uri: string, title?: string}>} [attachments]
   *   — the composer's attachment manifest for THIS invocation.
   * @param {Array<{kind: string, attrs: Record<string, any>}>} [body]
   *   — the same message as the blocks it was written as, in order, verb
   *   removed. The command consumes whichever projection makes sense for it.
   * @returns {DispatchHandle}
   */
  dispatch(commandName, text, context, onResult, attachments, body) {
    const run = new DispatchHandle((id) => this.#cancel(id), onResult)

    // Family is the descriptor's own namespace declaration, sent so Go can
    // integrity-check the invocation. No descriptor or no family → omit it.
    const descriptor = this.#commands.find((c) => c.name.toLowerCase() === commandName.toLowerCase())
    const invocation = {
      family: (descriptor && descriptor.family) || '',
      cmd: commandName,
      text: text,
      context: context || {},
      attachments: attachments || [],
      body: body || []
    }
    this.#awaiting++
    this.#services.workspace.RunCommand(invocation).then(
      (first) => this.#answered(run, first),
      (err) => {
        if (--this.#awaiting === 0) this.#early.clear()
        run.tell({ id: '', cmd: /** @type {any} */ (commandName), status: Status.StatusError, error: String((err && err.message) || err) })
      }
    )
    return run
  }

  /**
   * Asks the AI to file a document — the `ai` family's three verbs, which the
   * document's own menu invokes without the user ever typing a slash.
   *
   * A named verb rather than a raw dispatch because `docUuid` travels inside the
   * lens-authored context, where an omission is a refusal the caller never sees:
   * filing produces no result block, so nothing appears either way.
   * @param {Word} verb  one of Word.WordFile, Word.WordMetadata, Word.WordKeepAndFile
   * @param {string} docUuid  the document to file
   * @param {(res: CommandResult) => void} [onResult]
   * @returns {DispatchHandle}
   */
  dispatchFiling(verb, docUuid, onResult) {
    if (FILING_VERBS.indexOf(verb) < 0) {
      throw new ContractViolation('CommandService.dispatchFiling: unknown filing verb: ' + verb)
    }
    if (!docUuid) {
      throw new ContractViolation('CommandService.dispatchFiling: /' + verb + ' needs a document')
    }
    return this.dispatch(verb, '', { docUuid: docUuid }, onResult)
  }
}
