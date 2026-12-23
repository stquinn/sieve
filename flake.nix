{
  description = "Sieve - scratchpad-first thinking tool";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  # Linux only: the macOS app is built by .github/workflows/release.yml on a
  # hosted runner, without this flake.
  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachSystem [ "x86_64-linux" "aarch64-linux" ] (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};

        inherit (pkgs) lib;

        # The GTK4 / WebKitGTK 6.0 stack Wails v3 builds and runs against.
        linuxLibs = with pkgs; [
          gtk4
          webkitgtk_6_0
          glib
          libsoup_3
          pango
          cairo
          gdk-pixbuf
          gsettings-desktop-schemas
        ];

        # Go's asynchronous preemption signals (SIGURG) interrupt the GTK and WebKit
        # threads Wails runs inside cgo calls, and those libraries do not retry every
        # syscall a signal interrupts. Every way of running the app sets this.
        goDebug = "asyncpreemptoff=1";

        # `sieve-run <binary> [args…]` runs a Sieve binary built in the devShell with
        # the environment the packaged app gets from wrapGAppsHook4, scoped to that one
        # process. It is a store package so its path survives nix-direnv's cached
        # shell. The devShell exports its path as SIEVE_LAUNCHER, which the Linux
        # `run` task (build/linux/Taskfile.yml) puts in front of the binary.
        #
        # Nothing here is exported shell-wide. A library or GL path on the shell's
        # environment reaches every other process in it: with nix's glibc on
        # LD_LIBRARY_PATH, the CI runner's own Ubuntu binaries (git, npm's prebuilt
        # esbuild/rollup) load nix's libc.so.6 and crash. The binary needs
        # no LD_LIBRARY_PATH: the devShell's linker records the rpath of every
        # library it links.
        #
        # - XDG_DATA_DIRS: GTK4's GSettings schemas. Without a portal, GTK4's file
        #   chooser reads org.gtk.gtk4.Settings.FileChooser and aborts when the schema
        #   is not installed. An unset XDG_DATA_DIRS means /usr/local/share:/usr/share,
        #   which is kept.
        # - GIO_EXTRA_MODULES: dconf's GSettings backend. nix's glib loads no backend
        #   of the host's, and without this one every setting reads as its default.
        # - GDK_PIXBUF_MODULE_FILE: librsvg's loader, so GTK can draw SVG icons.
        # - Off NixOS, nix's GL stack finds no drivers: its search paths are baked to
        #   /run/opengl-driver, which only NixOS creates, and WebKit's EGL init fails
        #   ("Could not create default EGL display: EGL_BAD_PARAMETER"). The three
        #   loaders are pointed at this closure's mesa, whose userspace driver talks
        #   to the kernel's DRM directly, so no host library is loaded.
        sieveRun = pkgs.writeShellScriptBin "sieve-run" ''
          export XDG_DATA_DIRS="${lib.concatMapStringsSep ":" (p: "${p}/share/gsettings-schemas/${p.name}") [ pkgs.gtk4 pkgs.gsettings-desktop-schemas ]}:''${XDG_DATA_DIRS:-/usr/local/share:/usr/share}"
          export GIO_EXTRA_MODULES="${pkgs.dconf.lib}/lib/gio/modules''${GIO_EXTRA_MODULES:+:$GIO_EXTRA_MODULES}"
          export GDK_PIXBUF_MODULE_FILE="${pkgs.librsvg}/lib/gdk-pixbuf-2.0/2.10.0/loaders.cache"
          export GODEBUG="${goDebug}''${GODEBUG:+,$GODEBUG}"
          if [ ! -e /etc/NIXOS ]; then
            export LIBGL_DRIVERS_PATH="${pkgs.mesa}/lib/dri"
            export GBM_BACKENDS_PATH="${pkgs.mesa}/lib/gbm"
            export __EGL_VENDOR_LIBRARY_FILENAMES="${pkgs.mesa}/share/glvnd/egl_vendor.d/50_mesa.json"
          fi
          exec "$@"
        '';

        # `sieve-headless <binary> [args…]` runs a Sieve binary where there is no
        # desktop: a CI job or an agent's pod. It supplies the two things the app
        # needs before it can open a window, and renders in software:
        #
        # - a D-Bus session bus, which the single-instance check connects to before
        #   GTK starts;
        # - an X display, a virtual one numbered SIEVE_DISPLAY (99 unless set), so a
        #   second process can reach it as DISPLAY=:99 to send input (xdotool) or take
        #   a screenshot (ImageMagick's import).
        #
        # The bus daemon and its session config are named by store path, because a
        # pod has neither dbus-daemon on PATH nor an /etc/dbus-1.
        #
        # WebKit's sandbox is OFF: an unprivileged pod cannot create the namespaces
        # bwrap needs, and WebKit aborts without them. Sieve renders web clips and
        # pasted HTML, so this launcher is for a throwaway store only and must never
        # be pointed at a real library; sieve-run keeps the sandbox.
        #
        # WAYLAND_DISPLAY is unset so the window can never open on a real desktop.
        # The store, the state and the config are the caller's to point somewhere
        # disposable: SIEVE_STORE, XDG_STATE_HOME, XDG_CONFIG_HOME.
        sieveHeadless = pkgs.writeShellScriptBin "sieve-headless" ''
          unset WAYLAND_DISPLAY
          export GDK_BACKEND=x11 GSK_RENDERER=cairo GTK_A11Y=none
          export WEBKIT_DISABLE_COMPOSITING_MODE=1 LIBGL_ALWAYS_SOFTWARE=1
          export WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1
          exec ${pkgs.xvfb-run}/bin/xvfb-run -n "''${SIEVE_DISPLAY:-99}" -s "-screen 0 1600x1000x24" \
            ${pkgs.dbus}/bin/dbus-run-session \
              --dbus-daemon=${pkgs.dbus}/bin/dbus-daemon \
              --config-file=${pkgs.dbus}/share/dbus-1/session.conf \
              -- ${sieveRun}/bin/sieve-run "$@"
        '';

        # The browser the end-to-end tests (frontend/e2e) drive: Playwright's WebKit.
        # npm's @playwright/test runs only the browser builds of its own version, so
        # the two are held to the same one.
        playwrightBrowsers =
          let
            pinned = (lib.importJSON ./frontend/package.json).devDependencies."@playwright/test";
            driver = pkgs.playwright-driver;
          in
          assert lib.assertMsg (pinned == driver.version)
            "frontend/package.json pins @playwright/test ${pinned}, but nixpkgs has the browsers of ${driver.version}: pin that version";
          driver.browsers.override {
            withChromium = false;
            withChromiumHeadlessShell = false;
            withFirefox = false;
            withFfmpeg = false;
          };

        # The release number, bumped with each tag (a flake cannot read tags);
        # the commit is appended so a Nix-built binary states what it was built from.
        sieveVersion = "0.46.1";
        sieveBuildVersion = "${sieveVersion}+${self.shortRev or self.dirtyShortRev or "dirty"}";

        sieve = pkgs.buildGoModule {
          pname = "sieve";
          version = sieveVersion;
          src = ./.;

          proxyVendor = true;
          vendorHash = "sha256-0ImpNgZzqDE1/+0ZCPZlmipjBJZLfoMA2igWyq/Zmtc=";

          tags = [ "production" ];

          # The root package is the app; the other packages are libraries and tools.
          subPackages = [ "." ];

          nativeBuildInputs = with pkgs; [
            pkg-config
            wrapGAppsHook4
          ];

          buildInputs = linuxLibs;

          ldflags = [ "-s" "-w" "-X main.version=${sieveBuildVersion}" ];

          postInstall = ''
            install -Dm644 build/appicon.png \
              $out/share/icons/hicolor/256x256/apps/sieve.png

            mkdir -p $out/share/applications
            cat > $out/share/applications/Sieve.desktop <<EOF
          [Desktop Entry]
          Name=Sieve
          Comment=Scratchpad-first thinking tool
          Exec=$out/bin/sieve
          Icon=$out/share/icons/hicolor/256x256/apps/sieve.png
          Type=Application
          Categories=Utility;Office;
          StartupWMClass=Sieve
          Terminal=false
          EOF
          '';

          # wrapGAppsHook4 sets XDG_DATA_DIRS, GIO_EXTRA_MODULES and
          # GDK_PIXBUF_MODULE_FILE; sieveRun says why each is needed.
          preFixup = ''
            gappsWrapperArgs+=(--set GODEBUG ${goDebug})
          '';
        };
      in
      {
        devShells.default = pkgs.mkShell {
          inputsFrom = [ sieve ];

          packages = with pkgs; [
            go
            go-task
            nodejs_22
            pkg-config
            tea # Gitea/Forgejo CLI
            wails3
            sieveRun
            sieveHeadless
            xdotool # input to a headless run
            imagemagick # `import`, a headless run's screenshots
            gcc
          ];

          shellHook = ''
            export CGO_ENABLED=1

            # A version manager on the host (mise, asdf) exports GOROOT for the Go
            # it manages. That export survives into this shell, so the devShell's
            # `go` driver reaches into the OTHER toolchain for compile/link and
            # dies with `compile: version "goX" does not match go tool version
            # "goY"`. Unset it; go finds its own GOROOT from the binary's path.
            unset GOROOT

            export SIEVE_LAUNCHER="${sieveRun}/bin/sieve-run"
            export PLAYWRIGHT_BROWSERS_PATH="${playwrightBrowsers}"
            # Mesa, for that browser alone: it draws nothing without an EGL driver,
            # and a container has none.
            export SIEVE_E2E_EGL_VENDOR="${pkgs.mesa}/share/glvnd/egl_vendor.d/50_mesa.json"

            echo "Sieve dev environment ready"
            echo "  go      $(go version)"
            echo "  wails3  $(wails3 version 2>&1 | head -1)"
            echo "  task    $(task --version 2>/dev/null)"
            echo "  node    $(node --version)"
            echo "  npm     $(npm --version)"
            echo "  tea     $(tea --version 2>/dev/null | head -1 || echo 'check tea install')"
          '';
        };
        packages.default = sieve;
      });
}
