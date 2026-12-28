# AGENTS.md

Mortar is a desktop mod manager for several games (`mortar games` lists the catalog; Stardew Valley, Lethal Company and The Sims 4 each exercise a different loader). Docs: [architecture](docs/architecture.md) (how it works), [design](docs/design.md) (decided, unbuilt work), [release](docs/release.md) (building the packages and cutting a release), [gui-design](docs/gui-design.md) (read before any UI change), [security](docs/security.md) (threat model, guard and test per untrusted input), [testing](docs/testing.md), [games](docs/games.md) (per-game decisions and sources the catalog cannot carry).

## Testing

- Test in the Wails dev server's browser view, and with the real game when a test needs it, always against a copied game folder (never symlinks into a real install: the SMAPI installer writes through them), stopped by its recorded PID.
- Browser self-tests use the `scripts/selftest.sh` sandbox ([HUMANS.md](HUMANS.md#run-and-build); the script's header lists every subcommand), with `restart` after changes.
- Your own sandbox (`MORTAR_SELFTEST_DIR=/var/tmp/<name>`, 2 to 6 GB) ends with `selftest.sh destroy` when the task is done.
- A sandbox folder is deleted only by `selftest.sh destroy` or `scripts/rm-sandbox.sh`, never `rm -rf`, `rmSync` or `find -delete`: its hidden display's document portal and gvfs mount the user's real shared files inside it, and a recursive delete through them deletes the originals.
- Give each hidden-display regress or matrix run its own `MORTAR_LAUNCH_SESSION` key ([cap](docs/testing.md#sandbox-game-launches)). Launch only against a sandbox copy, never on the maintainer's screen or real data.
- The maintainer owns no Steam Deck and no Valheim install; the faked gamepad and sandboxed fixtures cover them.
- Before trying a template or a changed component catalog in the sandbox, or proving anything by pid or a native dialog, read [docs/testing.md](docs/testing.md#sandbox-game-launches) § Sandbox quirks.
- `scripts/install-local.sh [--windows] [--allow-dirty]` builds committed HEAD from the working tree and installs it over the maintainer's copy. Edit no tracked file until it finishes, or the binary holds an uncommitted change under HEAD's stamp; `--allow-dirty` builds over another session's uncommitted work, which rides under that stamp.
- Builds (installers, binaries, the installed copy) run in the main checkout, never a throwaway worktree, clone or `git archive` extract (no commit stamp; ~1 GB of `/var/tmp` per fresh-clone gate). Run `git status --short` first.
- Gate-green is not QA. `bun run renders` (`renders:release` adds WebKit) drives every screen and dialog on a copy of the maintainer's data; look at the pictures it saves under `shots`. Fix what is visibly wrong (missing art, duplicates, text where icons belong, misaligned rows, dead clicks, wrong defaults, findings that would delete in-use data) before the install. A screen `renders` misses gets a render case, never a manual walk.
- A reported wrong default or behaviour is fixed only when the code path the maintainer's build takes shows it: trace the value from the Go registry through module-init order and fallbacks to the React render, fix every link, add a test that fails on the old code, and confirm in the installed build or a sandbox with the maintainer's copied settings. A stored-setting edit is not a fix.
- Site and AppStream screenshots use the default window size (`window.go` `defaultWindowWidth`×`defaultWindowHeight`, scale 1).

## Decided

- The frontend ships as one bundle read from disk: no code splitting, `lazy()` routes or chunk-size work; component names are kept. The one exception is the Lingui locale catalogs, loaded per locale so the bundle does not grow with each language.
- zalando/go-keyring is bumped in go-keyring first, with its live keyring CI green, and Mortar then bumps go-keyring: a zalando release can change how items are stored, and a Dependabot zalando bump in Mortar alone fails `TestZalandoMatchesGoKeyring` and is closed.
- Wails v3, pinned in `go.mod` (the Rethunk-AI fork), upgraded on purpose ([pin](docs/architecture.md#stack)). React, TypeScript and MUI on Vite; never Next.js.
- Translucent window (GTK4 `setTransparent()`, AppImage GTK 3 RGBA visual, Windows Acrylic) with a wallpaper backdrop under a tint, frameless with a themed title bar unless the player picks the system one, MUI dark and light themes (`frontend/src/theme/`).
- Games, stores, runtimes, sources and hosts are registries joined by the signed catalog; a game normally needs no code ([architecture](docs/architecture.md#games-and-the-catalog), [adding one](HUMANS.md#adding-a-game)).
- Brownfield: Mortar has users from 0.3.8 on, so whatever 0.3.8 or a later release wrote (profiles, settings, the store, backups, share links, CLI output that scripts read) stays readable, migrated on read when its shape changes. Formats only an earlier release wrote may be dropped. A recorded kind `suits` or `sounds` reads as the content pack, files where they are.
- A finished feature (passed its gate and sandbox regress) ships enabled: no launch flag, env var or "after the maintainer's test" gate. Publishing and store listings still need the maintainer's go. A signed catalog release (`components.yml`) may be published whenever the catalog changes, but first decode a catalog that adds a field value with `components.Decode` from the newest release at least two weeks old (`gh release list`), never one older than v0.6.0 (since 0.3.2 `Decode` skips an entry an older build cannot read), and give an entry that needs newer driver code `minVersion` (honoured from 0.3.6).
- Site claims are generated, never hand-typed (`web/AGENTS.md`).
- A view that shows remote or slow-to-read data draws its last good copy at once and refreshes behind it; an answer equal to what is shown leaves the screen alone. A skeleton appears only on a view's first ever open, or in Browse, which is live online data. Signed out, a site's saved data still shows, marked as saved, beside the sign-in prompt.
- The merged all-sources browse is the primary way to get mods. Lethal Company is modded from Thunderstore, Nexus, CurseForge and GitHub ([docs/games.md](docs/games.md#lethal-company)).
- Docs never state a setting's default value; defaults live in code (`settings.Defaults()`, checked by the registry test) and `mortar settings get` shows them.
- Anything tied to a game's loader, launcher, saves or content format (SMAPI options, launch method, backup/update-before-Play, run logs, Content Patcher display, default nxm profile, pre-Play check) is a per-game setting with per-profile override. Mortar-wide settings are app chrome only (theme, density, dates, notifications, data folder, LAN, Mortar's own updates).
- A new loader driver, source, store or game honours every existing setting that applies to it and adds a setting only for behaviour no existing one covers. Adding a driver includes walking `internal/settings/registry.go` and stating, per setting, whether the driver reads it or why not.
- AUR packages are prepared and checked locally (PKGBUILD, `.SRCINFO`, makepkg/namcap in an Arch container); each push to aur.archlinux.org needs the AUR account holder's permission, relayed by the maintainer.
- The CLI exists for agents and automation; end users are GUI-only, so GUI work ranks above CLI parity.
- Share links name their game ([form](docs/architecture.md#sharing)).
- LAN sends need both computers on the same LAN protocol: a newer Mortar refuses an older peer, code-only sends included, with "update Mortar on both computers", never falling back to an unencrypted transfer.
- Store or launcher behaviour the maintainers cannot test (EA/Origin, Epic, Xbox, a game they do not own) follows the source of r2modman (ebkr/r2modmanPlus), Gale (Kesomannen/gale) or another established manager, cited by file.
- Mortar never re-hosts mod files; downloads come from each mod's own source. Exception: a profile sent between the user's own computers over the LAN, paired with a code, carries its mod files from every source.
- Nexus downloads start only from Nexus's own Mod Manager Download button (or a Premium API download the user asked for in Mortar). The browser extension reads and marks Nexus pages and relays those clicks; it never starts downloads or opens Nexus pages itself.
- The browser extension lives in Rethunk-Tech/mortar-browser-extension with its own version.
- Code leaves Mortar as a library only when it could serve consumers other than Mortar; read [CONTRIBUTING.md](CONTRIBUTING.md#library-splits) before splitting one out.

## Verify

Go and frontend tests share no duplicate coverage across layers, and e2e covers only flows no unit test can cover ([docs/testing.md](docs/testing.md)). The memory (`bun run mem`) and render (`bun run renders`) budgets are in no gate: a UI change that adds a screen or interaction adds its render case, and a change to a busy screen is checked with `MORTAR_RENDER_ONLY`. `bun run renders` checks every screen in Chromium; before a release, `bun run renders:release` also walks them in WebKitGTK, which Linux draws with.

Bindings: `bun run bindings`. Lingui: `bun run --cwd frontend i18n:extract && bun run --cwd frontend i18n:compile`. Taskfile tasks run as `wails3 task <name>` (no standalone `task` binary). `bun run gate` is the offline gate ([HUMANS.md](HUMANS.md) § Gate). CI (`.github/workflows/ci.yml`) runs it on pull requests and pushes to `main`, skipping Dependabot PRs and changes touching only Markdown, `docs/` (not `docs/user-guide.md`, which a frontend test reads) or issue templates; gate locally and batch pushes. Packaging runs only on `v*` tags or manual dispatch (`release.yml`); cutting a release, step by step: [docs/release.md](docs/release.md).

## Unproven

- The Cyberpunk 2077 installer, modlist and REDmod paths have never run against a real REDmod tool or game install ([games](docs/games.md#cyberpunk-2077)).
- `selftest.sh regress` and `regress --game lethal-company` with `MORTAR_REGRESS_SANDBOX=1` have not run against a real copied game: each needs a Steam install, so they cannot run in CI. Live proof is one passing run of each (loads every enabled mod, game folder hashes unchanged, stored runs report sandboxed folders). Tracked in [TODO.md](TODO.md#the-linux-game-sandbox-is-unproven-on-real-games).
