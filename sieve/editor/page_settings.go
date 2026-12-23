package editor

import (
	"sieve/sieve/command"
	"sieve/sieve/domain"
)

// PageSettings is what the page reads of the settings and of the commands it
// may run: once at boot, and again each time the settings topic goes stale.
type PageSettings struct {
	// SpellcheckEnabled is whether spelling is checked; the page's toggle starts
	// from it and is the one that changes it.
	SpellcheckEnabled bool `json:"spellcheckEnabled"`
	// Commands is every slash command registered, in registration order; empty
	// when none is.
	Commands []command.Info `json:"commands"`
	// AssetURLPrefix is the route prefix the app serves a container's assets
	// under (domain.AssetURLPrefix).
	AssetURLPrefix domain.AssetRoute `json:"assetUrlPrefix"`
	// Smart is whether an AI CLI is configured and found (domain.TierSmart),
	// which shows the toolbar's AI controls.
	Smart bool `json:"smart"`
}

func (ws *workspaceService) PageSettings() PageSettings {
	state, commands := ws.state, ws.commands
	page := PageSettings{
		SpellcheckEnabled: true,
		Commands:          []command.Info{},
		AssetURLPrefix:    domain.AssetURLPrefix,
	}
	if state != nil {
		settings := state.LoadSettings()
		page.SpellcheckEnabled = settings.SpellcheckEnabled()
		page.Smart = settings.Tier() == domain.TierSmart
	}
	if commands != nil {
		page.Commands = commands.List()
	}
	return page
}
