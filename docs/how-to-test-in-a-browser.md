# How-To: Test Sieve in a Browser

`frontend/e2e/` drives the whole of Sieve in a real page: Playwright's WebKit, over the server build
(`-tags server`), with the real Go services and a library on disk behind it. It pins what a person
sees the sidebar do. A rule that one Go service or one JS class can answer for is tested there, not
here.

```bash
cd frontend
nix develop .. -c npm run e2e                      # everything
nix develop .. -c npm run e2e -- search.spec       # one file
nix develop .. -c npm run e2e -- -g "dragged"      # by name
nix develop .. -c npm run e2e -- --ui-port 9323    # pick, run and replay tests at http://localhost:9323
```

It needs `npm ci` once. The browser is in the devShell (`PLAYWRIGHT_BROWSERS_PATH`), with the Mesa it
draws with in software (`SIEVE_E2E_EGL_VENDOR`), so it needs no graphics card; never run
`playwright install`. The run builds what it needs into `tmp/e2e/`. A run opens no window: the devShell's WebKit
has none, so `--headed` and `--debug` fail, and `--ui-port` is the way to watch: select a test in
the list, press the triangle on its row, and the preview follows it. Then click its steps under Actions. With no
test selected the preview stays empty. A failed test leaves a screenshot
and a description of the page in `tmp/e2e/results/`.

## The parts

| File | What it is |
|---|---|
| `sieve-app.js` | One run of Sieve in a temporary folder that is also its home. Its `PATH` leads nowhere, so it can start no AI CLI |
| `library.js` | What the library holds. `note`, `buffer`, `chat` and `folder` write through `tools/seedlibrary`, before Sieve starts or behind its back while it runs; `call` calls a bound method from the page |
| `sidebar.js`, `panel.js` | The sidebar, and the panel beside the editor, as a reader finds them. The only files that may name an element id, class or attribute |
| `tablet.js` | `tools/inkcompanion`, paired over TCP |
| `fixtures.js` | `app`, `library`, `sidebar` and `open`, new for each test |
| `warm-up.js` | Runs once, before the rest: draws the menu and the dialogs, so the browser compiles its effects alone and not inside a test's time |

## Writing a test

- Fill the library, `await open()`, act, and expect what appears.
- Find things by role, name and visible text, so a test outlives the markup it was written against.
- Wait on what appears, never on time.
- One test shows one behaviour a person would name.

## What it does not show

- Playwright's WebKit is not WebKitGTK. A change to focus, scrolling, painting or the clipboard is
  still looked at in the real app.
- The server build has no window: menus, native dialogs, the clipboard and quitting are not there.

## Upgrading

npm's `@playwright/test` runs only the browser of its own version, so `frontend/package.json` pins
exactly the version of nixpkgs' `playwright-driver`. When a `flake.lock` update moves it, the
devShell refuses to start and names the version to pin.
