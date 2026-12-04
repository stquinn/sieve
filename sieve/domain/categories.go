package domain

import "sieve/store"

// The categories that define where Sieve data lives.
//
//	Constant     Isolation  Key          FileStore resolved path
//	──────────   ─────────  ───          ──────────────────────────────────
//	Library      Shared     "store"      {root}/store/
//	WorkingCopy  Isolated   "buffers"    {root}/{hostname}/buffers/
//	State        Isolated   "config"     {root}/{hostname}/config/
//	Blocks       Shared     "blocks"     {root}/blocks/
//	DigitalInk   Shared     "digitalink" {root}/digitalink/
//	Chats        Shared     "chats"      {root}/chats/
//
// Note: Library uses Key "store" rather than "library" to match the existing
// on-disk layout. Renaming requires a storage migration — decision deferred.
var (
	// LibraryCategory holds filed notes. Shared across all hosts.
	LibraryCategory = store.Category{Key: "store", DisplayName: "Library", MetaEnabled: true, Isolation: store.Shared}
	// WorkingCopy holds in-progress buffers. Scoped to the current host.
	WorkingCopy = store.Category{Key: "buffers", DisplayName: "Working Copy", MetaEnabled: true, Isolation: store.Isolated}
	// Blocks is where a notebook was born before DigitalInk, and where
	// NotebookService still finds one. Shared across all hosts.
	Blocks = store.Category{Key: "blocks", DisplayName: "Blocks", MetaEnabled: true, Isolation: store.Shared}
	// DigitalInk holds the notebooks of Digital Ink. Shared across
	// all hosts. It keeps no version history.
	DigitalInk = store.Category{Key: "digitalink", DisplayName: "Digital Ink", MetaEnabled: true, Isolation: store.Shared, NoHistory: true}
	// Chats holds chats, a directory per chat holding its files. Shared across all hosts.
	// It keeps no version history.
	Chats = store.Category{Key: "chats", DisplayName: "Chats", MetaEnabled: true, Isolation: store.Shared, NoHistory: true}
	// State holds application state (settings, session). Scoped to the current host.
	State = store.Category{Key: "config", DisplayName: "State", MetaEnabled: false, Isolation: store.Isolated}
	// Prompts holds each AI task's addendum. Scoped to the current host.
	Prompts = store.Category{Key: "prompts", DisplayName: "Prompts", MetaEnabled: false, Isolation: store.Isolated}
)

// NotebookCategories are the categories a notebook can be in: DigitalInk, where it is born,
// Blocks, where one was born before it, and every one a notebook can be moved to.
var NotebookCategories = []store.Category{Blocks, DigitalInk, LibraryCategory, WorkingCopy}
