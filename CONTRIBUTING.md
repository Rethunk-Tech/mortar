# Contributing

This is the workflow for maintainers and agents; the rules the code keeps are in [`AGENTS.md`](AGENTS.md), and every command is in [`HUMANS.md`](HUMANS.md).

## Sending a change

Report a bug or suggest a feature through the [issue forms](https://github.com/Rethunk-Tech/mortar/issues/new/choose); report a security problem privately as [`SECURITY.md`](SECURITY.md) says. Changes arrive as pull requests against `main` from a fork or branch: fill in the [pull request template](.github/pull_request_template.md), and CI runs the same gate on every pull request. Translations go through [Hosted Weblate](https://hosted.weblate.org/projects/mortar/) instead.

## Before review

Run `bun run gate` ([`HUMANS.md`](HUMANS.md#gate)); the lefthook pre-push hook runs `gate`, which covers it. Nothing is merged on a red gate, and no hook is bypassed.

## Commits

- Conventional Commits: `type(scope): subject`, one logical change each.
- Stage explicit paths only.
- The body, when there is one, says why; the diff already says what.

## Pending work

Decided work that is not built yet is in [`TODO.md`](TODO.md), with its design in [`docs/design.md`](docs/design.md). When an item lands, delete its TODO entry in the same change.

## Library splits

- Code leaves Mortar as a library (`go-<name>`, or a framework prefix such as `react-`, `mui-` or `dom-` for frontend packages) only when it is usage-agnostic and could serve consumers other than Mortar: a format parser, a protocol client, a platform binding. Product decisions (findings, blame, wording, settings) stay in Mortar; a split that only Mortar could use is named `mortar-<name>`. [go-archive](https://github.com/Rethunk-Tech/go-archive) is the first; [go-desktopenv](https://github.com/Rethunk-Tech/go-desktopenv) holds the desktop portals, Flatpak host commands, console-window flag, per-user folders, desktop-entry escaping, URL-scheme registration and browser native-messaging hosts.
  - A new package or library repo is warranted only when switching Mortar to it deletes more than 200 code lines from Mortar (measured on what Mortar deletes, not the library's size). A client for one external service or protocol (go-modrinth, go-itchio, go-codepair) may stand alone under 200; smaller helpers go into an existing library.
  - Build the library change and Mortar's use of it together with `replace ... => ../<lib>` (`file:../` for npm). Push and tag the library only after Mortar's gate passes against it, then swap the replace for the tag in the commit that lands the feature. A batch makes one push and one tag per library.
