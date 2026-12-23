//go:build server

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// startWith starts the App before app runs. The server build (-tags server),
// which serves Sieve to a browser for the browser tests, never raises
// ApplicationStarted.
func (a *App) startWith(*application.App) {
	a.start()
}
