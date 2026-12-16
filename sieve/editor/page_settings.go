package editor

import (
	"sieve/sieve/command"
	"sieve/sieve/domain"
)

// PageSettings is what the page reads once, at boot, of the settings and of
// the commands it may run.
type PageSettings struct {
	// SpellcheckEnabled is whether spelling is checked; the page's toggle starts
	// from it and is the one that changes it.
	SpellcheckEnabled bool `json:"spellcheckEnabled"`
	// MaxAttachmentBytes is the largest file the page attaches, the default
	// applied: it refuses a larger one before it reads it.
	MaxAttachmentBytes int `json:"maxAttachmentBytes"`
	// Commands is every slash command registered, in registration order; empty
	// when none is.
	Commands []command.Info `json:"commands"`
	// AssetURLPrefix is the route prefix the app serves a container's assets
	// under (domain.AssetURLPrefix).
	AssetURLPrefix domain.AssetRoute `json:"assetUrlPrefix"`
}

func (es *editorService) PageSettings() PageSettings {
	es.mu.RLock()
	state, commands := es.state, es.commands
	es.mu.RUnlock()
	page := PageSettings{
		SpellcheckEnabled:  true,
		MaxAttachmentBytes: domain.DefaultMaxAttachmentBytes,
		Commands:           []command.Info{},
		AssetURLPrefix:     domain.AssetURLPrefix,
	}
	if state != nil {
		settings := state.LoadSettings()
		page.SpellcheckEnabled = settings.SpellcheckEnabled()
		page.MaxAttachmentBytes = settings.AttachmentCeilingBytes()
	}
	if commands != nil {
		page.Commands = commands.List()
	}
	return page
}
