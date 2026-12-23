# How-To: Build, Bundle, Credit and Release

The procedures that are touched rarely. Day-to-day commands are in `CLAUDE.md` § Build & Dev;
running CI on your own machine is `docs/how-to-test-ci-locally.md`.

## 1. The dev environment

The dev env is a **nix flake**: `nix develop`, or `direnv` with `.envrc` = `use flake`. `nix develop`
is the sole entry point; there is no `shell.nix`. The devShell carries Go, Node, `wails3` (the Wails
v3 CLI, at the version `go.mod` requires), `task`, and on Linux the GTK4 / WebKitGTK 6.0 stack the
app builds against.

The devShell hook resets `CGO_ENABLED` to 1 on entry, so a command that needs it off sets it
INSIDE the shell: `nix develop -c env CGO_ENABLED=0 <cmd>`. A `CGO_ENABLED=0` build of package
`main` also needs `-tags purego`, Wails v3's cgo-free backend, which loads the GUI libraries only
at run time.

On Linux the devShell exports nothing the running app needs into the shell itself. A binary built
in it runs through `sieve-run <binary> [args…]` (on `PATH`, and its path in `SIEVE_LAUNCHER`),
which gives that one process the GSettings schemas, dconf's GSettings backend, the SVG icon loader,
`GODEBUG=asyncpreemptoff=1` and, off NixOS, nix's own mesa drivers. `flake.nix` says why each is
there. The `run` task uses it.

## 2. Wails: dev, build, bindings

The project is laid out as `wails3 init` lays one out, minus a frontend build: Go serves
`frontend/src` itself, embedded in the binary (§8). `Taskfile.yml` dispatches to
`build/linux/Taskfile.yml` or `build/darwin/Taskfile.yml`; `build/config.yml` holds the product's
identity and the `wails3 dev` watcher. Output goes to `bin/`.

| Command | What it does |
|---|---|
| `wails3 dev` | Builds a development binary, runs it, and rebuilds and restarts it when a Go file or a file under `frontend/src` changes |
| `wails3 build` | A production build (`-tags production`, stripped) at `bin/sieve`. `VERSION=<v>` stamps `main.version` |
| `wails3 package` | On Linux, `bin/sieve-linux-amd64.tar.gz`; on macOS, an ad-hoc signed `bin/sieve.app` (`wails3 task darwin:package:universal` for arm64 + amd64) |
| `nix build` | The packaged Linux app, wrapped by `wrapGAppsHook4` |
| `go generate .` | Regenerates the page's bindings (below) |

- **The library.** The app opens the library named by its first argument; else `SIEVE_STORE`, the
  most recent library or the working directory, the first that is an existing library; else it
  starts on the library picker. `wails3 dev` passes the app no arguments, so a dev session names
  its library in the environment: `SIEVE_STORE=~/notes wails3 dev`.
- **The loopback port.** The wires and `/mcp` are served on `127.0.0.1:$SIEVE_DEV_PORT`; unset, the
  OS picks a free port. That listener serves only those (`localhostBridge` in `main.go`); the app's
  pages are served only to its window.
- **The dev server.** `wails3 dev` exports `FRONTEND_DEVSERVER_URL` for a Vite-style server; the
  `run` tasks remove it, because the app serves its own frontend.
- `wails3 dev` does not run Tailwind: after a class change, `npm run css` (§3) writes
  `tailwind.css`, and that write rebuilds the app.

### Bindings

The page calls the bound `App` service through bindings generated from its Go methods into
`frontend/src/static/generated/bindings/`, committed. The one command that generates them is the
`go:generate` directive in `generate.go`; the build tasks run it, and after changing a bound method:

```bash
nix develop -c go generate .
```

CI's `build-go` job regenerates them and fails when the committed directory differs.
`frontend/src/static/shell/service-context.js` is the only code that imports them, and offers
each bound service's module as is (`docs/frontend-packages.md` §6).

## 3. Tailwind

```bash
npx tailwindcss -i frontend/src/static/input.css -o frontend/src/static/tailwind.css
```

- Content paths must include `frontend/src/templates/**/*.html` and `frontend/src/index.html`.
- `npm run css` and the `npm run dev` watcher write the same minified file.
- `tailwind.css` is committed. Tailwind scans `src/static/**/*.js` too, so a JS change can alter
  it: commit the regenerated file with the change that caused it.

## 4. Vendor bundles

Rebuild a bundle only when its dependencies change. Both commands run in `frontend/`.

### TipTap

`npm run bundle:tiptap` when TipTap core or its deps change. It emits `vendor/tiptap.js`. Custom
extensions live in `lens/extensions.js` (vanilla JS) and are NOT in the bundle.

### Prettier

`npm run bundle:prettier` when `prettier` or `prettier-plugin-java` change.

- It emits `vendor/prettier.js` (ESM — `import.meta` is load-bearing) and copies the Java parser's
  two `.wasm` files BESIDE it, because the plugin locates them with
  `new URL(name, import.meta.url)`. All three are committed.
- Nothing references it from `index.html`: `PrettierFormatter` `import()`s it on the first Format
  click.
