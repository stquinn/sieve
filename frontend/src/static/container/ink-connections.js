// @ts-check
// InkConnections — the host's InkPagePort: the ink of a notebook's page, asked
// for by the page's address and answered over one connection per notebook,
// shared by every page shown of it in the window.
//
// A connection is a notebook's model and the provider over it. For a notebook
// mounted in a tab (adopt) it is that mount's, and nothing here opens or closes
// it. For any other it is opened here when the first page of the notebook is
// asked for — the follower model and its load — and closed when the last link
// to it is released, lost or let go.
//
// An address is opaque here. A page of a mounted notebook is known at once by
// the page whose `origin` is that address; any other address is resolved by
// the host's resolver, which says which container it names and which leaf.

import { ContractViolation } from '../contract/sieve-block.js'
import { InkProviderAdapter } from './ink-provider-adapter.js'
import { ContainerKind } from '../generated/bindings/sieve/sieve/domain/models.js'

/** @typedef {import('../contract/ink-container-provider.js').InkContainerProvider} InkContainerProvider */
/** @typedef {import('../contract/ink-container-provider.js').InkPageAnswer} InkPageAnswer */
/** @typedef {import('../contract/ink-container-provider.js').InkPageListener} InkPageListener */
/** @typedef {import('../contract/ink-container-provider.js').NotebookPage} NotebookPage */

/**
 * Where an address opens, as the resolver answers it: whether it names
 * something, the container, and the leaf in it.
 * @typedef {{found: boolean, uuid: string, blockId: string}} AddressTarget
 */

/**
 * What resolves an address for the host; it never rejects, and answers null
 * when it cannot.
 * @typedef {{resolve: (uri: string) => Promise<AddressTarget|null>}} AddressResolver
 */

/**
 * A notebook's connection: its provider, whether it was opened here, when it is
 * ready, the links on it, and, while it follows the notebook's model, the
 * notebook's name and pages as they now stand.
 */
class NotebookConnection {
  /** @type {string} */ uuid
  /** @type {InkContainerProvider} */ provider
  /** @type {boolean} whether its model was opened here, and so is closed here */ owned
  /** @type {Promise<void>} resolves once the provider answers for the notebook; rejects when it never will */ ready
  /** @type {Set<NotebookPageLink>} */ links = new Set()
  /** @type {string} */ #name = ''
  /** @type {ReadonlyArray<NotebookPage>} */ #pages = Object.freeze([])
  /** @type {boolean} whether it hears the notebook's model, from follow() to unfollow() */ #following = false
  /** @type {import('../contract/container-update-listener.js').ContainerUpdateListener} */
  #model = { onChanged: (change) => this.#changed(change) }

  /** @param {string} uuid @param {InkContainerProvider} provider @param {boolean} owned @param {Promise<void>} ready */
  constructor(uuid, provider, owned, ready) {
    this.uuid = uuid
    this.provider = provider
    this.owned = owned
    this.ready = ready
  }

