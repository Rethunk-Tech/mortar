# Games

Per game, the decisions and sources behind its catalog entry that the catalog cannot carry (`mortar games` lists what it does).

## Cat Mail Co

Save layout sources: CatLib's docs (`okatodev/CatLib` `docs/Saves.md`) and the maintainer's real save folder.

- Each save is one file, `GameSaves/GameSave_<date>_<time>_Cat-Mail-Co.bin`, under the game's LocalLow folder. The saves path is that folder and `saveFiles` reaches one folder down.
- CatLib keeps a save's mod data in `CatLibSaves/<save name>/` beside `GameSaves` (JSON per mod: `mod`, `save`, `values`), so `saveCompanionPaths` carries that folder with its save in backups and restores.

## Cities: Skylines II

Nobody on the team owns the game. Sources: PCGamingWiki, a decompiled 1.x Steam build (`bworthy89/roadmod`), the GDK build's API dump (`ps1ke/Cities-Skylines-2-Modding-Guide`), LTT Labs' benchmark harness (`LTTLabsOSS/markbench-tests`).

- The folder below `Saves` is `PlatformManager.userSpecificPath`, a Steam id on Steam (`SaveGameMetadata.kPersistentLocation` in the decompile; markbench's `SAVE_LOCATION`). The entry sets `saveUserFolders` for that.
- The save dialog offers `Local`, `SteamCloud` (`AssetDatabase<SteamCloud>` in `GameManager`) or on Xbox `GdkCloud`; the choice is `lastCloudTarget` in the `UserState` settings file. Autosaves always go local (`AutoSaveSystem.GetAutoSaveDatabaseTarget`).
- Swapping the local `Saves` folder per profile cannot touch a cloud save: the app declares no Auto-Cloud paths (PCGamingWiki; Steam app info), Steam Cloud saves go through the Steam API into `userdata/<id>/949230/remote`, and Paradox account sync covers mods and playsets only (`PdxSdkPlatform.SyncModConflict`). A city saved to a cloud target stays outside the swap, shared by every profile.
- No `newProfileSeparateSaves`: a new profile would open on an empty city list, and cities run to hundreds of MB.
- **Paradox Mods:** the `pdx` target (path role `pdxMods`) names the `paradox` source, so the `source-target` installer runs before every other driver and lays the archive out whole below `paradox-<mod id>`, whatever the BepInEx rules would make of its DLLs. Placed files are recorded per entry with their hashes, removed with it, and never replace a file nobody placed (as Tray files).

## Baldur's Gate 3

Sources: Vortex's `game-baldursgate3` extension (`Nexus-Mods/vortex-games`, `game-baldursgate3/index.tsx`: Steam `1086940`, GOG `1456460669`, executables `bin/bg3.exe` and `bin/bg3_dx11.exe`, mods in `%LOCALAPPDATA%/Larian Studios/Baldur's Gate 3/Mods`, load order in `PlayerProfiles/Public/modsettings.lsx`) and Nexus's `baldursgate3`.

- The folder loader places the profile's `.pak` files in the game's `Mods` folder for the run. Its Larian extension (`internal/loader/larian`, on the `modSettings` path role) writes a `modsettings.lsx` from each pak's `meta.lsx` (go-larian), GustavX (the main campaign) first, in the profile's mod order. The deployer sets the player's own `modsettings.lsx` aside and puts it back after the run.
- **Sources:** Nexus and mod.io (game 6715, BG3's official mod channel; [mod.io](#modio)).
- A pak with no `meta.lsx` (an override) is placed and not listed.
- Only the Windows build is started, under Proton. `bg3.exe` is the marker; `bg3_dx11.exe` is the other build.
- Unverified until someone runs the game: the GOG install folder name (`Baldurs Gate 3`), and that the game accepts a `modsettings.lsx` whose GustavX entry carries Mortar's fixed version.

## Planet Zoo

Sources: Gloss Mod Manager (`GlossMod/gmm-expands` `PlanetZoo.ts:15-34`: Steam `703080`, executable `PlanetZoo.exe` in the install root, mods installed into `win64/ovldata` as the folders holding a `manifest.xml`), ACSE's install guide (`opennaja.github.io/ACSE`: "Copy the 'ACSE' folder ... into the game 'OVLData' folder", example path `/Planet Zoo/Win64/OvlData/`) and Nexus's `planetzoo` (game id `3100`, Nexus GraphQL).

- The folder loader places each mod folder (the one holding `manifest.xml`) in `win64/ovldata` for the run. Frontier supports no modding; ACSE is the community's script extender and is itself such a folder.
- Only the Windows build is started, under Proton.

## Graveyard Keeper

Sources: the game's executable `Graveyard Keeper.exe` (`SonOfTheRocks/GraveyardKeepelago` `Plugin.cs`, `[BepInProcess("Graveyard Keeper.exe")]`; `Hezkore/graveyard-keeper-ultrawide` `patch.cs` looks for it in the game root), Steam `599140`, GOG `1780408621` (`api.gog.com/products/1780408621`; Minigalaxy folder `Graveyard Keeper` from the product title) and Nexus's `graveyardkeeper` (game id `2696`, Nexus GraphQL).

- Mods are BepInEx 5 plugins for the 64-bit Unity Mono build (Steam); the GOG build is 32-bit, which Mortar's BepInEx pack does not cover.
- Unverified until someone runs the game: the Steam install folder name and the Proton launch.

## Hogwarts Legacy

Epic AppName `fa4240e57a3c46b39f169041b7811293`: Vortex's own extension (`Nexus-Mods/game-hogwartslegacy` `src/common.ts:5`, `EPIC_ID`), the same id as `app_name` in Heroic's Legendary metadata and the asset id in Epic's SDL metadata (`imLinguin/epic-sdl-tracker` `sdls/HogwartsLegacy.v4sdmeta`).

## Darkest Dungeon

Sources: Vortex's `game-darkestdungeon` (`Nexus-Mods/vortex-games`, `index.js:12-18`), Steam's app info for `262060` (`api.steamcmd.net/v1/info/262060`, `config.launch`) and Minigalaxy (`sharkwouter/minigalaxy`, `minigalaxy/game.py:105-107`).

- Steam builds start `_windows/win64/Darkest.exe`; GOG (product `1450711444`) and Epic (AppName `36cbf259e631478eaac6ea244e55a709`) hold it at `_windowsnosteam/win64/Darkest.exe` (`index.js:18`, "Epic exe is same as GOG"). A store's `marker` in the catalog names the executable when it is not the game's own, for finding the install and for a direct start.
- The GOG folder `Darkest Dungeon` is Minigalaxy's: the product title `Darkest Dungeon®` (`api.gog.com/products/1450711444`) with everything but letters, digits and spaces dropped (`get_install_directory_name`). No source names the folder GOG's own installer makes.
- Steam's native launch entries are `_linux/darkest.bin.x86_64` (64-bit Linux) and `_osx/darkest.app` (macOS, a bundle whose inner executable no source names). The Linux build is catalogued as `linuxMarker` `darkest.bin.x86_64` in `linuxMarkerDir` `_linux`.

## Starbound

Sources: Vortex's `game-starbound` (`index.js:4,10-14`) and Microsoft's display catalog (`displaycatalog.mp.microsoft.com/v7.0/products?bigIds=9MTSBWPWPQVQ`, `PackageFamilyName` `Chucklefish.StarboundWindows10Edition_ywkyrypjzhpx8`).

- The Xbox package Name is `Chucklefish.StarboundWindows10Edition` and its executable `win/starbound.exe`, where Steam's is `win64/starbound.exe`; the Xbox store's `marker` carries the difference.

## macOS markers

`darwinMarker` is the executable inside the macOS bundle, below the install folder. When Steam's `config.launch` entry with `oslist` `macos` (`api.steamcmd.net/v1/info/<appId>`) names the inner executable (`<Name>.app/Contents/MacOS/<exe>` or `Contents/MacOS/<exe>` when the install folder is the bundle, Dome Keeper and Sun Haven among them; some entries use `\`), that path is the marker. When the entry names only a `.app`, the marker is that bundle plus `Contents/MacOS/<CFBundleExecutable>` from the Mac depot file list. BepInEx's macOS placement reads a marker that starts at `Contents/` (`contributeDarwin` in `internal/loader/bepinex5/driver.go`). `steamMacExecutables` in `internal/components/darwin_markers_test.go` pins each value.

- Stardew Valley is the bundle-is-the-install layout (`Contents/MacOS/StardewValley`, working folder `Contents/`). SMAPI's own scanner lists the game folders `/Applications/Stardew Valley.app/Contents/MacOS` and `~/Library/Application Support/Steam/steamapps/common/Stardew Valley/Contents/MacOS` (`Pathoschild/SMAPI` `src/SMAPI.Toolkit/Framework/GameScanning/GameScanner.cs:149-150`), so SMAPI's files go in `Contents/MacOS` below the install.
- SMAPI's macOS installer is `internal/macOS/SMAPI.Installer`, started by `install on macOS.command` (`src/SMAPI.Installer/assets/install on macOS.command`; `build/scripts/prepare-install-package.ps1:94`), and it replaces `StardewValley` with its launcher as on Linux (`InteractiveInstaller.cs:112`), so the game's own launch entry starts SMAPI and macOS needs no Steam launch option.

## Bethesda (Skyrim, Fallout 4, New Vegas, Starfield)

Sources: Vortex's Skyrim SE extension (`Nexus-Mods/vortex-api` game id `skyrimse`; `plugins.txt` with `*` in `%LOCALAPPDATA%/Skyrim Special Edition`, Steam `489830`), Mod Organizer 2 `game_skyrimse.py` / `game_fallout4.py` / `game_falloutnv.py` / `game_starfield.py` (Data folder, script extenders `skse64_loader.exe` / `f4se_loader.exe` / `nvse_loader.exe` / `sfse_loader.exe`), LOOT's default order (official masters, ESM, ESL, ESP, then plugin `MAST` records). Nexus domains `skyrimspecialedition`, `skyrim`, `fallout4`, `newvegas`, `starfield`.

- The folder loader places the profile's `Data` into the install's `Data` for the run. Archives `.bsa`/`.ba2` and plugins `.esp`/`.esm`/`.esl` stay whole (`keepWhole`). The Bethesda extension (`internal/loader/bethesda`, `plugins` path role) writes `plugins.txt` in that LOOT order and starts the script extender when its loader exe is in the install.
- Only the Windows build is started, under Proton. Unverified until someone runs the game: Steam's launcher still seeing the extender, GOG/Xbox/Epic folder names, Creation Club plugins in the official Data folder, and a live LOOT masterlist (header sort only ships here).

## Minecraft

Sources: Prism Launcher instances (`PrismLauncher/PrismLauncher`, one folder per instance with `minecraft/` as the game dir, shared `versions`/`libraries`/`assets`), Fabric's meta API (`meta.fabricmc.net/v2/versions/loader`, main class `net.fabricmc.loader.impl.launch.knot.KnotClient`), Forge/NeoForge Maven metadata, Modrinth and CurseForge (game 432).

- A Mortar profile is one Java instance (`newProfileSeparateSaves`). Fabric, Forge and NeoForge are the game's loaders. Play requires a Java binary on PATH (or tests inject one); mods are jars in the profile `mods` folder.
- Unverified until someone runs the game: downloading Mojang version jars and libraries, running the Forge/NeoForge installer jar, and a Microsoft account login.

## Mount & Blade II: Bannerlord

Sources: BUTR's Vortex extension (`BUTR/game-mount-and-blade2`, `packages/core/src/common.ts`: Steam app id `261550`, GOG ids `1802539526` and `1564781494`, the game executable in `bin/Win64_Shipping_Client`, a module found as `Modules/<Module>/SubModule.xml`; Nexus's own Vortex entry is only a stub), BUTR's `Bannerlord.BLSE` (its launcher manager source: `Documents/Mount and Blade II Bannerlord/Configs/LauncherData.xml`) and Nexus's `mountandblade2bannerlord`.

- The folder loader places the profile's module folders in the install's `Modules` folder for the run (a mod's folder is the one holding its `SubModule.xml`). Its Bannerlord extension (`internal/loader/bannerlord`, on the `launcherData` path role) writes a `LauncherData.xml` whose singleplayer list selects the profile's modules and the official modules the game starts with, plus any official module a profile module depends on, in go-bannerlord's dependency order. The deployer sets the player's own `LauncherData.xml` aside and puts it back after the run. The file is written fresh, so the player's multiplayer list and other launcher settings are not in it during the run.
- Problems lists a profile module's missing or outdated dependency, an incompatible pair, a module installed twice and a dependency cycle, from the same sort.
- Only the Windows build is started, under Proton. Unverified until someone runs the game: the GOG install folder name (`Mount & Blade II Bannerlord`), that the game starts the listed modules from a `LauncherData.xml` written like this when started through Steam's launcher, and Xbox and Epic installs (their binaries sit in other folders).

## Dome Keeper

Sources: r2modman's ecosystem schema (`dome-keeper`: Steam `1637320`, `exeNames` `domekeeper.exe`, `packageLoader` `godotml`, one install rule, `package-zip` into `mods`), Thunderstore's `dome-keeper` community and Nexus's `domekeeper`.

- The loader is GodotModLoader. Its pack, `GodotModding-GodotModLoader`, comes from Thunderstore; most mods are on Nexus.
- Mods load only as `.zip` files from the profile's `mods` folder, so every archive is placed as one zip (see [architecture](architecture.md#loader-notes)).
- Only the Windows build is started, under Proton. The marker is the Windows executable.
- Unverified until someone runs the game: the loader's first run may write an `override.cfg` beside the executable, which Mortar does not remove with the loader files it takes back after a launch.

## Lethal Company

Sources: Gale (`Kesomannen/gale`), r2modmanPlus (`ebkr/r2modmanPlus`), the Thunderstore server source (`thunderstore-io/Thunderstore`), BepInEx 5.4.23.5.

- **Doorstop files:** `winhttp.dll` and `doorstop_config.ini` must sit next to the game executable, so launch copies them from the profile into the game folder and removes them after, as Gale does (`Kesomannen/gale` `src-tauri/src/profile/launch/mod.rs:183-224`, `copy_required_files`). Everything else stays in the profile because BepInEx 5 takes its root from the preloader it started with (`BepInEx.Preloader/Entrypoint.cs:61`, `BepInEx/Paths.cs:11-30`).
- **Launch arguments** follow the profile's `.doorstop_version`: `--doorstop-enable true --doorstop-target <preloader>` for 3.x, `--doorstop-enabled true --doorstop-target-assembly <preloader>` for 4.x. Mortar never writes `doorstop_config.ini`; the arguments override it. Under Proton the target takes the `Z:` form.
- **Proton:** the Wine override `winhttp=n,b` goes into `compatdata/1966720/pfx/user.reg`, backed up first, as Gale and r2modman do.
- **Saves** are encrypted Easy Save 3 data with no mod list, so the Saves tab lists them by slot with an unknown fit. Easy Save 3 (`Assembly-CSharp-firstpass.dll`) writes `.bac`, `.tmp` and `.tmp.bak` companions beside a slot.
- **Package layout** follows r2modman's walk (`InstallRulePluginInstaller.ts`, `buildInstallForRuleSubtype`), which mod authors build against. Two files landing in one place: the later in a folder-files-first walk wins, ignoring case; an archive with two names differing only in case is refused (r2modman keeps the later on Windows and both on Linux). MirageCore ships `FSharp.Core/FSharp.Core.dll` and Mirage loads it from beside its plugin, so folders above a loose file are flattened.
- **r2modman profile codes** (how players share) are imported and exported: `#r2modman\n` plus base64 of an `.r2z` zip holding `export.r2x` (YAML) and `config/`, stored through `/api/experimental/legacyprofile/create/` and `get/{key}/`. The endpoint is experimental and Gale uses it too.
- **Game folder paths** with spaces load fine. Under Proton, a non-ASCII character in the path makes Mono's `get_code_base` throw for the game's assemblies (Unity loads `UnityEngine.CoreModule` from memory, with no `Location`), and MonoMod calls `GetName()` on every hooked type's assembly, so every mod's hooks fail. The bridge's preloader patcher (`CodeBaseFix.cs` in `Rethunk-Tech/mortar-bepinex-bridge`) rebuilds the code base from `Location` or the `Managed` file; the LobbyGuard live suite proves it under such a path (`MORTAR_LIVE_PATH_SUFFIX`).
- **Mod identity** is the Thunderstore package. `[BepInPlugin]` GUIDs are a per-version secondary key: a package can hold one plugin, several or none and a GUID can change between versions.
- **Load order** is BepInEx 5.4.23's: newest copy of each GUID, GUIDs sorted case-insensitively in a `SortedDictionary`, then `Utility.TopologicalSort` (`BepInEx/Bootstrap/Chainloader.cs` 312-366, `BepInEx/Utility.cs` 135-180). A cycle makes the sort throw and no plugin loads. `TestRealBepInExRun` checks the prediction against a real run.
- **Game version:** Unity's `Application.version` is the unset `0.1`, so the bridge reports `GameNetworkManager.gameVersionNum`. MoreCompany adds 9950 to it in an `Awake` postfix, so the bridge reads it in a prefix.
- **Intro skip:** the game reads no command-line argument but Doorstop's, and the Online or LAN choice and the cold-open cinematics live in encrypted `LCGeneralSaveData`, so no launch option or registry key skips them (`Assembly-CSharp`: `InitSceneLaunchOptions`, `InitializeGame`). Only `MORTAR_SKIP_INTRO=1` from `scripts/launch-guard.sh` does, through the bridge's `IntroSkip.cs`.
- **Scrap items** are a catalog content folder (`mortar/scrap/`: `item.json`, `texture.png`, `icon.png`, `sounds/`), written by New mod and loaded by `Mortar-Scrap` (LethalLib clone of template prefabs) without a Unity Editor pass. Arbitrary GLB meshes are not offered.

## PEAK

- Campfire saves exist ("Play It Your Way" patch); PCGamingWiki's "no save data" is outdated.
- `Player.log` is built from PCGamingWiki's registry key `HKCU\Software\LandCrab\PEAK`.
- The `graphics` block follows r2modman issue [#1842](https://github.com/ebkr/r2modmanPlus/issues/1842) (Steam's first launch option carries `-force-vulkan`) and the BepInExPack_PEAK readme (add `-dx12` if PEAK crashes on startup).

## R.E.P.O

- Saves and `Player.log` follow PCGamingWiki's `AppData\LocalLow\semiwork\Repo\saves\`. With no `saveFiles` pattern a save is a folder holding a file of its own name.

## Resonite

Sources: r2modman's ecosystem schema (`resonite`: Steam `2519830`, `packageLoader` `bepisloader`, install rules) and [`BepisLoaderGameInstructions.ts`](https://github.com/ebkr/r2modmanPlus/blob/b09ec5a9/src/r2mm/launching/instructions/instructions/loader/BepisLoaderGameInstructions.ts); Gale's [`mod_loader.rs`](https://github.com/Kesomannen/gale/blob/173e59e7/src-tauri/src/profile/launch/mod_loader.rs) `add_bepisloader_args` and [issue 627](https://github.com/Kesomannen/gale/issues/627); the pack's own README and `LinuxBootstrap.sh`.

- The loader is BepisLoader, which runs BepInEx on the game's .NET host, so the pack has no Doorstop and no `winhttp.dll` and needs no Wine override (Gale sets none). How it runs is in [architecture](architecture.md#loader-notes).
- Where r2modman and Gale differ, Gale is followed: r2modman's Linux path looks for the renderer's preloader in the profile's `BepInEx/core`, which holds none of the names it wants, so from reading its renderer mods do not load there. Mortar reads `Renderer/BepInEx/core`, passes Doorstop only when that preloader exists, and gives it the Z: form under Proton.
- r2modman's `--r2profile` is left out: nothing in the pack reads it.
- `ResoniteModding-BepInExRenderer` stays an ordinary dependency, brought by the mods that name it (4 of 141 packages when read on 2026-11-02). Renderer plugins land flat in `Renderer/BepInEx/plugins`, where r2modman nests them by package; the folders they ship keep them apart.
- Nexus has no Resonite game (its API answers `GAME_NOT_FOUND`, 2026-11-02), so Thunderstore is the one source.
- The renderer's own log, `Renderer/BepInEx/LogOutput.log`, is not followed; the Console and Problems read the .NET side's.
- Unverified until someone runs the game: nothing here has run against a real install. The log wording is read from the pack's `BepInEx.Core.dll`, the launch from the rivals' source and the pack's bootstrap. The engine namespaces that stack blame skips (`FrooxEngine`, `Elements`, `ProtoFlux`, `SkyFrost`, `Renderite`, `Awwdio`) are from memory of the game's assemblies, and that the game accepts `--bepinex-target` with hookfxr off, in a profile without mods, is inferred from it tolerating r2modman's `--r2profile`.

## Risk of Rain 2

- **Dedicated server** writes `Risk of Rain 2_Data/Config/server.cfg` instead of passing flags. The file, folder and example lines are from the Steam dedicated server guide (`steamcommunity.com/sharedfiles/filedetails/?id=1938378081`, by `ghor`); the variable names are registered in the decompiled `RoR2.dll` (`WarmBuns/DecompiledPile`: `NetworkManagerSystem`, `SteamworksServerManager`), where `exec <name>` runs `Config/<name>.cfg`. The `avivace/ror2-server` image agrees.
- The loader is `bbepis-BepInExPack`: the community's mods do not depend on the generic pack and `RiskofThunder-BepInExPack` is deprecated.
- No Nexus source: Nexus does not carry the game's mods.
- No `saves` role: PCGamingWiki lists only Steam Cloud, outside any path template Mortar resolves.
- `Player.log` is built from PCGamingWiki's registry key `HKCU\Software\Hopoo Games, LLC\Risk of Rain 2`.

## Stardew Valley

Sources: SMAPI's repository (technical docs, manifest and scanner models, unix launcher) and the Stardew Valley wiki's Modding pages.

### Finding the game

- Steam app `413150`, through `libraryfolders.vdf`. Per-account files such as `localconfig.vdf` are read for the account marked `MostRecent` in `config/loginusers.vdf`. Native Steam is preferred over Flatpak Steam.
- **Flatpak Steam:** its sandbox cannot read Mortar's data folder until `flatpak override --user --filesystem=<data dir>:ro com.valvesoftware.Steam`.
- **Epic (Windows):** Play opens `com.epicgames.launcher://apps/<AppName>?action=launch&silent=true`, as r2modman and Gale do, so the launcher signs the game in.
- **Xbox (Windows):** the install folder of the catalog's package name is read from the per-user AppModel registry (go-gamelocator's `xbox.PackageRoot`), after the name is checked as a plain package name; no PowerShell runs.
- **Heroic and Lutris (Linux):** the game runs in the prefix its launcher names. Play hands off to the launcher when the plan needs only DLL overrides, which Mortar writes into the prefix's `user.reg` first. GOG, Minigalaxy, Heroic and Lutris start SMAPI directly with `--mods-path`.
- **Reset game install** deletes the validated install folder (SMAPI and leftover mods included); saves and profiles stay. Refused while the game runs and when the path is the filesystem root or the user's home.
- **Steam Deck:** install in Desktop Mode; in Game Mode add Mortar as a non-Steam game and grant Flatpak Steam read access to Mortar's data folder.

### SMAPI

- **Pin and sweep:** `smapiPin` holds a SMAPI version Mortar installs instead of the latest. The patch-day sweep checks every profile for mods smapi.io marks broken when the game or SMAPI version changes.
- **Install:** the release installer runs unattended (`--install --no-prompt --game-path "<dir>"`); running it again updates. Mortar installs SMAPI itself, unasked, when a profile is created, at startup while SMAPI is missing or broken, and before Play after a game update replaced the launcher. Only a newer release waits for the user, since an update can break mods. On Windows Mortar runs the self-contained `SMAPI.Installer.exe` from the extracted zip, as `install on Windows.bat` does (the batch file refuses a `%TEMP%` path).
- **Broken by a game update:** on Linux the installer renames `StardewValley` to `StardewValley-original` and puts its launcher in place, which a game update overwrites. Mortar checks at startup and before launch that `StardewValley-original` exists and `StardewValley` contains `StardewModdingAPI`, else Play reinstalls SMAPI first. On Windows the launcher survives and an incompatible SMAPI reports itself in its log.
- **Bundled mods:** a profile's `mods/` replaces `Mods/`, so every profile gets SMAPI's Console Commands and Save Backup as a `smapi-<version>` store entry from the installer's `install.dat`. A SMAPI update replaces that entry in every profile.
- **Mods path:** SMAPI takes `--mods-path <path>`, absolute or relative to the game folder. Mortar does not use `SMAPI_MODS_PATH`, which works only when SMAPI starts directly (`steam -applaunch` cannot pass environment variables). Mortar never moves or writes the game folder's own `Mods`.
- **Scanning:** SMAPI recurses into subfolders until it finds a `manifest.json` and skips folders starting with a dot. `UpdateCautionMessage` and `DeleteOldVersion` (Stardrop update hints) are read with the same case-insensitive key rules; Update all skips cautioned mods until the row is ticked.

### Launch

- **Linux Steam:** `steam -applaunch 413150 --skip-terminal -- --mods-path <absolute path to the profile's mods/>`. SMAPI's launcher script reads its own flags only before `--` and forwards only what follows (unix launcher argument loop in Pathoschild/SMAPI), which is why SMAPI's docs say arguments do not work on Linux. `--skip-terminal` starts SMAPI with `--no-terminal`. Without `--` the path is ignored; without `--skip-terminal` the launcher opens its console in a tiny `xterm`.
- **Windows Steam:** Steam starts `Stardew Valley.exe`, not SMAPI (SMAPI's installer swaps the launcher only on Linux and macOS). First run shows `"<game>\StardewModdingAPI.exe" %command%` to paste into Stardew's Steam launch options; **Set it in Steam for me** writes `LaunchOptions` in the MostRecent account's `localconfig.vdf` while Steam is closed (Steam rewrites the file on exit; the `localconfig.vdf` writer in go-gamelocator's steam package). Mortar then adds `--mods-path <path>` after the app ID: SMAPI finds its flags anywhere on its command line and ignores unknown ones. Without the SMAPI line Mortar starts `StardewModdingAPI.exe` itself (`game.steamSkipsLoader`) and loses the Steam overlay.
- **Windows console:** `StardewModdingAPI.exe` is a console program, so Windows gives it a window whatever the flags; Mortar does not pass `--no-terminal` there. A direct launch hides the window (`showSmapiConsole` off); the Console tab follows the log file either way.
- **Console input:** a process Mortar starts gets a stdin pipe it holds open until exit (`launch.startCmd`). SMAPI's console loop skips empty reads, so on `/dev/null` or `NUL` it spins a core for the whole session. Console tab commands go through the bridge mod, not stdin.
- **Startup markers:** SMAPI's `Console.ReadKey` throws when stdin is not a console, so the "game crashed last time" prompt (`smapi-internal/StardewModdingAPI.crash.marker`) ends SMAPI before the game opens and the surviving marker fails every later launch. The SMAPI loader's `Prelaunch` removes that marker and the update marker before each profile launch; `ErrorLogs/SMAPI-crash.txt` stays.
- **Without mods:** `steam -applaunch 413150` with no arguments, or the game's executable; no profile, lock, `lastPlayed` or run is recorded. On Windows a Steam launch-options line holding SMAPI still starts SMAPI, so Mortar warns first and never edits that file.
- **Success:** `steam -applaunch` returns at once, so a launch counts as started when `SMAPI-latest.txt` is rewritten within 60 s, else failed with a hint.
- **Whose log:** the game has one `SMAPI-latest.txt` for every profile, so the Console and Share log show it only in the profile that wrote it: the session Mortar launched belongs to its profile; the file on disk belongs to the profile whose mods folder matches SMAPI's `Mods go here: <path>` line (SMAPI writes the home folder as `~`); a log without that line belongs to none.
- **Bisect:** a step fails only when SMAPI logs an alert or the run ends crashed; plain errors such as a skipped mod do not count, or the bisect blames whichever mod logs one.
- Trap: launching through Steam makes Steam Cloud download the user's saves, and SMAPI's Save Backup mod zips them into `save-backups/` in the game folder.

### Mod data

- **Mod dataset:** SMAPI's `Pathoschild/StardewModDataset` (MIT or CC-BY-SA 4.0, published with permission from the sites it lists) records each Nexus mod page's current files with the SMAPI manifests inside, not every file. A file it lacks is checked after download.
- **Update checks:** `POST https://smapi.io/api/v4.0.0/mods` returns `suggestedUpdate`, taken as given; `compatibilityStatus` and `brokeIn` need `includeExtendedMetadata: true`. The API is public, unauthenticated and officially unreleased: answers are cached once for every profile, misses go in batches of 100, and after a failed ask Mortar serves stale or unknown answers for a while. Unofficial versions show as Unofficial update available and Update all never installs them.
- **Dependencies:** `Dependencies[]` (`IsRequired` defaults to true) plus `ContentPackFor` as a required dependency on its framework mod. For a missing one Mortar prefers the Nexus page named in its own `UpdateKeys`, else the page whose files hold it at the highest version (one ID can appear on several pages), and takes the newest `MAIN` file satisfying `MinimumVersion`. One found only on CurseForge is listed with its page link.
- **Share log** uploads the SMAPI log to smapi.io (`support.Service.Upload` over go-smapiweb's `UploadLog`, `POST https://smapi.io/log`, no auth). Trap: success is a redirect to `/log/<id>`; a failed or empty upload gets HTTP 200 and the page, so only a redirect counts. The log holds local paths including the user's name and anyone with the link can read it, so Mortar shows it and asks first. Only a loader with `loader.LogShare` (SMAPI) offers it.

### Content Patcher

Rules: `internal/framework/contentpatcher`. Invariants the code does not say:

- **Conflicts:** two or more enabled packs that `Load` the same target (a Load without `Priority` is `Exclusive`) or that `EditImage`/`EditMap` the same target or `EditData` the same entry or field. `EditData` that only shares a target is not reported. Packs built to work together (one entry, or one names the other as a dependency or in a `HasMod` condition) never overlap.
- **Only edits that can both apply count:** a `HasMod` condition counts only when it holds for the enabled mods; a change whose config conditions do not match the pack's current settings (`config.json`, else schema `Default`) is not counted; edits needing different spouses, or disjoint literal `LocationName`, `LocationContext`, `Season`, `Weather`, `DayOfWeek` or `FarmType` values, never apply together. Image edits conflict only where an opaque 16x16 source cell lands.
- **Make win** records the loser's UniqueID in the winner entry's `loadAfter` and adds it to the winner's installed `manifest.json` as an optional dependency, so SMAPI loads the winner later. The profile's manifest is its own copy, so the store is untouched, and the dependency is rewritten after an update.
- **Asset map:** mods are ranked in SMAPI load order ([go-smapi](https://github.com/Rethunk-Tech/go-smapi) `Resolve`, through `smapimanifest.Order`), not profile order. Trap: for Loads the last loaded wins on a tie although the Content Patcher docs say "first" (`PatchManager.ApplyPatchesToAsset` replaces its pick with every later candidate not strictly lower); two Exclusive loads apply neither.
- **Same job** (`internal/problems/samejob.go`, constants `sameJob*`): a C# mod's footprint is the `StardewValley` members its `EntryDll` assigns, read from the IL, plus its Harmony-replaced methods from the startup report. Members are weighted ln(N/df), so a rarely written member counts more.
- **Config suggestions** (`internal/framework/contentpatcher/settings.go`): an on/off `ConfigSchema` field whose value runs none of the pack's `HasMod` compatibility patches is suggested with the values that would; fields that list NPCs never are.

### Generic Mod Config Menu

mortar-smapi-bridge, inside the game, writes each menu a mod registers with GMCM or GMCM Options to `<profile>/gmcm/<UniqueID>.json`. Edits made through `mortar mods menu` wait in `<profile>/gmcm-pending/<UniqueID>.json` until the next launch, when the bridge applies them through the setters registered with GMCM. Widgets the bridge cannot set (colour, image, custom drawing) are read-only.

### Saves

Saves live in one folder, `%APPDATA%\StardewValley\Saves` or `~/.config/StardewValley/Saves`, which Steam Cloud syncs, so Mortar never moves it. Profiles share saves unless one sets `separateSaves` (`internal/savesiso`).

- **Where mods leave traces:** SMAPI writes no mod list into a save, but mods leave keys prefixed with their `UniqueID` (`smapi/mod-data/<uniqueid>/<key>`, `modData` keys such as `Sonozuki.MoreGrass/GrassOffsetX0`). Mortar scans the save's `key`/`string` XML entries and takes for each key the longest prefix ending at a `/`, `_` or `.` boundary that is a `UniqueID` in the mod dataset's index, ignoring case. Splitting at the first `_` fails: many IDs contain `_`. Mods with no per-save data leave no trace and keys outlive a removed mod, so the warning says "this save has used".

## The Sims 4

Each decision names its community source (EA documents little). The catalog's `folderNames` and `requiredSettings` encode most of it.

- **Language folders:** the user folder follows the game's language and switching starts a new empty one beside the old (EA forums `11781561`; heise.de's Sims 4 mods guide). Mortar uses whichever exists and changed last.
- **Redirected Documents** (OneDrive, a moved folder, a symbolic link; EA forums `11782389`) is common, so paths resolve through the real Documents folder. Under Proton it is `compatdata/1222670/pfx/drive_c/users/steamuser/Documents/Electronic Arts/The Sims 4` (a Steam Deck user's `Mods` path, Steam discussion `4364628453802426195`).
- **Executables:** `Game/Bin` also holds `TS4_DX9_x64.exe`, the DirectX 9 build (EA forums `11819001`).
- **`Options.ini`:** `modsdisabled` must be `0` and `scriptmodsenabled` `1` (EA forums `8908087`). Patches turn the in-game switches off (help.ea.com, "Mods and The Sims 4 game updates") and the game rewrites the file, so script mods can reset to off after a restart (EA forums `13525568`). So Mortar keeps the setting in the profile's copy and checks it before Play.
- **Rollback copies:** `Slot_########.save` sits beside `.save.ver0` (newest) to `.ver4` (oldest), which are not saves of their own; removing the `.verN` suffix restores one (EA's backup guide; simscommunity.info).
- **Depth limits:** `Resource.cfg` allows packages five folders below `Mods` (bank42n.com's guide); the game creates it when missing and the stock text is a `Priority 500` block of `PackedFile` lines that CC managers extend. `.ts4script` works only one folder below `Mods` (community guidance; EA gives no figure).
- **Tray files:** the target's `extensions` on role `tray` are placed at install in the shared Tray folder, never swapped at launch, held by an entry of their own (`Entry.Tray`) with each file's SHA-256. A file of the player's own there is never replaced: the install is refused naming it, or an identical file is left unclaimed. Released only while no entry of any profile holds them and the hash still matches; update and roll back place new files before releasing old.
- **Marker:** `GameInfo.MarkerDir` is `Game/Bin`.
- **Caches:** `localthumbcache.package` is safe to delete and rebuilt on launch, advised after mod changes; `avatarcache.package` is safe too, for Gallery errors (thesimstree.com, carls-sims-4-guide.com).

## Valheim

Sources: r2modman's ecosystem schema, MO2's `games/game_valheim.py`, Vortex's `Nexus-Mods/game-valheim`, the `denikson-BepInExPack_Valheim` zip.

- **Native Linux launch** is always direct, because Steam's own start cannot carry the environment: Mortar does what the pack's Linux start script does (`LD_PRELOAD` the profile's `doorstop_libs/libdoorstop_x64.so`, `DOORSTOP_ENABLED=1`, `DOORSTOP_TARGET_ASSEMBLY`) plus `SteamAppId` so Steamworks does not restart the game through Steam. The shared `BepInEx-BepInExPack` ships no Linux library, so this works only with a community pack that has one.
- **Loader pack:** the community's own `denikson-BepInExPack_Valheim` (the generic pack is not listed there). Its files sit under `BepInExPack_Valheim/` in the zip, which go-bepinex `InstallPack` finds by the folder holding the preloader.
- Mods name the pack as a dependency, which Mortar skips because the loader install provides it.
- **Steam Cloud saves** live in `userdata/<id>/892970/remote/`, outside the `saves` path.
- **Logs:** the pack's `Chainloader startup complete` line ends with counts, which `Ready` still matches. Duplicate-GUID skips add the GUID and both paths, and an identical second copy reads `because a duplicate of it was already loaded from <path>` (`AzumattDev/BepInEx` `Chainloader.cs`); the analyzer reads both wordings.
- **Dedicated server** (`valheim-server`) refuses to start without a password of five or more characters (the game's rule).

## Vintage Story

- **AUR** installs to `/opt/vintagestory`, not in the catalog because a path template cannot start with a token; the player chooses the folder.
- **Linux start** goes through `run.sh` (`linuxStart`), which points fontconfig at the game's `fonts.conf` and sets the working folder. A .NET runtime from Microsoft's script lives in `~/.dotnet`, which the desktop leaves out of `DOTNET_ROOT`, so Mortar sets it when unset and that runtime exists.
- **Saves:** a restore deletes `-shm` and `-wal` companions the restored copy lacks, since SQLite replays a leftover `-wal` over it. Each world's `gamedata` row is a protobuf `SaveGame` ([vs-proto](https://github.com/bluelightning32/vs-proto) schema); Saves reads it read-only and immutable for name, play style, play time and version.
- **Logs:** names and level words are from `VintagestoryLib.dll`; the mod loader's failure lines (`internal/loader/vslog`) come from logs users pasted into GitHub issues. The game keeps one log for every profile, so Problems reads it only for the profile that ran last.
- **Mods in a world:** a world's `ModData` holds `BlockIDs` and `ItemIDs` whose codes carry the mod id as domain (`primitivesurvival:fishbasket`; the game's own are bare or `creative`/`survival`). A mod of code alone leaves no trace, so the world stays marked as not recording its full mod list.
- **`--addModPath`** is unused: the folder deployer fills and empties the Mods folder per launch.
- **Dedicated server:** a profile set to Dedicated server (Edit profile, Launch) runs `dotnet VintagestoryServer.dll --dataPath <profile>/ServerData` from the install folder, or `VintagestoryServer.exe` for a Windows build ([wiki](https://wiki.vintagestory.at/Guide:Dedicated_Server)). The profile's Mods are placed in that data folder for the run and its ModConfig swapped in, so a group's server and clients share one mod list; the server's config, saves and logs stay in `ServerData` and never touch the client's data. Its process counts as the profile's running game, and it needs a non-Flatpak install and .NET. "Make a server from this profile" copies the profile's mods and ModConfig into a new server profile.
- **Mod DB** (`internal/source/vsmoddb`): `/mods` takes a `limit` and no offset; a mod's page is `/show/mod/<assetid>` or `/<urlalias>` and the API does not answer to the assetid, so Mortar's id is `<modid>-<assetid>`. Releases carry no hash and no dependency list, so after an install Mortar reads each `modinfo.json` `dependencies` and queues the required mods missing from the profile.
- **Install links:** the site's 1-click button opens `vintagestorymodinstall://<modid>@<version>`, which the game's installer registers for `Vintagestory -i`. Mortar claims the scheme only when the player turns it on.
- **Settings:** the folder loader reads every per-game setting as for The Sims 4, except `skipIntro` and `graphicsApi` (no catalog entry), `gameSettingsMode` (no `requiredSettings`), `defaultLaunchMethod` (no store relay: every copy starts directly), and `enableRequirements` and `missingRequirements` (a Mod DB install queues the mods it requires).

## Core Keeper

Two channels, both in one profile: BepInEx 6 plugins from Thunderstore (`core-keeper`; r2modman's and Gale's ecosystem schema: folder `CoreKeeper`, `CoreKeeper.exe`, Steam app 1621690) and the official mod SDK's mods on mod.io (game 5289; Pugstorm's channel).

- **Loader:** BepInEx 6 on IL2CPP, through the `bepinex5` driver, for the Thunderstore packages. The `BepInEx-BepInExPack_Core_Keeper` pack is a community build numbered 2.x, so the catalog's `major` is 2. It runs on Doorstop 3 and ships no .NET runtime; Mortar tells the build from the profile's entry assembly (`BepInEx.Unity.IL2CPP.dll`). The catalog cannot name two loaders active at once, so BepInEx is the loader and mod.io is a second target routed by source.
- **mod.io mods:** a mod is a folder holding `ModManifest.json`. The `modio` target (path role `modioMods`, `CoreKeeper_Data/StreamingAssets/Mods`) takes the archive whole below `modio-<mod id>`, shared by every profile, as for Timberborn ([mod.io](#modio)). Not checked against a real mod.io download (no token was available), nor whether the game reads a mod one folder deeper than its own Mods folder.
- **Bridge:** the `bridge` component is `MortarBepInExBridge_IL2CPP` (mortar-bepinex-bridge), whose `plugins/*.dll` the thunderstore-rules installer places under `BepInEx/plugins/Rethunk-MortarBepInExBridge`. It answers the plugin query only, so Mortar offers no startup timing, performance, overlay or intro skip for it.
- **Not yet:** the saves folder is not in the catalog.

## Cyberpunk 2077

Sources: Vortex's `cyberpunk2077_ext_redux` (`installer.redmod.ts`, `redmod.deploy.ts`, `redmodding.metadata.ts`, `load_order.ts:206,505-612`, `tools.redmodding.ts:200-260`). The maintainer chose parity with it for REDmods; nobody on the team owns the game, so none of it has run against a real install.

- **Install** (`internal/installer/cyberpunk*.go`, one driver the mods target's catalog field `layout: "cyberpunk"` selects; an older Mortar ignores the field, so the entry has no `minVersion`, which would hide the game from it): Vortex's installer pipeline in its order, on Windows-style case-insensitive paths, with a wrapper folder around the mod unwrapped. Core mods (CET, redscript, RED4ext, ArchiveXL, TweakXL, Audioware, Input Loader, Mod Settings, AMM, CyberCAT, CyberScript) install as shipped, an old redscript or RED4ext with a note; then REDmod, multi-type archives, RED4ext, ASI, AMM, CET, redscript, TweakXL, Audioware, INI and ReShade, JSON and XML config, presets, `.archive` files, and documentation and pictures (moved to `V2077/mod-extra-files/<mod name>`). A mis-packed archive lands at the path Vortex gives it (an `archive/pc/patch` archive in `archive/pc/mod`, a REDmod without its `mods/` below `mods/<name>/`, `<name>` being the `info.json` `name` with dots as underscores). Checked against all 271 of Vortex's examples (`internal/installer/testdata/cyberpunk/vortex-cases.json`, from its `test/unit/mods.example.*.ts`); two CyberScript examples differ because Vortex counts a CyberScript ASI the archive does not hold.
- **Where Mortar differs:** Vortex asks the player in a dialog; Mortar installs and records a note that Problems shows (`install-notes.json` in the profile folder, outside the mods folder so it is never deployed). The mod's folder name is the archive's name, not Vortex's staging folder name, so extra files and an unrecognised mod's name are stable across reinstalls. A Vortex "protected paths" prompt becomes a note on the files that overwrite another mod's or your config. Where Vortex cancels (a core mod with files in unknown places, a REDmod without any file but its `info.json`) so does Mortar.
- **Mods with no known layout** (`unknownLayout`, a per-game setting; Vortex's fallback installer, `installer.fallback.ts`, `ui.dialogs.ts`, `features.ts` `REDmodFallbackInstallAnyways`): `ask` (the default, as Vortex's) stops the install and names every file, and the error's "Install anyway…" (the toast of a dropped or picked archive, the Failed row of a download, `mortar install --allow-unknown-layout`) places the archive as packed, with a note in Problems; its "Don't ask again for this game" sets the game to `install`, which is Vortex's "Yes, Install And Don't Ask Again". `refuse` stops an archive with no layout with no override. The other two prompts of Vortex's installers, an old redscript or RED4ext (`promptUserToInstallOrCancelOnDeprecatedCoreMod`) and a mod that writes protected config files (`promptUserOnProtectedPaths`), stop the install the same way and offer the same Install anyway under `ask` and `refuse`; `install` skips them too. Updates of a mod that is in the profile follow the same setting.
- **Deploy before Play** (`internal/redmod`, `launchsvc/redmod.go`): once the profile's files are placed, Mortar writes `V2077/modlist.txt` (the REDmods' folder names, Windows line endings, written atomically) and runs `tools/redmod/bin/redMod.exe deploy -reportProgress -root <install> -rttiSchemaPath=<install>/tools/redmod/metadata.json -modlist=<file>`, then starts the game with `-modded`. Whether or not REDmods are deployed, `-modded` is added while the DLC is installed (Vortex always starts modded), and `archive/pc/mod/modlist.txt` lists the `.archive` files directly in that folder in profile order, the last entry last (the game loads listed archives first and in order; `load_order.archive.ts`), or is removed when name order already gives that order. A modlist holding the same mods in another order clears `r6/cache/modded` first, since the tool does not notice a reordering. The first mod in the list wins a file (`load_order.ts:206`), so the list is the profile's order reversed. A profile with none left still deploys once with an empty list when the last deploy left some (Vortex deploys every start; `redmod.Deployed`), and the launch screen reads "Compiling REDmods" meanwhile (Vortex's activity notification).
- **Failure:** the tool's last line before `Commandlet deploy has failed.` is the reason the launch stops with; `REDmod exited with code N` when it printed none, `REDmod was interrupted` for `0xC000013A`.
- **No REDmod DLC** (`tools/redmod/bin/redMod.exe` or `REDprelauncher.exe` missing): the game starts without deploying or `-modded`, and Problems shows a finding that REDmods are installed but cannot load.
- **Linux:** Steam's relay cannot run another program first, so Mortar runs `redMod.exe` itself through the install's own runtime (`game.ToolCommand`: the Proton build and prefix the game starts with, or the Bottles bottle), with paths in Wine's `Z:` form.
- **Settings:** `protonVersion` picks the Proton build the tool runs in; the profile's launch environment is the tool's environment and its launch options come before `-modded`; `keepPlacedFiles` is unaffected (the deploy runs after placement on every Play). Not read: `sandboxLaunch` (the tool runs outside the game's sandbox), `showSmapiConsole` and `consoleLogCap` (the tool's output is read once, for the failure reason), `startFirst`, `defaultLaunchMethod` and `gameSettingsMode` (no `requiredSettings`), `skipIntro` and `graphicsApi`.
- **Convert to REDmod and back** (`internal/profile/redmodconvert.go`, `installer/cyberpunk_convert.go`; Vortex `redmod.conversion.ts`, `redmod.conversion.actions.ts`, registered whenever its REDmodding feature is on, which it is by default, so there is no switch): the mod menu and the selection bar's menu offer Convert to REDmod for a mod that is only `.archive` and `.xl` files in `archive/pc/mod`, and Revert to archive mod for one converted. The archives are laid out below `mods/<module>/archives` with a generated `info.json` (`name` and `version`, 2-space JSON, in the profile's `.mortar-generated`), so the REDmod tool loads and orders them and they leave the archive modlist. The module is the mod's name with `.<>:"/\|?*` as underscores and white space collapsed, numbered from 2 when taken. Vortex rearranges its staging folder and redeploys; a store item never changes here, so the entry records the module (`redmod` in profile.json) and the layout moves when the profile is laid out. Converting needs the REDmod DLC, as Vortex's does, and a conversion goes with the entry: an update that adds files that are not archives lays the mod out as an archive mod again, with a warning in the log. Vortex's older autoconvert-on-install setting was retired in its own migration, so nothing here matches it.
- **Game tools** (`components.GameInfo.Tools`, `launchsvc/tools.go`; Vortex `tools.redmodding.ts`, `tools.external.ts`): the nearest surface was the per-game Tools menu, which held only programs the player adds and refused every `.exe` on Linux, so the catalog's game entry gained an optional list of tools, each shown ahead of the player's own once the files it requires are in the install. REDLauncher (`REDprelauncher.exe -modded`) first places the profile's files and compiles its REDmods, as Vortex's launch hook does before every start, and leaves the files placed for the next Play to take back; REDmod Deploy Latest Load Order does the same steps and takes the files back as a game exit does; CyberCAT Save Editor starts `CyberCAT/CP2077SaveEditor.exe`. Programs run under the install's own runtime like the deploy. Vortex's "Launch Game with REDmods Enabled" tool is Play, which always adds `-modded`.
- **Not covered:** Vortex's REDmod load order list (drag to order, one row per REDmod) is the profile's package order here (Load earlier and Load later in the mod menu), where a new mod loads last and wins as it does for every game, and Vortex puts a new REDmod at the back, where it loses; Vortex's `modlist.txt` default-order notification; its "Manual Step Required" and restart dialogs for CyberCAT (a Vortex tool-discovery limit).

**Unproven:** The Cyberpunk 2077 installer pipeline (`internal/installer/cyberpunk*.go`), the archive `modlist.txt` and REDmod deploy (`internal/redmod`, `launchsvc/redmod.go`, this section) has run only against a stand-in script, never against the real REDmod DLC tool or a Cyberpunk 2077 install, natively or through Proton: the installer's final paths are checked against Vortex's own examples, not a game; the REDmod `modlist.txt` order (first wins), the archive `modlist.txt` order and the `Z:` path form under Wine are read from Vortex, not observed. The same holds for converting an archive mod to a REDmod, the game's catalog tools (REDLauncher, REDmod deploy, CyberCAT, run under Proton) and the Install anyway prompt for an unrecognised layout.

**To try with the game** (nothing here has run against a real install; each is one thing for a tester to see): install an archive of each kind in a profile and read Problems; install one that no layout takes with `unknownLayout` at ask, at install and at refuse, and by dropping it, by a download and by `mortar install --allow-unknown-layout`; install a mod that writes `r6/config/settings/options.json` and an old redscript, and answer Install anyway; convert an archive-only mod, Play, and check `mods/<module>` and `r6/cache/modded` hold it, then revert and Play; convert two mods named alike and check the second is numbered; Play with a REDmod and the launch screen's "Compiling REDmods"; remove the last REDmod and Play, and check `r6/cache/modded` was cleared; run REDLauncher, REDmod Deploy Latest Load Order and CyberCAT from Tools on Linux (Proton) and on Windows, and check the game started modded after REDLauncher.

## mod.io

mod.io is a source for Blade & Sorcery (3852), S.T.A.L.K.E.R. 2 (5761), Baldur's Gate 3 (6715, beside Nexus), Deep Rock Galactic (2475), Core Keeper (5289), Timberborn (3659), BONELAB (3809) and Gladio Mori (11453). The player pastes a read-only token from mod.io/me/access in Settings > Accounts; requests go to the account's own host (`u-{user-id}.modapi.io`) through [go-modio](https://github.com/Rethunk-Tech/go-modio), and each download is checked against the MD5 mod.io publishes. Dependencies are listed, never installed unasked.

- **Placement:** games whose loader is `folder` take the archive in their mods target as for Nexus. Timberborn, BONELAB, Gladio Mori and Core Keeper run BepInEx or MelonLoader, so their `modio` target (path role `modioMods`, the game's own Mods folder) takes the archive whole below `modio-<mod id>`, as Paradox Mods does; it is shared by every profile. Whether each game reads a mod one folder deeper than its own is unverified.
- **Baldur's Gate 3:** mod.io files go through the same go-larian paks and `modsettings.lsx` handling as Nexus ones.
