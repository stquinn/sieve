// @ts-check
// The page's entry: the ServiceContext first, with the desktop app's runtime and
// the bindings loading as this module's imports, then the workspace over it,
// exposed as `window.sieveWorkspace` before any DOMContentLoaded listener runs,
// then what acts on the library and on the menu. A page the desktop app does
// not host fails to load this module and has no workspace.

import { ServiceContext } from './service-context.js'
import { SieveWorkspace } from './workspace.js'
import { LibraryActions } from './library-actions.js'
import { MenuCommands } from './menu-commands.js'

const services = new ServiceContext()
const workspace = new SieveWorkspace(services)
window.sieveWorkspace = workspace
const library = new LibraryActions(document, services.library, services.desktop, () => workspace.flushSave(), workspace.jobs).attach()
new MenuCommands(services, workspace, library).attach()

// The views are told what they missed LAST: they hear it through the DOM
// listeners the boots above install.
workspace.bootSettings()
workspace.startTabbar(); workspace.bootChrome(); workspace.bootEditorLifecycle()
workspace.bootEvents()
