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
 * The badge lifecycle (command-badges.js) tracks a dispatch by this handle,
 * NOT by a CommandResult.
 * @typedef {object} DispatchHandle
 * @property {string} id
 * @property {(fn: (res: CommandResult) => void) => void} onResult
 * @property {() => void} cancel
 */

/**
 * What CommandService needs of the page's services: the bound workspace's command
 * verbs and the events that tell a command's later steps.
 * @typedef {object} CommandServices
 * @property {{
 *   RunCommand: (id: string, inv: Record<string, any>) => Promise<CommandResult>,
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

export class CommandService {
  /** @type {CommandServices} */ #services
  /** @type {CommandDescriptor[]} */ #commands
  /** @type {Map<string, (res: CommandResult) => void>} command id -> its listeners */ #running = new Map()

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
   * Tells a step to the listeners of its command, and forgets the command on a
   * terminal status. A step of a command no longer running is dropped.
   * @param {CommandResult} res
   */
  #settle(res) {
    const tell = res && this.#running.get(res.id)
    if (!tell) return
    if (res.status === Status.StatusComplete || res.status === Status.StatusError) this.#running.delete(res.id)
    tell(res)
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
   * Runs a command under an id of its own. Its first step, the PENDING answer or
   * the refusal, is what `RunCommand` answers; each later step is told by the
   * desktop's events.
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
    const id = 'c-' + crypto.randomUUID()

    /** @type {Set<(res: CommandResult) => void>} */
    const listeners = new Set()
    if (onResult) listeners.add(onResult)
    let told = false
    this.#running.set(id, (res) => {
      told = true
      listeners.forEach((fn) => fn(res))
    })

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
    // A later step can be told before the call answers its first; the first is
    // then stale and is not told.
    this.#services.workspace.RunCommand(id, invocation).then(
      (first) => { if (!told) this.#settle(first) },
      (err) => this.#settle({ id, cmd: commandName, status: Status.StatusError, error: String((err && err.message) || err) })
    )

    return {
      id,
      onResult: (fn) => {
        listeners.add(fn)
      },
      cancel: () => {
        this.#running.delete(id)
        listeners.clear()
        this.#services.workspace.CancelCommand(id).catch((err) => console.warn('[command] cancel', id, err))
      }
    }
  }

  /**
   * Asks the AI to file a document — the `ai` family's three verbs, which the
   * document's own menu invokes without the user ever typing a slash.
   *
   * A named verb rather than a raw dispatch because `docUuid` travels inside the
   * lens-authored context, where an omission is a refusal the caller never sees:
   * filing produces no result block, so nothing appears either way.
   * @param {'file'|'metadata'|'keep-and-file'} verb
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
