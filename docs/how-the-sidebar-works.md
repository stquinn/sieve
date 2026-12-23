# How the sidebar's items work

The library tree has four items that are not folders of notes: **Notebooks** first, **Diary**
directly after it, **Chats** directly after Diary, **Buffers** last. Each is a folder-like row rendered in place by
`SideBarHandler.Render` (`requesthandlers/sidebar_handler.go`) inside its own element, and each
keeps its expansion as a folder does: an id in `Session.OpenFolders` (a `domain.TreeItem` for the
four), set through the bound `Workspace.SetFolderOpen`, which `PATCH /api/folder/{id}` calls. The sidebar search view shows none of them; it lists
notes, notebooks, buffers and chats whose name, summary, tags or content hold the query.

What the sidebar shows is typed data, answered by bound calls: order, headings, times, badges,
refusals and which rows are expanded are decided there, and a template only draws the answer, in its own words. An
item's rows are answered whether it is expanded or not; a folder's children only while it is. No list says
which row is active: the page's session does.

| Bound call | Answers | Decided in |
|---|---|---|
| `Workspace.FolderTree` | the library's folders and filed notes | `sieve/editor/sidebar_lists.go` |
| `Workspace.ChatList` | the Chats item, by day | `sieve/editor/sidebar_lists.go` |
| `Workspace.BufferList` | the Buffers item | `sieve/editor/sidebar_lists.go` |
| `Notebooks.NotebookList` | the Notebooks item and its Live row | `sieve/notebook/sidebar_lists.go` |
| `Notebooks.DiaryList` | the Diary item, by device | `sieve/notebook/sidebar_lists.go` |

| Item | Present | Template | Element | Tree id | Refetches itself |
|---|---|---|---|---|---|
| Notebooks | while Ink is enabled | `ink_sidebar.html` | `#sidebar-ink` | `ink` (`TreeNotebooks`) | `GET /ui/views/sidebar/ink` on the `ink` topic and a notebook's container events |
| Diary | while Ink is enabled and a diary chunk is held | `diary_sidebar.html` | `#sidebar-diary` | `diary` (`TreeDiary`) | `GET /ui/views/sidebar/diary`, as Notebooks |
| Chats | always | `chats_sidebar.html` | `#sidebar-chats` | `chats` (`TreeChats`) | `GET /ui/views/sidebar/chats` on a chat's container events and the containers' resync |
| Buffers | always | `buffers_sidebar.html` | `#sidebar-buffers` | `buffers` (`TreeBuffers`) | no trigger of its own |

Templates are in `frontend/src/templates/`; styles are in `sidebar.css`.

## Notebooks

- A folder-like row with its own pen icon in `--theme-accentPrimary` and a live dot while
  collapsed. It has no menu of its own.
- Expanded: the Live row (`data-ctx-type="inkLive"`), then the synced notebooks
  (`data-ctx-type="notebook"`). Their menus — and their tabs' — are built by `WorkspaceMenus` (`shell/workspace-menus.js`).
- A notebook row (`ink_note_row`, shared with Diary) carries its state as badges: `data-ink-absent`
  with "not on tablet" (`.ink-tree__absent`) when its tablet no longer lists it, and
  `data-ink-unreadable` with "needs a newer Sieve" (`.ink-tree__unreadable`) when it holds records
  this Sieve does not understand. The row is the only place that names such a notebook; Settings →
  Notebooks counts them.
- Data: `Status.NotebookList`; the fragment is served by
  `InkHandler.handleSidebar`.
- It refetches ONLY itself, so ink changes never re-render the tree; the tree's own triggers
  re-render both.
- Diary chunks are not in its list. A notebook that may not be deleted or renamed has a hidden
  `data-ink-facts` marker in its item, Notebooks or Diary, which its tab's menu reads.
- Styles: `.ink-tree*`.

## Diary

- A folder-like row with a calendar icon, `diary_icon` — the one the sidebar search also draws a
  diary chunk's hit with (the hit says so in `domain.Candidate.Type`). Its chevron expands it; the
  rest of the row opens today.
- Expanded: the chunks newest first, each named by its month (`November 2026`) and a notebook row
  to `WorkspaceMenus` (`ink_note_row`, shared with Notebooks). With several devices: a plain row
  per device opening that device's today, its chunks beneath.
- Data: `Status.DiaryList`. What a diary is and where it opens on
  a day is `docs/how-ink-works.md` §10.
- It refetches ONLY itself.
- Styles: the Ink item's `.ink-tree*` plus `.diary-tree*`.

## Chats

- A folder-like row with a speech-bubble icon, `chat_icon`, drawn as the Notebooks item is. Its
  context menu (`data-ctx-type="chats"`) offers New Chat.
- Expanded: a row per chat, most recently changed first, under quiet headings (`.chats-tree__group`)
  Today, Yesterday and Earlier, each shown only when it has rows, or "No chats yet". The grouping
  is Go's: `ChatList.add` puts each chat in the `ChatDay` of its
  `Modified` at the reader's now (a chat that does not say is Earlier). At its right a row says,
  quietly (`.chats-tree__when`), when its chat last changed: the time on the day it is read, the
  weekday on the six days before, the day and month before that.
