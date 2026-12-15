package main

import (
	"embed"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"strings"

	"sieve/config"
	"sieve/logger"
	"sieve/requesthandlers"
	"sieve/sieve"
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
// by the contained AI CLI subprocess (#83) and must expose only what the app
// genuinely cannot serve any other way:
//
//   - /mcp — the CLI's whole reason for being given the URL (app.go points the
//     MCP base URL at this listener).
//   - the two WebSocket wires. Wails serves the app through a custom URI scheme
//     on Linux/WebKitGTK, which cannot carry a WebSocket upgrade, so both wires
//     dial loopback instead (see index.html's __sieveDevServerPort).
//
// Everything else — every view, every operation, every byte — is served only
// through the Wails asset server, where the CLI cannot reach it.
//
// The wires are matched EXACTLY, not by a "/api/ws/" prefix: an unrouted path
// under that prefix falls through chi's NotFound to handleIndex, which answers
// 200 with the whole app shell — the store root, the session, the command
// surface — on the one listener the contained CLI can reach. A third wire is
// therefore a deliberate line here, which is the point.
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
	// The document wire's uuid is the only variable segment on the whole
	// allow-list. A bare "/api/ws/document/" cannot reach the prefix test —
	// path.Clean strips the trailing slash, so the normalisation gate above
	// already refused it — which leaves the prefix matching a non-empty segment
	// only, and chi never sees an empty {uuid}.
	if clean == "/mcp" || clean == "/api/ws/workspace" || strings.HasPrefix(clean, "/api/ws/document/") {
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

	// The job tracker is built first because the broadcast needs it as a
	// constructor argument (jobsFrame reads it from socket goroutines). Its
	// Notify is wired right after: a method value naming broadcast.PushJobs,
	// taken now that broadcast exists.
	jobTracker := services.NewJobTracker()
	// The workspace push, held by everything with news: the app, the request
	// handlers, the job tracker and every library's services. It outlives every
	// socket that joins it, and reads a container through the provider of the
	// library open now, which the App gives it as each library opens.
	broadcast := requesthandlers.NewWorkspaceBroadcast(jobTracker, nil)
	jobTracker.Notify = broadcast.PushJobs
	// What every library's provider is built with from outside it. MCPOrigin is
	// set once the loopback listener has bound, before any library opens.
	wiring := &sieve.Wiring{
		Jobs:   jobTracker,
		Events: broadcast,
		Ink:    broadcast,
		Drawer: requesthandlers.NewInkPageDrawer(broadcast.Requests()),
		Disk:   broadcast,
		Themes: themes,
	}
	app := NewApp(broadcast, libSvc)
	app.orch = sieve.NewLifecycleOrchestrator(libSvc, wiring, app.libraryOpened, cliArg, os.Getenv("SIEVE_STORE"))
	// Before the router is assembled: the WS upgrade gate is built with whatever
	// the token is at Mount time, and the app shell is rendered with it. Without a
	// token every upgrade — the app's own included — is refused, so a failure here
	// is a dead UI rather than an open one, and it says so at startup.
	if err := app.mintWSToken(); err != nil {
		logger.Error("failed to mint the websocket token", "err", err)
		os.Exit(1)
	}
	api, err := newAPIHandler(app, broadcast)
	if err != nil {
		logger.Error("failed to init API handler", "err", err)
		os.Exit(1)
	}

	// Loopback listener carrying the two things the Wails asset server cannot:
	// the MCP endpoint the contained CLI dials, and the WebSocket wires. See
	// localhostBridge for why the surface is an allow-list.
	devPort := os.Getenv("SIEVE_DEV_PORT")
	if devPort == "" {
		devPort = "0"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+devPort)
	if err != nil {
		logger.Warn("failed to start loopback listener", "err", err)
	} else {
		app.DevServerPort = ln.Addr().(*net.TCPAddr).Port
		wiring.MCPOrigin = fmt.Sprintf("http://127.0.0.1:%d", app.DevServerPort)
		logger.Info("Loopback listener started", "addr", ln.Addr().String(), "port", app.DevServerPort)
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
		Services:    append([]application.Service{application.NewService(app)}, app.orch.Bound().All()...),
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
