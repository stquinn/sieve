package services

import (
	"sync"

	"sieve/sieve/domain"
)

// searchTexts holds, per document uuid, the searchable texts of its blocks as
// read from the content whose hash is stored beside them. An entry answers
// only for that content hash; a document whose content is another reads as
// absent. The lock is held to read or write an entry and never while a body
// is parsed, so two searches that miss one document may both parse it and the
// later store replaces the earlier with the same texts. The zero value is
// ready to use.
type searchTexts struct {
	mu      sync.Mutex
	entries map[string]searchTextsEntry
}

// searchTextsEntry is one document's texts and the content hash they were
// read from.
type searchTextsEntry struct {
	hash  string
	texts []domain.BlockText
}

// For returns the texts held for uuid when they were read from content with
// hash. An empty hash is never held.
func (t *searchTexts) For(uuid, hash string) ([]domain.BlockText, bool) {
	if hash == "" {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.entries[uuid]
	if !ok || entry.hash != hash {
		return nil, false
	}
	return entry.texts, true
}

// Store holds texts for uuid, read from content with hash, replacing what was
// held for it. An empty hash stores nothing.
func (t *searchTexts) Store(uuid, hash string, texts []domain.BlockText) {
	if hash == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.entries == nil {
		t.entries = map[string]searchTextsEntry{}
	}
	t.entries[uuid] = searchTextsEntry{hash: hash, texts: texts}
}

// Drop forgets what is held for each of uuids.
func (t *searchTexts) Drop(uuids ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, uuid := range uuids {
		delete(t.entries, uuid)
	}
}
