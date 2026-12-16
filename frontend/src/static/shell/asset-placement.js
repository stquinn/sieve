// @ts-check
// Places an asset from the Assets tab into the active document: Insert at the
// caret, or drag to a block boundary. Both send the SAME paste and differ only in
// where it lands, which is the lens's to decide.
//
// The tab is server-rendered markup a swap replaces on every tab switch, so this
// listens on a stable ancestor and reads each row's data attributes at the moment
// of the gesture:
//
//   [data-asset-document]  the document the listed assets belong to
//   [data-asset-row]       one asset: data-asset-address (its absolute sieve
//                          address), data-asset-holder (the id of a block
//                          holding it whose own view a placement is built from;
//                          empty when none does), and data-asset-name (its display
//                          name for the context menu header)
//   [data-asset-insert]    the row's Insert button
//   [data-asset-export]    the row's Export button
//   [data-asset-delete]    the row's Delete button, disabled with the reason as
//                          its title while a block holds the asset
//
// A double-click on a row, outside its buttons, opens the asset as the context
// menu's Open does. A row offers Insert, drag and Delete only where its container takes writes; a
// row of a read-only container carries none of them, and its context menu offers
// only what the row does.

import { ASSET_DRAG_TYPE } from '../contract/container-provider.js'

/** @typedef {import('../contract/container-provider.js').ContentEntry} ContentEntry */

export class AssetPlacement {
  /** @type {{activeTab: any, activeBlockEditor: () => any}} */ #ws
  /** @type {Readonly<import('../contract/lens-host.js').LensHost>} */ #lensHost
  /** @type {EventTarget} */ #root
  /** @type {(e: Event) => void} */ #onClick
  /** @type {(e: Event) => void} */ #onDragStart
  /** @type {(e: Event) => void} */ #onContextMenu
  /** @type {(e: Event) => void} */ #onDoubleClick

  /**
   * @param {{activeTab: any, activeBlockEditor: () => any}} ws the workspace whose active tab receives placements
   * @param {Readonly<import('../contract/lens-host.js').LensHost>} lensHost what opens, reveals and exports a row's asset
   * @param {EventTarget} [root] the stable ancestor listened on (the document in the app)
   */
  constructor(ws, lensHost, root) {
    this.#ws = ws
    this.#lensHost = lensHost
    this.#root = root || document
    this.#onClick = (e) => this.#click(/** @type {MouseEvent} */ (e))
    this.#onDragStart = (e) => this.#dragStart(/** @type {DragEvent} */ (e))
    this.#onContextMenu = (e) => this.#contextMenu(/** @type {MouseEvent} */ (e))
    this.#onDoubleClick = (e) => this.#doubleClick(/** @type {MouseEvent} */ (e))
  }

  /** @returns {this} */
  attach() {
    this.#root.addEventListener('click', this.#onClick)
    this.#root.addEventListener('dragstart', this.#onDragStart)
    this.#root.addEventListener('contextmenu', this.#onContextMenu)
    this.#root.addEventListener('dblclick', this.#onDoubleClick)
    return this
  }

  /** @returns {this} */
  detach() {
    this.#root.removeEventListener('click', this.#onClick)
    this.#root.removeEventListener('dragstart', this.#onDragStart)
    this.#root.removeEventListener('contextmenu', this.#onContextMenu)
    this.#root.removeEventListener('dblclick', this.#onDoubleClick)
    return this
  }

  /**
   * The paste that places the asset `row` names in the active tab's document.
   * An asset the row names a holder for is that block's own `sieve/{kind}` view,
   * which the server places sharing the same file, description carried. Any
   * other asset — including one whose holder the tab's document no longer holds
   * — is its address as a `text/uri-list`, which the server adopts in place.
   * Null when the row is not the active document's.
   * @param {Element} row a [data-asset-row]
   * @returns {ContentEntry[]|null}
   */
  entriesFor(row) {
    const tab = this.#ws.activeTab
    const container = row.closest('[data-asset-document]')?.getAttribute('data-asset-document') || ''
    if (!tab || !container || tab.uuid !== container) return null
    const address = row.getAttribute('data-asset-address') || ''
    const holderId = row.getAttribute('data-asset-holder') || ''
    const provider = tab.mount && tab.mount.provider
    const holder = holderId && provider ? provider.getBlock(holderId) : null
    if (!holder) return address ? [{ mimeType: 'text/uri-list', content: address }] : null
    return [{
      mimeType: 'sieve/' + holder.kind,
      content: JSON.stringify(Object.assign({}, holder.attrs, { kind: holder.kind })),
      context: { container },
    }]
  }

