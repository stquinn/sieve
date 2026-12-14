// @ts-check
// The page's entry: the ServiceContext first, with the desktop app's runtime and
// the bindings loading as this module's imports, then the workspace over it,
// exposed as `window.sieveWorkspace` before any DOMContentLoaded listener runs.
// A page the desktop app does not host fails to load this module and has no
// workspace.

import { ServiceContext } from './service-context.js'
import { SieveWorkspace } from './workspace.js'

const workspace = new SieveWorkspace(undefined, new ServiceContext())
window.sieveWorkspace = workspace

// The push channel is dialled LAST: its first frame arrives the moment the socket
// connects, and its consumers are the DOM listeners the boots above install.
// Dialling first would publish into a page where nothing is listening yet.
workspace.startTabbar(); workspace.bootChrome(); workspace.bootEditorLifecycle()
if (typeof WebSocket === 'function') workspace.bootPushChannel()
