# cardBot

A CLI tool for camera memory cards.

![cardBot screenshot](screenshot.png)

## DISCLAIMER - Built with AI

cardBot was built with the assistance of AI coding tools. This project is an experiment in using large language models to prototype and build an application in Go, a programming language I have minimal experience with. That will likely show throughout the codebase. Use this software at your own risk. There is no warranty — but does anything really have a warranty anymore? It should be the fastest ingestion tool in the West, though. Enjoy.

## What cardBot does

- Detects camera memory cards on macOS
- Generates an overview of card content (file count, type, dates, equipment data, etc.)
- Copy modes: all, selects (starred), photos only, videos only, etc
- Rename files during copy operations
- Tracks card copy status

## Platform Support

| Platform | Status | Notes |
|----------|--------|-------|
| macOS | Primary | Release and normal local builds use polling; native DiskArbitration is opt-in for development |
| Linux | Best effort | Untested |
| Windows | Ugh | Someday, Maybe |

Recommended minimum: macOS 10.13 High Sierra (according to the clankers)

## cardBot's Codebase

**Follow one photo.** Suppose `DCIM/100CAM` contains `A.NEF`, `A.XMP`, and `B.MOV`. The [analyzer](analyze/analyze.go) counts one photo. Why does `p` + Enter copy **two** files? The [menu parser](app/input.go) recognizes `p`; [handleCopyCmd](app/handlers.go) starts a worker with the current scan; [copyFiltered](app/commands.go) selects photos. [PlanCopy](cardcopy/copy.go) walks DCIM again and includes `A.XMP` because it shares the selected photo's directory and stem. The movie stays out. Try the [filter test](cardcopy/copy_filter_test.go) without a camera:

```sh
go test ./cardcopy -run '^TestCopy_Filter$' -v
```

For the surrounding code, read these files in pairs:

| Question | Start here | Test to read alongside it |
| --- | --- | --- |
| Where does `--dest` take effect without changing my saved destination? | [CLI startup](cmd/startup.go) applies overrides **after** setup; [RecordVersion](config/config.go) patches the saved JSON, not the effective config. | [Config persistence](cmd/config_persistence_test.go) |
| What if another card appears at the same mount path? | [App.Run](app/app.go) handles removal and copy completion; [Source.Open](fsutil/source.go) checks which directory was actually opened. | [Card replacement before the receipt](app/card_session_test.go) |
| When is a file considered copied? | [copyToDir](cardcopy/copy.go) checks the partial before publishing the final name. The [on-card receipt](dotfile/dotfile.go) records an ingest, not a list of files still backed up. | [In-flight vs. completed bytes](cardcopy/progress_stream_test.go) |
| Who does the copying at login? | The [watcher](daemon/daemon.go) reports an insertion. Its [CLI callback](cmd/daemon_cmd.go) requests a **separate foreground process**; the watcher doesn't ingest. | [Terminal launch arguments](launch/terminal_test.go) |

The longer walkthrough lives in the maintainer's local Tank at `.tank/codemap/ingest-walkthrough.md`. Tank isn't included in a fresh clone. To read the last versioned edition from this branch's history, run `git show 5a50cb4:CODE_GUIDE.md`.

- **~7 MB** installed binary (single executable, no runtime dependencies)
- **~8,500** lines of Go source across 16 packages
- **~8,100** lines of tests

## Installation

The easy install:

```bash
curl -fsSL https://raw.githubusercontent.com/wdphoto/cardBot/main/scripts/install.sh | sh
```

The installer checks release checksums before replacing a binary. Use `sh -s -- --dry-run` after the pipe to preview (the script itself is downloaded, but it downloads no assets). By default it never elevates; if `/usr/local/bin` is unavailable it falls back to `~/.local/bin`. Explicit `--install-dir` is never silently redirected. Use `--sudo` only when you want elevation for that destination; noninteractive calls use `sudo -n`. See [state paths and installer recovery](docs/state-and-installation.md).

## Development versions

`VERSION` is the source of truth for development builds, currently **`0.0.12-dev`**. Both `go build` and `make build` use it; `make build` also records the commit, dirty-tree state, and build date separately. Local builds no longer derive their version from the nearest Git tag.