  /** @param {Element} row */
  #insertRow(row) {
    const entries = this.entriesFor(row)
    const editor = this.#ws.activeBlockEditor()
    if (!entries || !editor) return
    editor.pasteEntries(entries)
  }

  /** @param {MouseEvent} e */
  #click(e) {
    if (!(e.target instanceof Element)) return
    const insertBtn = e.target.closest('[data-asset-insert]')
    if (insertBtn) {
      const row = insertBtn.closest('[data-asset-row]')
      if (row) this.#insertRow(row)
      return
    }
    const exportBtn = e.target.closest('[data-asset-export]')
    if (exportBtn) {
      const row = exportBtn.closest('[data-asset-row]')
      const address = row?.getAttribute('data-asset-address') || ''
      if (address) this.#export(address)
    }
  }

  /** Asks the desktop to save a copy of the file `address` names. @param {string} address */
  #export(address) {
    this.#lensHost.desktop.ExportAsset(address).catch((err) => console.warn('[asset-placement] the file exports nothing:', address, err))
  }

  /** @param {MouseEvent} e */
  #doubleClick(e) {
    if (!(e.target instanceof Element) || e.target.closest('button')) return
    const row = e.target.closest('[data-asset-row]')
    const address = row?.getAttribute('data-asset-address') || ''
    if (!address) return
    e.preventDefault()
    this.#lensHost.tabs.open(address)
  }

  /** @param {DragEvent} e */
  #dragStart(e) {
    const row = e.target instanceof Element ? e.target.closest('[data-asset-row][draggable="true"]') : null
    if (!row || !e.dataTransfer) return
    const entries = this.entriesFor(row)
    if (!entries) { e.preventDefault(); return }
    e.dataTransfer.setData(ASSET_DRAG_TYPE, JSON.stringify(entries))
    e.dataTransfer.effectAllowed = 'copy'
  }

  /** @param {MouseEvent} e */
  #contextMenu(e) {
    const row = e.target instanceof Element ? e.target.closest('[data-asset-row]') : null
    if (!row) return
    e.preventDefault()
    const address = row.getAttribute('data-asset-address') || ''
    const name = row.getAttribute('data-asset-name') || ''
    const insertBtn = row.querySelector('[data-asset-insert]')
    const deleteBtn = /** @type {HTMLButtonElement|null} */ (row.querySelector('[data-asset-delete]'))

    const items = []
    if (name) items.push({ type: 'header', label: name })
    items.push({
      label: 'Open',
      action: () => {
        if (address) this.#lensHost.tabs.open(address)
      },
    })
    items.push({
      label: 'Show in Files',
      action: () => {
        if (address) {
          this.#lensHost.desktop.RevealAsset(address).catch((err) => console.warn('[asset-placement] the file reveals nothing:', address, err))
        }
      },
    })
    items.push({
      label: 'Export…',
      action: () => {
        if (address) this.#export(address)
      },
    })
    items.push({
      label: 'Copy Address',
      action: () => {
        if (address && typeof navigator !== 'undefined' && navigator.clipboard) {
          navigator.clipboard.writeText(address).catch(() => {})
        }
      },
    })
    if (insertBtn || deleteBtn) items.push({ type: 'divider' })
    if (insertBtn) {
      items.push({
        label: 'Insert',
        action: () => {
          this.#insertRow(row)
        },
      })
    }
    if (deleteBtn) {
      items.push({
        label: 'Delete…',
        disabled: deleteBtn.disabled,
        hint: deleteBtn.getAttribute('title') || '',
        cls: 'ctx-item--danger',
        action: () => {
          if (!deleteBtn.disabled) deleteBtn.click()
        },
      })
    }

    const rootDoc = (this.#root instanceof Document ? this.#root : (this.#root instanceof Element ? this.#root.ownerDocument : document)) || document
    rootDoc.dispatchEvent(new CustomEvent('sieve:contextmenu', {
      detail: { x: e.clientX, y: e.clientY, context: { type: 'sieveBlock', items } },
    }))
  }
}
