// @ts-check

/** @typedef {typeof import('../generated/bindings/sieve/models.js')} App */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/editor/models.js')} Editor */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/notebook/models.js')} Notebook */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/services/models.js')} Services */

/**
 * What each event the app emits carries, by the name the generated
 * `events/index.js` exports for it.
 * @typedef {{
 *   'app:closing': void,
 *   'app:files-dropped': App['FileDrop']['prototype'],
 *   'menu:command': App['MenuCommand']['prototype'],
 *   'editor:block-changed': Editor['BlockChanged']['prototype'],
 *   'editor:marks': Editor['Marks']['prototype'],
 *   'editor:command-result': Editor['CommandResult']['prototype'],
 *   'notebook:ink': Notebook['InkEvent']['prototype'],
 *   'notebook:draw-page': Notebook['PageDrawRequest']['prototype'],
 *   'container:updated': Editor['ContainerUpdated']['prototype'],
 *   'container:deleted': Editor['ContainerDeleted']['prototype'],
 *   'session:updated': App['SessionUpdated']['prototype'],
 *   'jobs:changed': Services['JobsSnapshot']['prototype'],
 *   'workspace:invalidate': App['Invalidation']['prototype'],
 * }} AppEventData
 */

/**
 * The part of the Wails runtime the bridge hears through; ServiceContext hands
 * it over.
 * @typedef {{On: (name: string, callback: (event: {data?: any}) => void) => () => void}} DesktopRuntime
 */

/**
 * What the desktop app tells the page, as ServiceContext's `events`: each event
 * by the name the generated bindings export for it, its data the generated
 * model of that name.
 */
export class DesktopBridge {
  /** @type {DesktopRuntime} */ #runtime

  /** @param {DesktopRuntime} runtime */
  constructor(runtime) {
    this.#runtime = runtime
  }

  /**
   * Calls `handler` with the data of each event `name` the app emits.
   * @template {keyof AppEventData} N
   * @param {N} name
   * @param {(data: AppEventData[N]) => void} handler
   * @returns {() => void} stops hearing it
   */
  on(name, handler) {
    return this.#runtime.On(name, (event) => handler(event.data))
  }
}