- The bundle does not run under Node (web-tree-sitter's Node path breaks when bundled), so tests
  inject the npm packages through `PrettierFormatter`'s loader instead.
- `tree-sitter-java_orchard.wasm` is `tree-sitter-java-orchard`'s compiled grammar (MIT), a
  devDependency of the plugin that npm never installs and esbuild never reads. It is therefore
  credited from what is on disk: its MIT text is committed beside it as
  `vendor/tree-sitter-java_orchard-MIT.txt`, and its version is read from the plugin's own pin
  (`tools/gencredits` `javaGrammarEntry`).

## 5. Third-party credits

`third-party-licenses.json` (repo root, go:embed'ed, rendered by Help → Open Source Licenses) is
GENERATED. Never hand-edit it.

Regenerate only when deps change (`go.mod`, `frontend/package.json`, bundle entries) or a spelling
word list's licence does (`sieve/services/spelldata/*-LICENSE.txt`):

```bash
nix develop -c go run ./tools/gencredits    # needs network on first run
```

- The tool fails the run if a copyleft license appears in a bundled component.
- CI's `credits` job regenerates and diffs, failing the pipeline if a dep change lands without a
  regen. Releases ship the committed artifact and never regenerate.
- Sieve itself is Apache-2.0 (`LICENSE` + `NOTICE` at root).

The output must be deterministic across toolchains. Both halves of the Go stdlib entry are pinned
to make it so:

- The **version** comes from go.mod's `go` directive, not `go env GOVERSION`.
- The **license text** comes from `$GOROOT/LICENSE` only — never a walk of GOROOT, which holds
  about twenty vendored licenses whose shallowest is BoringSSL's. Nix omits the top-level
  `LICENSE`, so a walk ships OpenSSL's text as the Go stdlib's. `tools/gencredits/go-license.txt`
  is the fallback for toolchains that omit the file; `tools/gencredits/main_test.go` pins this.

## 6. Release

```bash
tools/release.sh <version>
```

It bumps `sieveVersion` in `flake.nix` (the number a Nix install reports and stamps into
`main.version` as `<version>+<commit>`), commits, tags `v<version>` and pushes both atomically.

- Never tag by hand: the Forgejo release workflow refuses a tag whose number differs from that
  constant.
- The Go module set is pinned by `vendorHash` in the same file. The credits CI job fails when a
  `go.mod`/`go.sum` change lands without the matching bump; the correct hash is in its log.

## 7. Workflows and the CI image

`.forgejo/workflows/` is the ONLY directory Forgejo reads: it stops at the first of `.forgejo/`,
`.gitea/`, `.github/` that exists.

| File | What it does |
|---|---|
| `.forgejo/workflows/ci.yml` | The 5 test jobs (`build-go` also checks the bindings), all inside the `sieve-ci` image |
| `.forgejo/workflows/publish-ci-image.yml` | Builds and publishes that image |
| `.forgejo/workflows/release.yml` | The Linux release: `wails3 package` on Ubuntu with the GTK4 / WebKitGTK 6.0 dev packages |
| `.github/workflows/release.yml` | The macOS build only (Forgejo has no Mac build agent): `wails3 task darwin:package:universal` |

`stephen/sieve-ci` is a child of ci-base. `Containerfile` starts from ci-base `latest` (agy,
claude-code, tea, git) and adds this devShell's whole closure and every locked flake input, so a
CI job enters the shell with no network.

- `publish-ci-image.yml` rebuilds it Monday nights, on any push to main changing `flake.nix`,
  `flake.lock` or `Containerfile`, and on dispatch. It probes the new tag and only then moves
  `latest`.
- Every job in `ci.yml` runs in it as `nix develop -c <cmd>`, with no setup-go, no setup-node and
  no apt.
- The app runs in it, though it has no desktop: `nix develop -c sieve-headless bin/sieve` supplies
  a D-Bus session bus and a virtual X display, numbered `SIEVE_DISPLAY` (99 unless set). A second
  process reaches the window as `DISPLAY=:99`: `xdotool` sends input and `import -window root
  shot.png` takes a screenshot; both are in the devShell. Point `SIEVE_STORE`, `XDG_STATE_HOME`
  and `XDG_CONFIG_HOME` somewhere disposable first.
- `sieve-headless` runs WebKit **without its sandbox** (an unprivileged pod cannot create the
  namespaces it needs). Sieve renders web clips and pasted HTML, so it is for a throwaway store
  only: never point it at a real library. `sieve-run` keeps the sandbox.
- `ci.yml` is deliberately NOT `--offline`: a commit that changes the flake runs once against the
  previous image, Nix fetches the difference, and the next run is warm once publish has moved
  `latest`. The publish probe is where `--offline` is enforced.

## 8. Embeds

The `go:embed` directives are in `embeds.go`. Their paths are relative to the declaring file and
cannot climb, so they stay at the repo root and are threaded into `newAPIHandler`:

- `frontend/src/templates` → Go templates
- `frontend/src/static` → static files served at `/ui/static/`
- `frontend/src/index.html` → the app shell
