package main

import (
	"embed"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"

	"sieve/config"
	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/notebook"
	"sieve/sieve/services"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// version is the release version shown in the About dialog. It defaults to
// "dev" for local builds and is overridden at build time via the release
// workflow with -ldflags "-X main.version=<git tag>".
var version = "dev"

// aboutMessage is the license/copyright line shared by both About surfaces:
// the macOS About panel (Options.Description) and the Linux/Windows Help >
// About dialog.
const aboutMessage = "Apache-2.0 · © 2026 Stephen Quinn\ngithub.com/stquinn/sieve\n\nOpen-source credits: Help → Open Source Licenses"

//go:embed themes/*.json
var themes embed.FS

//go:embed build/appicon.png
var icon []byte

// localhostBridge is the handler on the loopback TCP listener. It fronts the
// one assembled router with an allow-list, because that listener is reachable
// by the contained AI CLI subprocess (#83) and must expose only /mcp, the CLI's
// whole reason for being given the URL (the MCP base URL is this listener).
// Everything else — every view, every operation, every byte — is served only
// through the Wails asset server, where the CLI cannot reach it.
//
// /mcp is matched EXACTLY, not by a prefix: an unrouted path falls through
// chi's NotFound to handleIndex, which answers 200 with the whole app shell —
// the store root, the session, the command surface — on the one listener the
// contained CLI can reach.
type localhostBridge struct{ api http.Handler }

func (b localhostBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Match on the cleaned path so "/mcp/../api/settings" cannot be smuggled
	// past the allow-list: neither net/http nor chi normalises a path for us.
	// chi mounts no normalisation either, so a raw path that ISN'T already
	// clean (a trailing slash, "/mcp/../mcp", a doubled slash, ...) would
	// pass the allow-list check here yet match no chi route, falling through
	// to handleIndex — a 200 with the full app shell. Refuse those too.
	clean := path.Clean(r.URL.Path)
	if clean != r.URL.Path {
		logger.Debug("localhost bridge: refused (unnormalised path)", "method", r.Method, "path", r.URL.Path)
		http.NotFound(w, r)
		return
	}
	if clean == "/mcp" {
		b.api.ServeHTTP(w, r)
		return
	}
	logger.Debug("localhost bridge: refused", "method", r.Method, "path", r.URL.Path)
	http.NotFound(w, r)
}

func main() {
	// On Linux, WebKit2GTK reinstalls its SIGSEGV handler without SA_ONSTACK
	// after certain internal operations. This fixer goroutine re-adds the flag
	// every 20ms so Go's signal trampoline keeps working as a chained handler.
	startSignalFixer()

	cliArg := ""
	if len(os.Args) > 1 {
		cliArg = os.Args[1]
	}
	recorder := config.Recorder{}
	libSvc := services.NewLibraryService(recorder, recorder.ValidateStore)

	app := NewApp(libSvc)
	// What every library's provider is built with from outside it: the run's job
	// tracker, the App as the page's events, and the drawer that asks the page.
	// MCPOrigin is set once the loopback listener has bound, before any library
	// opens.
	wiring := &sieve.Wiring{
		Jobs:       services.NewJobTracker(app),
		Containers: app,
		State:      app,
		Prompts:    app,
		Ink:        app,
		Blocks:     app,
		Marks:      app,
		InkStrokes: app,
		Commands:   app,
		Drawer:     notebook.NewPageDrawRequests(app),
		Disk:       app,
		Themes:     themes,
	}
	app.orch = sieve.NewLifecycleOrchestrator(libSvc, wiring, app.libraryOpened, app, cliArg, os.Getenv("SIEVE_STORE"))
	api, err := newAPIHandler(app)
	if err != nil {
		logger.Error("failed to init API handler", "err", err)
		os.Exit(1)
	}

	// Loopback listener carrying the MCP endpoint the contained CLI dials, which
	// the Wails asset server cannot. See localhostBridge for why the surface is
	// an allow-list.
	devPort := os.Getenv("SIEVE_DEV_PORT")
	if devPort == "" {
		devPort = "0"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+devPort)
	if err != nil {
		logger.Warn("failed to start loopback listener", "err", err)
	} else {
		port := ln.Addr().(*net.TCPAddr).Port
		wiring.MCPOrigin = fmt.Sprintf("http://127.0.0.1:%d", port)
		logger.Info("Loopback listener started", "addr", ln.Addr().String(), "port", port)
		go func() {
			if err := http.Serve(ln, localhostBridge{api: api}); err != nil && err != http.ErrServerClosed {
				logger.Error("loopback listener error", "err", err)
			}
		}()
	}

	wailsApp := application.New(application.Options{
		Name:        "Sieve",
		Description: "Version " + version + "\n\n" + aboutMessage,
		Icon:        icon,
		Services:    app.orch.Bound().All(),
		ShouldQuit:  app.quitRequested,
		Assets: application.AssetOptions{
			Handler: api,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               "sieve-app-6f3a2b1c",
			OnSecondInstanceLaunch: app.secondInstanceLaunched,
		},
		Linux: application.LinuxOptions{
			ProgramName: "Sieve",
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	wailsApp.Menu.SetApplicationMenu(app.buildMenu())
	app.attach(wailsApp, application.WebviewWindowOptions{
		Title:              "Sieve",
		Width:              1200,
		Height:             800,
		MinWidth:           800,
		MinHeight:          500,
		BackgroundColour:   application.NewRGB(26, 27, 38),
		EnableFileDrop:     true,
		UseApplicationMenu: true,
		Linux: application.LinuxWindow{
			Icon:             icon,
			WebviewGpuPolicy: application.WebviewGpuPolicyAlways,
		},
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBar{
				HideToolbarSeparator: true,
			},
			Appearance: application.NSAppearanceNameDarkAqua,
		},
	})

	if err := wailsApp.Run(); err != nil {
		logger.Error("application exited with an error", "err", err)
		os.Exit(1)
	}
}