The `0.0.x` line is alpha development. [**`v0.0.11`**](https://github.com/wdphoto/cardBot/releases/tag/v0.0.11) is the current published release; `v0.0.12` is the next alpha version, not yet released. **`v0.1.0`** remains the first public release target. See [GitHub Latest](https://github.com/wdphoto/cardBot/releases/latest) for the current download. From `0.0.10`, run `cardbot self-update`. On an older `0.8.x` or `0.9.0` release, SemVer treats `0.0.11` as lower: rerun the [installer](#installation) if you want to switch lines. The updater will not downgrade an existing binary.

Go’s `@latest` selects by SemVer, not GitHub’s Latest label; it currently resolves to the historical `v0.9.0` tag. Use the installer for a release binary, or check out the exact tag when building from source.

Release tags must be stable `vMAJOR.MINOR.PATCH`, match `VERSION` without `-dev`, point to a commit on `main`, and not fall below another tag on the active release line. The pre-`v0.0.10` public tags (`v0.1.2`, `v0.8.0` through `v0.8.3`, and `v0.9.0`) are preserved and cannot be reused. In particular, skip `v0.1.2` when the new line gets there. Published binaries take their version from that validated tag; ordinary source builds remain development builds. After a release, advance `VERSION` to the next intended version with `-dev`.

## Usage

Start the familiar interactive card reader:

```bash
cardbot
```

Or run a finite command and return immediately, without launching the reader:

```bash
cardbot version --json
cardbot config show
cardbot config paths --json
cardbot card list
cardbot card inspect "/Volumes/Your Card" --json
cardbot card copy "/Volumes/Your Card" --preview --select photos --dest ~/Pictures/Job
cardbot card copy "/Volumes/Your Card" --execute --select photos --dest ~/Pictures/Job --verify-mode full --json
```

The finite observations and previews are read-only. `card copy` requires an explicit `--preview` (or `-n`) or `--execute`; the latter transfers files without prompting and records a completed ingest when possible. It never overwrites media destinations or automatically ejects. Empty selections do not record an ingest; already-present files are accounted for using the selected verification policy. `config setup --dest ~/Pictures/Job --naming timestamp --yes` explicitly saves settings and exits without starting the watcher. See the [finite CLI reference](docs/cli-reference.md) for settings precedence, JSON schemas, exit codes and preview actions. Finite queries use text by default or `--json` / `--format=json`. Text execution supports `--quiet` to suppress optional progress or `--verbose` to show progress even without a terminal; final results and errors remain visible.

For the legacy interactive analysis and copy-preview session (no media copies or `.cardbot` writes):

```bash
cardbot --dry-run "/Volumes/Your Card"
```

Copy commands become previews in this interactive session. Dry-run uses saved settings or in-memory defaults plus one-run overrides; it does not run first-time setup, open a log, stamp version metadata or check for updates. `e` still ejects the card **only if requested**. Quit with `Ctrl+C` to leave it mounted.

Quit cardBot with `Ctrl+C` (or EOF in an interactive terminal). On SIGINT/SIGTERM, cardBot cancels work, waits for owned copy/scan cleanup and exits with status 130/143. Completed files are retained; interrupted partials are cleaned up only by their owner. A blocked kernel or device read can delay shutdown.

`--timeout <duration>` sets an explicit operation deadline (for example `--timeout 20s`). The watcher has no default lifetime limit; daemon-management commands default to 30 seconds, self-update to 60 seconds, and the startup update lookup is capped at 5 seconds. OS helper calls have their own bounds.

In a normal terminal session (not dry-run), cardBot offers first-time setup if no config file is present. Cancelling the folder picker or reaching EOF during setup leaves settings unchanged. Pressing Enter on an offered default accepts it.

The foreground session requires terminal stdin and stderr. With redirected input or `CI=true`, a bare `cardbot` prints help and exits; explicitly requested sessions (a card path, `--setup` or `--dry-run`) report usage error 2 rather than prompting. `--no-input` disables interaction, and `--interactive` can override CI only when the actual input and prompt streams are terminals. The daemon remains a separate headless watcher.

The interactive presentation (including prompts, scan summaries and progress) is on stderr; stdout is reserved for requested command results such as `--version` and `daemon-status --json`. `--no-color`, `NO_COLOR`, `TERM=dumb` or the saved `output.color=false` preference disable styling and terminal redraws. Redirected diagnostics and unattended sessions do not animate.

Normal foreground startup checks GitHub's latest-release metadata once to report available updates. This is a version lookup, not a media upload or an automatic installation. Use `cardbot --offline` to skip it for one session, or set `advanced.check_updates` to `false` in the saved JSON configuration (also applied by daemon-launched sessions). Dry-run always skips it. Offline mode does not otherwise disable normal session settings/logging. The watcher itself does not need an update check; `--daemon --offline` is rejected because it would not configure its child sessions.

Update explicitly to the latest version (requires network access):

```bash
cardbot self-update
```


To run the setup again:

```bash
cardbot --setup
```

Setup changes destination and naming settings, not the login job. The watcher and macOS login agent have their own commands:

```bash
cardbot daemon status --json
cardbot daemon run
cardbot daemon install       # macOS, explicitly install the login job
cardbot daemon uninstall     # macOS, explicitly remove the login job
cardbot daemon debug status
```

Legacy `--daemon`, `install-daemon`, `uninstall-daemon`, `daemon-status`, and `daemon-debug` remain supported. Debug on/off saves preferences for the next watcher start; it does not restart the running job. Use `cardbot help daemon --json` to inspect capabilities and `cardbot completion zsh` (or bash/fish/powershell) for shell completion output.

Resetting removes the saved settings file (not the login job). Confirm that deliberately with `cardbot --reset --yes`. Reset cannot be combined with a card target, dry-run or another action; conflicting modes and invalid flags exit with status 2.


## Commands

| Key | Action |
|-----|--------|
| `a` | Copy all files to destination |
| `s` | Copy selects (starred/picked) |
| `p` | Copy photos only |
| `v` | Copy videos only |
| `t` | Copy today's photos |
| `y` | Copy yesterday's photos |
| `e` | Eject card |
| `x` | Exit current card |
| `i` | Show card hardware info |
| `\` | Cancel copy in progress |
| `?` | Help |


## Roadmap

| Version | Focus | Status |
|---------|-------|--------|
| **0.0.7** | Code Refactor | Complete |
| **0.0.8** | Card copy operations | Complete |
| **0.0.10** | Release/copy correctness pass | Complete |
| **0.0.11** | Ingest safety fixes and release hardening | Published alpha |
| **0.0.12** | CLI foundations, queries/preview/one-shot ingest and lifecycle polish | In development (unreleased) |
| **0.1.0** | First public release target | Planned |
| **Later** | Copyright check and injection | Planned |

For contributing and release procedures, see the [development workflow](docs/development-workflow.md). Active milestones use `live/` branches, `stage` integrates completed work, and `main` is the accepted production branch.

The maintainer's technical backlog is in Tank at `.tank/notebook/TODO.md`, with supporting audits under `.tank/knowledge-base/reviews/`.

Timestamp naming is deterministic across selective copies of the same card. The sequence suffix uses a minimum of four digits (`0001` … `9999`, `10000` …) and grows without rollover, so cards with 10,000+ assets work in all and selective modes. Existing four-digit mappings are preserved; padding does not change based on the card's total file count. cardBot never replaces an existing destination during ingest. Default `verify_mode=size` skips same-size files without proving content identity; use `advanced.verify_mode=full` for byte-level comparison. Full verification checks the temporary copy before publishing its final filename.

During a copy, cancel with `\` and Enter and wait for completion before ejecting or exiting the card. A pre-existing `.part` file blocks that file's copy rather than being deleted or overwritten automatically.

cardBot never deletes source media or formats cards. A successful ingest may update the card's `.cardbot` history; if that write fails (for example, on a write-protected card), cardBot warns without treating the completed ingest as failed. It does not create write-access probes.

The displayed status describes the **last recorded ingest**, not whether every current file is backed up. Dated ingests record the selected calendar day separately from completion time; older receipts without a known date label that date as not recorded. Formatting in the camera erases `.cardbot` along with the media; “No recorded ingest” means no readable record was found, not that the card has never been copied. Verify your destination independently before formatting.


## Uninstalling

```bash
# Preview the downloadable uninstaller (no deletion or process changes)
curl -fsSL https://raw.githubusercontent.com/wdphoto/cardBot/main/scripts/uninstall.sh | sh -s -- --dry-run

# Remove login agent and verified installed binaries, retaining settings/logs
curl -fsSL https://raw.githubusercontent.com/wdphoto/cardBot/main/scripts/uninstall.sh | sh

# From a checkout, preview then explicitly confirm removal of named settings/default logs
sh scripts/uninstall.sh --purge --dry-run
sh scripts/uninstall.sh --purge --yes
```

For a custom location, use `--install-dir /absolute/path` and the same `CARDBOT_STATE_DIR` used at installation. `--sudo` permits elevation only for known/explicit binary paths. Active or uncertain processes, failed required removals, and partial login cleanup cause a nonzero status and retain recovery records. The uninstaller never recursively removes user directories, custom logs, media receipts, or daemon locks. See [state paths and installer recovery](docs/state-and-installation.md).

## License

MIT — see [LICENSE](LICENSE).
