package domain_test

import (
	"testing"

	"sieve/sieve/domain"
	"sieve/store"
)

var categories = []store.Category{domain.LibraryCategory, domain.WorkingCopy, domain.State, domain.Blocks, domain.DigitalInk, domain.Chats}

func TestCategories(t *testing.T) {
	for _, tc := range []struct {
		cat         store.Category
		key, name   string
		isolation   store.IsolationLevel
		metaEnabled bool
		noHistory   bool
		flatBlocks  bool
	}{
		{domain.LibraryCategory, "store", "Library", store.Shared, true, false, false},
		{domain.WorkingCopy, "buffers", "Working Copy", store.Isolated, true, false, false},
		{domain.State, "config", "State", store.Isolated, false, false, false},
		{domain.Blocks, "blocks", "Blocks", store.Shared, true, false, false},
		{domain.DigitalInk, "digitalink", "Digital Ink", store.Shared, true, true, true},
		{domain.Chats, "chats", "Chats", store.Shared, true, true, false},
		{domain.Prompts, "prompts", "Prompts", store.Isolated, false, false, false},
	} {
		c := tc.cat
		if c.Key != tc.key || c.DisplayName != tc.name || c.Isolation != tc.isolation || c.MetaEnabled != tc.metaEnabled || c.NoHistory != tc.noHistory || c.FlatBlocks != tc.flatBlocks {
			t.Errorf("%s = %+v, want key %q, name %q, isolation %v, meta %v, no history %v", tc.name, c, tc.key, tc.name, tc.isolation, tc.metaEnabled, tc.noHistory)
		}
	}
}

func TestCategoryKeysAndDisplayNamesAreDistinct(t *testing.T) {
	keys, names := map[string]bool{}, map[string]bool{}
	for _, c := range categories {
		if keys[c.Key] || names[c.DisplayName] {
			t.Errorf("duplicate category %+v", c)
		}
		keys[c.Key], names[c.DisplayName] = true, true
	}
}