- Each row is a CHAT row to `WorkspaceMenus` (`data-ctx-type="chat"`), opens the chat, and offers
  Open, Name now, Rename… and Delete; the chat's tab offers the same but Open, then every tab's
  verbs. Name now declares its action as data, which the shell's `ContainerActions` does: the bound
  `NameNow`, which names a chat through the `ChatNamer`. Rename… and Delete open the page's dialogs (`ItemDialogs`,
  `shell/item-dialogs.js`), which call the bound `Workspace.Rename` (`ChatService.Rename`, the
  chat's service, and its tabs; "Naming a chat" below) and `Workspace.Delete`. Delete asks first, in the
  chat's own words: it removes the chat and its files (`ChatService.Delete`, the chat's service),
  ends its open instance and closes its tab. The bound services are `sieve/bound`'s,
  reached through `ServiceContext` (`docs/frontend-packages.md`).
- Its list is a listing, not a search: `ChatService.Recent`, every chat by its `.meta`, most
  recently modified first (a body is opened only for an untitled chat's name), so a change to
  search ranking never moves it. Data:
  `Workspace.ChatList`; `GET /ui/views/sidebar/chats`
  serves the item alone.
- New Chat is `Workspace.newChat`: it creates an untitled chat through the bound
  `Editor.NewContainer('chat')` (`ChatService.New`), which returns the chat, then opens it in a tab
  (the bound `Workspace.OpenTab`). It is also File › New Chat, `Mod+Shift+N`, through
  `window.sieveWorkspace.newChat()`.
- It refetches ONLY itself, on a chat's container events, which `ChatService` raises at each
  write: a chat made, saved (a question asked, an answer written: what orders the list), named or
  described, deleted ("How each view refreshes" below).
- A chat's tab is kind `chat`, is named by `domain.Chat.Name`, and carries a CHAT tag before the
  name, in the icon's place: small, mono, in `--theme-accentTeal`, on no pill. A chat is
  never a buffer: closing its tab files nothing, and it has no keep or trash intent.
- Styles: the Ink item's `.ink-tree*`, and `.chats-tree__group` and `.chats-tree__when` in
  `sidebar.css`.

### Naming a chat

- A chat is called by its name (`domain.Chat.Title`, its `.meta` `display_name`), else by the
  opening words of its first question. Its description is kept under the keys a notebook's is
  (`domain.NoteMetadata.WriteTo`): `display_name`, `summary`, `tags`, `note_keywords`,
  `note_categories`, `note_meta_seq` (for a chat, how many answered exchanges it was of) and
  `note_named_by` (`hand`). `ChatService.Describe` and `ChatService.Rename` write them in the
  `.meta` alone: the version does not move and no snapshot is written.
- The panel beside the editor shows a chat's meta (`ContainerPanel.#chat`, `shell/container-panel.js`) in a note's words: Display name, Name you gave (a name given by hand), CLI and AI described (the `cli` and `ai_last_evaluated` keys a note's filing writes, which a description records through `DocumentMeta.RecordAiRun` and `AIService.DescribeChat` reports), Summary, Tags and Categories, then Modified and the uuid; what is not known is a dash.
- **`ChatNamer`** (`sieve/editor/chat_namer.go`) describes a chat after its first answer, and again
  each time it settles having grown: no question asked and no job of it running for
  `chat.settle_seconds` (default five minutes, Settings › Chats), counted from the chat's
  `modified`, across a restart alike. It hears a chat's job end as the `editor.ChatAnswered`
  `EditorService` publishes, reads every chat when it starts and whenever its one timer fires, and
  runs ONE AI-pool job, `AIService.DescribeChat` (task `chat-meta`), shown each answered exchange's
  question and answer (`block.ChatView.Answered`) and offered the library's top-level folders as
  categories. A chat that has not grown is not described again; one whose description failed
  waits until it grows.
- **`ChatNamer.NameNow`** describes a chat at once, and refuses in `Refusal`'s words;
  **`EditorService.Rename`** gives a name by hand (`ChatService.Rename`), which every later
  description keeps while describing the rest. A blank name hands naming back: the chat counts as
  never described, and the `ChatNamer`, hearing that `.meta` write, describes it at once.
- `ChatService.Search` matches a chat's name, summary, and keywords and categories as its tags, as a
  notebook's search does, all read from its `.meta`, and its exchanges' text for a content search;
  the `search` MCP tool says so.

## Buffers

- A folder-like row with a dashed-page icon, italic and in `--theme-muted`, a dashed rule above it
  and a count.
- Expanded: every buffer, open in a tab or not. Each row is a NOTE row to `WorkspaceMenus`
  (`data-ctx-type="note"`) and is not draggable.
- Its list is a listing, not a search: `DocumentService.Buffers`, oldest created first (one with no created time last), so a row
  does not move when its buffer is edited and a change to search ranking never moves it. Data:
  `Workspace.BufferList`; a row's intent is read from its document, and shown while a tab shows it.
- It has no trigger of its own because every change to a buffer (creation, rename, intent, filing,
  deletion) is a document's `container-updated` or `container-deleted`, on which the whole tree
  already re-renders — a trigger of its own would fetch it twice. `GET /ui/views/sidebar/buffers`
  serves the item alone.
- Styles: `.buffers-tree*`.

## How each view refreshes

A stored container (a document, a chat, a notebook) is written by its service alone, which tells Go
each write once it is on disk (`services.ContainerWritten`, `services.ContainerRemoved`: events only
Go hears). `EditorService` hears them, has the instance holding the container open, if any, take the
write in, and then tells the page: it is the one author of what the page hears of a container
(`docs/go-packages.md`, container events). The page hears two typed Wails events for it:
`container:updated` (an `editor.ContainerUpdated`: the container's report, with `created` on the
write that made it) and `container:deleted` (`uuid`, `kind`). `change` says what changed, so a
listener can tell whether it cares: `content` (its stored content was written: a save, a chat's
exchange, a notebook's page, a file changed on disk), `meta` (its `.meta` changed, or it was made)
and `location` (it was filed or moved). Whether a document is unsaved is not a container write:
only a document is dirty, and its functions publish `document:save-state` (`uuid`, `dirty`) each time it
changes (the hash of what its open shadow would write is not the `content_hash` the store stamped
in its `.meta` beside the version; nothing is counted or remembered), and a page that begins to
listen (the bound `Desktop.Listening`) is told each dirty document. A write the file watcher sees in the Library
behind the app's back (`FileStore.Changes`, `Containers.Changed`, the owning service's
`StoreChanged`) is told as `content`, `meta`, or deleted, an open container's
included. `InvalidationService` publishes each as a DOM
event on `document` (`sieve:document-save-state` for a document's dirtiness), the container's report and the update's fields flattened into its detail, and
a view that lists one kind filters on it. What is not a container's write is a
`workspace:invalidate` event naming a `Topic`: `settings`, `library`, `folders` (a folder
made, renamed or deleted), `assets` (a file kept beside a container) and `ink` (the link, its
numbers, what a tablet offers, a sync's progress, the Live view). When the page begins to listen
each topic is declared stale and `sieve:containers-resync` is published, for a view on no topic.
A write of the session is a `session:updated` event, published as `sieve:session-updated` with `detail.parts`
naming what it changed (`tabs`, `panels`, `layout`, `tree`, `view`; `domain.Session.Changes`) and `detail.session`, the
session whole as the page paints it (`editor.PageSession`); a view filters on the parts it shows, and the page
publishes it naming every part, with no session, when it begins to listen. It is also published, naming `tabs`,
when a write of a container a tab shows changes what the tab paints, and when a removed container's tabs close.
Each session carries a `revision`, and the page takes none not newer than the one it holds.

| View | Shows | Refetches on |
|---|---|---|
| The tree (`#htmx-sidebar`, `index.html`) | folders, notes and buffers by name, filed or not | `sieve:invalidate-folders`, which `DocumentService` publishes when a folder is made, renamed or deleted; `sieve:container-updated` (a `meta` or `location` change) and `sieve:container-deleted`, filtered `[detail.kind=='note'\|\|detail.kind=='buffer']` |
| Notebooks, Diary, Settings → Notebooks (`SettingsDialog`, while it is open) | the link, the last session, companions, the unreadable count; each notebook's name, pages, badges | `sieve:invalidate-ink`; both container events filtered `[detail.kind=='digital-note']`, an update on every `change` but `content` |
| Chats | each chat's name, newest saved first | `sieve:containers-resync`; both container events filtered `[detail.kind=='chat']`, an update on every `change` but `content` |
| The panel beside the editor (`ContainerPanel`, `shell/container-panel.js`, in `#meta-panel`) | the active tab's container: Meta, History, Assets | painted from the bound `Editor.ContainerPanel`, read when another tab is active, on `sieve:invalidate-assets`, `sieve:container-membership-changed` and `sieve:containers-resync`, and on `sieve:container-updated` of the uuid shown: every `change`, but of `content` only for a document, whose save is a version. Its save dot is painted in place from `SaveStates` |
| The tab strip (`TabStrip`, `shell/tab-strip.js`) | the open tabs, each container's name, kind, filed state, intent, mode | painted by the `Workspace` from each session it is given: the session of every `session:updated`, a session verb's answer, and the bound `Workspace.Session` it reads at boot. Its edited marks and the status bar's save state are painted in place from `SaveStates`, which hears `document:save-state` (`dirty`) |

Every `sieve:container-updated` trigger names a `detail.change`: one that names none refetches on
every save. Every trigger also names `from:document`.

## How a new name reaches a tab

A container's `container:updated` carries what it now is, as `EditorService` read it once the
write was taken in. `InvalidationService` publishes it as
`sieve:container-updated`, and the `Workspace` hands it to the model mounted for that uuid
(`ContainerModel.applyContainerUpdate`). When the session holds that uuid and the update is a
`meta` or `location` change, or names the container other than the session does, the `Workspace`
reads the session again (the bound `Workspace.Session`, which names each tab from its container)
and the strip paints it: the tab's `[data-tab-label]` text and its `data-ctx-name`.