  /** @returns {string} what the notebook is called; '' when it has no name or is not followed */
  get name() { return this.#name }

  /** @returns {ReadonlyArray<NotebookPage>} the notebook's pages in its order; empty while it is not followed */
  get pages() { return this.#pages }

  /** Starts hearing the notebook's model, reading its name and pages. Idempotent. */
  follow() {
    if (this.#following) return
    this.provider.subscribe(this.#model)
    this.#following = true
  }

  /** Stops hearing the notebook's model and forgets its name and pages. Idempotent. */
  unfollow() {
    if (!this.#following) return
    this.#following = false
    this.provider.unsubscribe(this.#model)
    this.#name = ''
    this.#pages = Object.freeze([])
  }

  /**
   * The notebook's model changed: the name and pages are read again, all of them
   * when the order or the notebook itself changed, else only the pages named,
   * and each link is told whether either differs and which pages changed. The
   * cue subscribing gives is read and told to no link.
   * @param {Readonly<import('./container-model.js').ContainerChange>} change
   */
  #changed(change) {
    const whole = change.orderChanged || change.blockIds.length === 0
    const name = this.provider.getName()
    const pages = whole ? this.#allPages() : this.#renamed(change.blockIds)
    const listed = name !== this.#name || pages !== this.#pages
    this.#name = name
    this.#pages = pages
    if (!this.#following) return
    for (const link of this.links) link.notebookChanged(listed, whole ? null : change.blockIds)
  }

  /** @returns {ReadonlyArray<NotebookPage>} every page the notebook holds, in its order; the pages held when none differs */
  #allPages() {
    const pages = []
    for (const id of this.provider.getOrder()) {
      const block = /** @type {any} */ (this.provider.getBlock(id))
      if (block && block.kind === 'ink-page') pages.push(NotebookConnection.#entry(id, block))
    }
    const held = this.#pages
    const same = pages.length === held.length && pages.every((p, i) => p.id === held[i].id && p.name === held[i].name)
    return same ? held : Object.freeze(pages)
  }

  /**
   * The pages held with each of `ids` among them read again; the pages held when no name differs.
   * @param {ReadonlyArray<string>} ids @returns {ReadonlyArray<NotebookPage>}
   */
  #renamed(ids) {
    let pages = this.#pages
    for (const id of ids) {
      const at = pages.findIndex((p) => p.id === id)
      const block = at >= 0 ? this.provider.getBlock(id) : null
      if (!block) continue
      const entry = NotebookConnection.#entry(id, block)
      if (entry.name === pages[at].name) continue
      pages = Object.freeze([...pages.slice(0, at), entry, ...pages.slice(at + 1)])
    }
    return pages
  }

  /** @param {string} id @param {any} block @returns {NotebookPage} */
  static #entry(id, block) {
    const name = block.attrs && typeof block.attrs.name === 'string' ? block.attrs.name : ''
    return Object.freeze({ id, name })
  }
}

/**
 * One holder's link to one page (the contract's InkPageLink).
 * @implements {import('../contract/ink-container-provider.js').InkPageLink}
 */
class NotebookPageLink {
  /** @type {ReadonlyArray<NotebookPage>} */ static #NO_PAGES = Object.freeze([])
  /** @type {InkPageListener} */ #listener
  /** @type {(link: NotebookPageLink) => void} what the link tells its connections when its holder releases it */ #released
  /** @type {NotebookConnection|null} the connection answering, from bind */ #connection = null
  /** @type {string|null} */ #pageId = null
  /** @type {boolean} */ #ended = false
  /** @type {boolean} whether the holder has read the notebook's name or pages, and so is told they changed */ #readsListing = false
  /** @type {Readonly<Record<string, any>>|null} the page's attrs as the holder last read them; null until it first reads them */ #attrs = null
  /** @type {string} #attrs as one comparable string */ #attrsKey = ''
  /** @type {() => void} */ #ready = () => {}
  /** @type {() => void} */ #lost = () => {}
  /** @type {Promise<void>} */ ready
  /** @type {Promise<void>} */ lost

  /** @param {InkPageListener} listener @param {(link: NotebookPageLink) => void} released */
  constructor(listener, released) {
    this.#listener = listener
    this.#released = released
    this.ready = new Promise((resolve) => { this.#ready = resolve })
    this.lost = new Promise((resolve) => { this.#lost = resolve })
  }

  /** @returns {string|null} */
  get pageId() { return this.#pageId }

  /** @returns {Readonly<Record<string, string>>|null} */
  get facts() {
    const connection = this.#bound()
    return connection ? connection.provider.getMeta() : null
  }

  /** @returns {string|null} */
  get notebook() {
    const connection = this.#bound()
    return connection ? connection.uuid : null
  }

  /** @returns {string} */
  get notebookName() {
    const connection = this.#listing()
    return connection ? connection.name : ''
  }

  /** @returns {ReadonlyArray<NotebookPage>} */
  get pages() {
    const connection = this.#listing()
    return connection ? connection.pages : NotebookPageLink.#NO_PAGES
  }

  /** @returns {Readonly<Record<string, any>>|null} */
  get attrs() {
    const connection = this.#following()
    if (!connection) return null
    if (this.#attrs === null) this.#readAttrs(connection)
    return this.#attrs
  }

  /** @returns {boolean} */
  canTranscribe() {
    const connection = this.#bound()
    return !!connection && connection.provider.canTranscribe()
  }

  transcribe() {
    const connection = this.#bound()
    if (connection && this.#pageId !== null) connection.provider.requestRetry(this.#pageId)
  }

  /** @returns {NotebookConnection|null} the connection answering; null before bind and once ended */
  #bound() { return this.#connection && !this.#ended ? this.#connection : null }

  /** @returns {NotebookConnection|null} the connection answering, following its notebook from now on; null before bind and once ended */
  #following() {
    const connection = this.#bound()
    if (connection) connection.follow()
    return connection
  }

  /** @returns {NotebookConnection|null} as #following, the holder told from now on that the notebook's name or pages changed */
  #listing() {
    const connection = this.#following()
    if (connection) this.#readsListing = true
    return connection
  }

  /**
   * Reads the page's attrs from `connection` again; a page its notebook no longer holds keeps those held.
   * @param {NotebookConnection} connection @returns {boolean} whether they differ from those held
   */
  #readAttrs(connection) {
    const block = /** @type {any} */ (connection.provider.getBlock(/** @type {string} */ (this.#pageId)))
    if (!block || !block.attrs) return false
    const key = JSON.stringify(block.attrs)
    if (this.#attrs !== null && key === this.#attrsKey) return false
    this.#attrs = block.attrs
    this.#attrsKey = key
    return true
  }

  /** @returns {boolean} whether the link was released or lost */
  get ended() { return this.#ended }

  /**
   * The link answers for the page `pageId` over `connection`: its holder hears
   * the notebook's feed from now on.
   * @param {NotebookConnection} connection @param {string} pageId
   */
  bind(connection, pageId) {
    if (this.#ended) return
    this.#connection = connection
    this.#pageId = pageId
    connection.provider.subscribeFeed(this.#listener)
    this.#ready()
  }

  /**
   * The notebook's model changed: `listed` says whether its name or pages did, and `ids` names the
   * pages that changed, null for all of them. The page's attrs are read again when the holder has
   * read them and the page is among those, and a bound holder that hears it is told when what it
   * has read changed.
   * @param {boolean} listed @param {ReadonlyArray<string>|null} ids
   */
  notebookChanged(listed, ids) {
    const connection = this.#bound()
    if (!connection) return
    const page = this.#attrs !== null && (ids === null || ids.includes(/** @type {string} */ (this.#pageId))) && this.#readAttrs(connection)
    if (!(page || (listed && this.#readsListing)) || typeof this.#listener.onNotebookChanged !== 'function') return
    this.#listener.onNotebookChanged()
  }

  /** The host can no longer answer for the page. */
  lose() {
    if (this.#end()) this.#lost()
  }

  release() {
    if (this.#end()) this.#released(this)
  }

  /** @returns {boolean} whether the link was live until now */
  #end() {
    if (this.#ended) return false
    this.#ended = true
    if (this.#connection) this.#connection.provider.unsubscribeFeed(this.#listener)
    return true
  }

  /** @param {string} pageId @param {string} [renderer] @returns {Promise<InkPageAnswer>} */
  loadPage(pageId, renderer) {
    const provider = this.#answering()
    return provider ? provider.loadPage(pageId, renderer) : Promise.reject(new Error('ink-page ' + pageId + ': the page cannot be answered'))
  }

  /** @returns {Promise<boolean>} */
  noteSyncing() {
    const provider = this.#answering()
    return provider ? provider.noteSyncing() : Promise.resolve(false)
  }

  /** @param {string} pageId @param {string} key @param {string} drawing */
  keepDrawing(pageId, key, drawing) {
    const provider = this.#answering()
    if (provider) provider.keepDrawing(pageId, key, drawing)
  }

  /** @returns {InkContainerProvider|null} the provider answering; null before bind and once ended */
  #answering() {
    const connection = this.#bound()
    return connection ? connection.provider : null
  }
}

export class InkConnections {
  /** The kind word a notebook's follower model is opened with. */
  static NOTEBOOK_KIND = ContainerKind.NotebookKind

  /** @type {import('./document-service.js').DocumentService} */ #documents
  /** @type {import('./ink-provider-adapter.js').InkServices} */ #services
  /** @type {import('./container-model-feed.js').ContainerModelFeed} */ #feed
  /** @type {AddressResolver} */ #addresses
  /** @type {Map<string, NotebookConnection>} the connections links are on, by notebook */ #connections = new Map()
  /** @type {Map<string, InkContainerProvider>} the provider of each notebook mounted in a tab, by notebook */ #mounted = new Map()

  /**
   * @param {import('./document-service.js').DocumentService} documents
   * @param {import('./container-model-feed.js').ContainerModelFeed} feed the workspace's
   *   follower models, one per open container
   * @param {AddressResolver} addresses
   * @param {import('./ink-provider-adapter.js').InkServices} services the bound services a notebook opened here is reached through
   */
  constructor(documents, feed, addresses, services) {
    if (!documents || typeof documents.load !== 'function') {
      throw new ContractViolation('InkConnections: construct over the DocumentService')
    }
    if (!feed || typeof feed.open !== 'function' || typeof feed.close !== 'function') {
      throw new ContractViolation('InkConnections: construct over the ContainerModelFeed')
    }
    if (!addresses || typeof addresses.resolve !== 'function') throw new ContractViolation('InkConnections: construct with an address resolver')
    this.#documents = documents
    this.#services = services
    this.#feed = feed
    this.#addresses = addresses
  }

  /**
   * A link to the ink of the page whose address is `origin`, its notebook's
   * feed heard by `listener` (InkPagePort). A page of a notebook mounted in a
   * tab is answered at once, over that tab's connection.
   * @param {string} origin @param {InkPageListener} listener
   * @returns {import('../contract/ink-container-provider.js').InkPageLink}
   */
  page(origin, listener) {
    const link = new NotebookPageLink(listener, (released) => this.#leave(released))
    const mounted = this.#mountedPage(origin)
    if (mounted) {
      const connection = this.#connectionTo(mounted.uuid)
      connection.links.add(link)
      link.bind(connection, mounted.pageId)
      return link
    }
    this.#addresses.resolve(origin).then((target) => {
      if (link.ended) return
      if (!target || !target.found || !target.uuid || !target.blockId) {
        link.lose()
        return
      }
      this.#join(link, this.#connectionTo(target.uuid), target.blockId)
    })
    return link
  }

  /**
   * A notebook is mounted in a tab: its pages are answered over its mount's
   * provider from now on. A connection opened here to the notebook becomes the
   * mount's, whose model has taken its place. A provider that is
   * no ink provider is ignored.
   * @param {any} provider the mount's provider
   */
  adopt(provider) {
    if (!InkConnections.#offersInk(provider)) return
    const uuid = provider.getUuid()
    this.#mounted.set(uuid, provider)
    const connection = this.#connections.get(uuid)
    if (connection) connection.owned = false
  }

  /**
   * The mount of `provider` is closing, and its model with it: every link
   * answered over it is lost.
   * @param {any} provider
   */
  drop(provider) {
    if (!provider || typeof provider.getUuid !== 'function') return
    const uuid = provider.getUuid()
    if (this.#mounted.get(uuid) !== provider) return
    this.#mounted.delete(uuid)
    const connection = this.#connections.get(uuid)
    if (connection && !connection.owned) this.#end(connection)
  }

  /**
   * The container `uuid` was deleted: every link to a page of it is lost, and
   * a connection opened here to it is closed.
   * @param {string} uuid
   */
  deleted(uuid) {
    const connection = this.#connections.get(uuid)
    if (connection) this.#end(connection)
  }

  /** Every link is lost and every connection closed, mounted or opened here: nothing follows a notebook from now. */
  stop() {
    for (const connection of [...this.#connections.values()]) this.#end(connection)
    this.#mounted.clear()
  }

  /** @param {any} provider @returns {boolean} whether it answers a notebook's pages and feed */
  static #offersInk(provider) {
    return !!provider && typeof provider.getUuid === 'function' && typeof provider.loadPage === 'function' &&
      typeof provider.subscribeFeed === 'function' && typeof provider.getOrder === 'function'
  }

  /**
   * The mounted notebook page whose own address is `origin`, and its notebook.
   * @param {string} origin @returns {{uuid: string, pageId: string}|null}
   */
  #mountedPage(origin) {
    for (const [uuid, provider] of this.#mounted) {
      for (const id of provider.getOrder()) {
        const block = /** @type {any} */ (provider.getBlock(id))
        if (block && block.attrs && block.attrs.origin === origin) return { uuid, pageId: id }
      }
    }
    return null
  }

  /**
   * The connection to the notebook `uuid`: the one links are already on, else
   * its mount's, else one opened here.
   * @param {string} uuid @returns {NotebookConnection}
   */
  #connectionTo(uuid) {
    const held = this.#connections.get(uuid)
    if (held) return held
    const mounted = this.#mounted.get(uuid)
    const connection = mounted
      ? new NotebookConnection(uuid, mounted, false, Promise.resolve())
      : this.#open(uuid)
    this.#connections.set(uuid, connection)
    return connection
  }

  /**
   * Opens a connection to the notebook `uuid`: its follower model and its load,
   * which the connection is ready on.
   * @param {string} uuid @returns {NotebookConnection}
   */
  #open(uuid) {
    const model = this.#feed.open(uuid, InkConnections.NOTEBOOK_KIND)
    const provider = /** @type {InkContainerProvider} */ (/** @type {unknown} */ (new InkProviderAdapter(model, this.#documents, this.#services)))
    const connection = new NotebookConnection(uuid, provider, true, this.#documents.load(uuid).then(() => {}))
    connection.ready.catch((err) => {
      console.warn('[ink] the notebook of a page could not be reached', uuid, err)
      if (this.#connections.get(uuid) === connection) this.#end(connection)
    })
    return connection
  }

  /**
   * Puts `link` on `connection` and binds it to the page `pageId` once the
   * connection is ready, when the notebook holds that page; else it is lost.
   * @param {NotebookPageLink} link @param {NotebookConnection} connection @param {string} pageId
   */
  #join(link, connection, pageId) {
    connection.links.add(link)
    connection.ready.then(() => {
      if (link.ended || !connection.links.has(link)) return
      if (connection.provider.getBlock(pageId)) {
        link.bind(connection, pageId)
        return
      }
      this.#leave(link)
      link.lose()
    }, () => {})
  }

  /** Takes `link` off its connection, which is closed when it was opened here and no link is left on it.
   *  @param {NotebookPageLink} link */
  #leave(link) {
    for (const connection of this.#connections.values()) {
      if (!connection.links.delete(link)) continue
      if (connection.links.size === 0) this.#close(connection)
      return
    }
  }

  /** Loses every link on `connection` and closes it. @param {NotebookConnection} connection */
  #end(connection) {
    const links = [...connection.links]
    connection.links.clear()
    this.#close(connection)
    for (const link of links) link.lose()
  }

  /** Forgets `connection`, which stops following its notebook, closing its model when it was opened here.
   *  @param {NotebookConnection} connection */
  #close(connection) {
    if (this.#connections.get(connection.uuid) === connection) this.#connections.delete(connection.uuid)
    connection.unfollow()
    if (!connection.owned) return
    connection.owned = false
    this.#feed.close(connection.uuid)
  }
}
