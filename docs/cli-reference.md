# Finite command interface

Running `cardbot` in a terminal still opens the interactive card reader. The commands here return a result and exit without starting that session. They do not need a login agent. Only explicit settings and daemon-management actions save preferences, and only explicit `card copy --execute` transfers files and writes an ingest receipt. Finite local actions do not open the interactive log, stamp settings version metadata or need a network connection; explicit `self-update` is the networked maintenance action. `daemon run` is a separate long-lived watcher.

## Results and errors

Use `--json` or `--format=json` **after the command name** on `version`, `help`, `config show/setup/paths`, `card list/inspect/copy`, `daemon status` and legacy `daemon-status`. Normal finite output is plain text (`--format=text`). Only `text` and `json` are accepted. When both flags are explicitly supplied, their requests must agree (`--json=false --format=text` is text, `--json=false --format=json` is a usage conflict). If either selected format is JSON, a conflicting/invalid format value produces a JSON usage diagnostic whenever parsing can observe that intent, independent of flag order. An invalid `--json` boolean itself is a plain usage error even alongside `--format=json`. With JSON selected, successful calls emit one JSON value on stdout, followed by a newline; lists with no items are empty arrays (`[]`). There are no prompts, animations or banners in machine output. Explicit `--help` remains human help; use the JSON help command below for capabilities.

A failed operation has no completed result on stdout. Its error is returned on stderr as plain text, or as a single JSON object when JSON was requested:

```json
{
  "code": "not_found",
  "exit_code": 4,
  "message": "reading requested card: no such file or directory",
  "hint": "Check the requested path or resource."
}
```

`hint` is optional. `partial` is omitted before a mutating operation starts; it reports the outcome of committed settings work or attempted copy execution, including zero completed files. For `config setup`, it contains `config_files_saved` (one), `config_path`, `destination_path`, `naming_mode` and `verify_mode`, with the same meanings as the save result. For `card copy --execute`, `partial.copy` holds the same copy-report object described below whenever execution has started. A late interrupt or output failure does not undo an atomic settings save, destination publication or already-published receipt. Use `code` or the numeric process status, not the diagnostic wording, for control flow. The JSON selection also applies to usage errors when either format request can be identified through flag parsing before the end-of-flags marker; `--json=false` alone selects text. An invalid JSON boolean such as `--json=maybe` is a plain usage error. If malformed flag syntax prevents the output intent from being identified, the error is plain; put `--json` first among the action's flags to retain JSON for later syntax errors. Output device failures (including a closed pipe) can prevent even a complete diagnostic from being written.

| Exit | JSON code | Meaning |
| ---: | --- | --- |
| 0 | — | Success, including an empty observation or selection |
| 1 | `runtime_error`, `timeout`, `cancelled` | Runtime or operation lifetime failure |
| 2 | `usage` | Invalid argument, flag or command combination |
| 3 | `permission_denied` | Required access denied |
| 4 | `not_found` | Explicitly requested target does not exist (not a disappearing internal inventory entry) |
| 5 | `precondition_failed` | Conflict, changed source or invalid operation state |
| 130 | `interrupted` | SIGINT after cleanup |
| 143 | `terminated` | SIGTERM after cleanup |

The structured exit contract applies to finite commands with JSON support; the legacy session and maintenance adapters continue using their existing human diagnostics and status codes. `--timeout DURATION` bounds an operation; local queries/previews default to 30 seconds. Finite setup, the foreground watcher and `card copy --execute` have no default deadline (interactive answers and media transfer sizes vary). Filesystem/kernel I/O can delay cooperative cancellation. The JSON success document is held until the operation has returned successfully.

New machine fields may be added; existing field names, types and meanings are kept stable. Clients should ignore unknown fields. Incompatible changes require a documented contract change, not an unannounced change in meaning. Copy failures report completed transfer counts rather than presenting partial work as a successful ingest.

## Version and capabilities

```sh
cardbot --version                 # existing script-friendly text
cardbot version --json
cardbot help --json               # root command capabilities
cardbot help daemon-status --json
```

`version --json` provides the `version`, `commit` and `date` strings supplied at build time (`none` and `unknown` for unstamped commit/date values). It performs no update lookup. Text `version` uses the same format as `--version`.

`help [command ...] --json` reports `command` (full command path), `usage`, `description`, optional `examples`, `documentation` URL, `subcommands` and `flags` for that exact command path. Each visible subcommand has a `name`, `description` and optional `aliases` array. Each visible flag has a `name`, optional `shorthand`, `type`, `default` (a string), `description`, and `inherited` boolean. Hidden/internal options are excluded. Help metadata is derived from the registered command tree. An unknown topic is a usage error with command-tree guidance. Human `--help` includes examples and a documentation link. Generate shell completions with `cardbot completion bash` (or `zsh`, `fish`, `powershell`); enum flags and debug modes complete known choices, directory-valued arguments/flags complete local paths only. Completions do not start detection, prompt, write or contact a network.

`daemon status --json` and legacy `daemon-status --json` share the existing report schema and optional-field omission rules. An inactive daemon is a normal observation. Unavailable individual probes (configuration, process, recent log, or LaunchAgent checks) are described by their existing report error/warning fields; a report with such fields is still a successful observation, not proof of daemon health. Invocation, cancellation and output failures are command errors instead.

## Settings

```sh
cardbot config show --json
cardbot config paths --json
cardbot config show --dest ~/Pictures/Job --naming timestamp --verify-mode full
cardbot config setup                                 # standalone text setup
cardbot config setup --dest ~/Pictures/Job --naming timestamp --yes --no-input --json
```

Precedence is explicit flag > nonempty environment variable > present saved field > built-in default:

| Setting | One-run flag | Environment |
| --- | --- | --- |
| `destination.path` | `--dest PATH` | `CARDBOT_DESTINATION` |
| `naming.mode` | `--naming original\|timestamp` | `CARDBOT_NAMING` |
| `advanced.verify_mode` | `--verify-mode size\|full` | `CARDBOT_VERIFY_MODE` |
| `advanced.log_file` | — | `CARDBOT_LOG_FILE` |

Other settings use the saved file or defaults. Paths retain significant whitespace; `~/` expands for filesystem access. The naming and verification choices accept case/space variants. `sha256` and `checksum` are compatibility aliases for full **byte comparison**, not stored checksums. Invalid explicit choices/finite environment overrides are usage errors; saved/legacy normalization retains its fallback behavior, with diagnostics naming the actual chosen mode. `--dest`, `--naming` and `--verify-mode` on the legacy foreground command are one-run choices, including after `--setup`.

`config show` returns:

- `config_path` (string) and `config_status` (`missing`, `valid`, `malformed`, `unsupported-schema`). A malformed/future-schema file can be observed as defaults with warnings; unreadable files fail. This is not permission to replace it.
- `settings`: the typed existing JSON settings shape. `meta` and `$schema` are metadata, not user settings; `daemon.launch_args` may retain its saved/default `null` array representation. This describes the merged preference values, not whether a terminal supports color, whether a login job is running or whether a query performs an update check.
- `sources`: a map from dotted user setting names to `default`, `file`, `environment` or `flag`. Explicit file values equal to a default are still `file`; absent fields, ignored scalar nulls and a `null` launch-argument list are `default`. An explicit empty launch-argument array is `file`. Normalized file values retain the file source, with warnings where applicable.
- `warnings`: array of advisory strings (empty `[]` when none).

`config paths` shows absolute configuration/runtime/PID/lock/default log/record paths, the effective log and exact purge config candidates; the plist field is present on macOS. It is read-only even with no saved configuration. The [state location policy](state-and-installation.md) documents XDG and record overrides, deliberate legacy lock retention, installer recovery and purge scope. There is no implicit project/card config or new config-file-path search. `config setup` is the explicit save action. With `--json`, `--no-input`, CI or no usable input/prompt terminal, supply `--dest`, `--naming` and `--yes` or the command fails with usage status; there are no prompts or picker. In a usable terminal, missing answers can be entered manually and confirmation defaults to no. EOF/cancellation is not consent. Optional `--verify-mode` changes that saved value; omission preserves the saved choice (or its default). Environment overrides are never implicit save answers. Only the accepted setup fields are patched, preserving unrelated and unknown JSON. Invalid/future/unreadable config, a nonregular file, ambiguous duplicate keys in patched objects or an observed concurrent edit are refused. Publication is atomic with a final identity/content check, not a cross-process lock; don't edit the same settings concurrently. Setup does not create the destination or start the watcher, picker or login agent.

The successful save result contains `saved: true`, `config_path`, `destination_path`, `naming_mode`, and `verify_mode` (effective saved choice, not environment overrides). The old `cardbot --setup` still runs the interactive setup/session flow.

## Card observations

```sh
cardbot card list --json
cardbot card inspect "/Volumes/Card " --json
cardbot card inspect --json -- "-relative-card"
```

`card list` makes one local observation of the detector's normal mount bases: `/Volumes` on macOS; `/run/media`, `/media` and `/mnt` on Linux, with Linux's normal one-level user namespace search. Missing mount bases and no candidates are ordinary empty results. An unreadable/incomplete inventory or invalid acquired candidate fails rather than claiming a complete empty list. The result is a path-sorted array of objects with `path`, `name`, `brand` (DCIM naming hint), `total_bytes` and `used_bytes`. There is no background detector or hardware enrichment, so this is not a hardware/reader report.

`card inspect PATH` works independently of saved settings. It requires an existing directory with an actual `DCIM` directory and uses the same source identity and media analyzer as the interactive application. A missing explicit path is exit 4; an invalid card (including absent/non-directory DCIM) is exit 5; incomplete media inventory/metadata errors are fatal rather than incomplete success. The JSON object contains:

- `card`: the same five fields as one `card list` entry, with an absolute path.
- `media`: `file_count`, `total_bytes`, `photo_count`, `photo_bytes`, `video_count`, `video_bytes`, `starred_count` (integer counts and bytes); `dates` (newest first, each with `date`, `file_count`, `bytes`, `extensions`); `bodies` and `lenses` (deduplicated strings). These are recognized photo/video statistics, **not** the full transfer inventory; associated sidecars and other regular files may enter a copy plan.
- `receipt`: `state` (`absent`, `readable`, `invalid`, `unavailable`), `has_recorded_ingest` (boolean), and `entries` (array of valid historical receipts using the existing `mode`, `timestamp`, `destination` and optional `selection_date`, counts/verification/version fields). An unreadable or malformed receipt is advisory and may still contain readable historical entries. Neither a receipt nor the count of media proves that the current card is backed up.
- `warnings`: array of advisory strings. All inspect arrays are `[]` when empty; no configuration or receipt is initialized by the query.

Use an explicit `--` before paths that begin with `-`; put flags before that marker. For the interactive positional form, `cardbot -- card` or `cardbot ./card` disambiguates a directory whose name is also a command. Unsupported runtime platforms return an explicit error, not an invented empty card list.

## Copy preview

```sh
cardbot card copy "/Volumes/Card " --preview --select photos --dest ~/Pictures/Job
cardbot card copy "/Volumes/Card " -n --select selects --naming timestamp --verify-mode full --json
```

Select exactly one of `--preview` (or `-n`) and `--execute`. Bare requests, both true, or both false fail before accessing card/settings; an explicit false value does not select a mode. The legacy `--dry-run` remains a separate interactive preview session (explicit eject remains possible only there).

Selections are `all` (default, `a`), `photos` (`p`), `videos` (`v`), `selects` (`starred`, `s`), `today` (`t`), and `yesterday` (`y`). An unsupported selection is usage error 2, never all files. Dated selections choose photos using the local calendar day captured once at the start of the operation, not the time when planning completes. The result's `selection_date` is that `YYYY-MM-DD` (empty string for non-dated modes). Menu gating, filtering and receipt completion use the same date snapshot. A completed relative-day menu choice is keyed by mode and date for this session. Empty valid selections succeed with an empty plan; this does not authorize an ingest receipt.

The preview loads effective settings (refusing malformed/future configurations), acquires and analyzes the same card, and returns the real copy plan without executing it. The result contains:

- `card_path`, `destination_base` (absolute resolved roots), `selection`, `selection_date`, `naming_mode`, `verify_mode`.
- `files`: complete array of objects with `source_path`, `source_relative_path` (below DCIM), `destination_path` (including date directory and final name), `date`, `size_bytes`, `action`. Actions are `copy`, `skip-size-match` (same size, not content identity), and `skip-identical` (full comparison). Sidecars and timestamp sequence names follow the existing planner; selection does not renumber existing asset mappings.
- `totals`: `files`, `files_to_copy`, `files_to_skip`, `total_bytes`, `bytes_required`, `bytes_skipped`, all integers. These are planned counts, not completed work.
- `warnings`: array of advisory strings. JSON always includes every planned file; human output caps detail at 200 and reports the number hidden. Both show actual actions and destinations, not just renamed filenames.

Existing non-identical destination conflicts and source-containment failures fail planning; no overwrite control is provided. Preview is a read-only **snapshot**, not a reservation or guarantee of free space, future identity, writability or successful temporary-file publication. Execution must revalidate. Full verification may read existing payloads but never writes them. No destination, settings, log, history, login or media mutation, eject or network lookup takes place during preview.

## Execute a finite ingest

```sh
cardbot card copy "/Volumes/Card " --execute --select photos --dest ~/Pictures/Job --verify-mode full --json
```

Explicit execution acquires and analyzes the card, builds the same plan as preview and executes that plan once using the existing per-file rooted transfer, verification and no-replace publication. It does not launch the reader or prompt, persist settings or open logs, contact the network, eject, delete or format media. Settings and destination options are the same as preview. There is no overwrite option. Use `--timeout` to bound the entire operation if needed. Human terminal stderr can show plain periodic progress; `--quiet` (`-q`) suppresses it, while `--verbose` (`-v`) on text execution shows progress at file boundaries/intervals even without a terminal or in CI. Quiet and verbose both true is a usage error; verbose also conflicts with preview or JSON. JSON stays quiet (including `--quiet`), with stderr available for one error document. Requested final results/errors are never suppressed by quiet. Other finite queries are inherently plain/concise; root `--verbose` remains the legacy startup-settings flag.

The completed copy report includes:

- `card_path`, `destination_base`, `selection`, `selection_date`, `naming_mode`, `verify_mode` as in preview.
- `status`: `complete` for nonempty accounted success (including all-skipped), `empty` for a valid empty plan, or `incomplete` in partial failure reports. Empty plans include `empty_reason` (`empty_card` when DCIM has no regular files; `no_matches` otherwise). No destination or receipt is created for either empty outcome.
- `files_planned`, `files_copied`, `files_skipped`, `bytes_copied`, `bytes_skipped`, `elapsed_ms` are integers. Counts reflect completed file publications and revalidated skips, not bytes in flight or estimated plan actions. `size` skips only establish matching size; `full` establishes byte identity at verification time.
- `receipt_state`: `written`, `not_written` (empty or incomplete), or `warning` (nonempty transfer accounted for, but receipt could not be saved). `warnings` is an array, empty when none. A history warning is successful media execution (exit 0), not a guarantee of receipt persistence.

An interrupted or failed execution retains completed destination files and cleans owned temporary files, with counts in the error's `partial.copy` report; it does not write a new successful receipt. No rollback or deletion of already-published files/receipts after a late failure. A subsequent invocation plans afresh, rechecking skips and conflicts. If a late signal or output failure occurs after successful completion, the partial report may still say `complete` and `written`.

The existing v2 on-card receipt retains one latest entry per canonical mode, totals new files plus accepted skips, and records verification method. Relative-day operations add optional `selection_date` (captured date), while `timestamp` remains completion time. Older entries without dates are historical selections with unknown exact selection date, not evidence of current coverage; no read-time migration.

Concurrent transfers use the existing no-replace guards; overlapping destination work can fail, not overwrite. Current Darwin/Linux writers serialize the receipt read/merge/publish transaction with a nonblocking advisory lock on the acquired card directory. A busy or unsupported lock, unknown receipt schema or read-only media produces a receipt warning instead of a stale write; retry after the other operation finishes. Older clients and external writers do not participate in this advisory lock. Different mode entries merge on successful writes; the latest successful receipt for a mode replaces its previous entry. Physical-card/filesystem-specific verification remains a separate release gate.

## Daemon actions

| Command | Legacy equivalent | Behavior |
| --- | --- | --- |
| `cardbot daemon run` | `cardbot --daemon` | Headless watcher until cancelled; needs valid saved settings; no default deadline |
| `cardbot daemon status --json` | `cardbot daemon-status --json` | Read-only configured/installed/loaded/PID observations; existing schema, optional recent launcher lines |
| `cardbot daemon install` | `cardbot install-daemon` | Explicit macOS login-agent installation/replacement; valid saved settings required |
| `cardbot daemon uninstall` | `cardbot uninstall-daemon` | Explicit macOS job removal; safe repeat if absent |
| `cardbot daemon debug status/on/off` | `cardbot daemon-debug status/on/off` | Observe or save the debug preference, without restarting a live watcher |

Choose a single debug argument (`status`, `on` or `off`); omission means status. The installed LaunchAgent keeps its existing label/arguments. The watcher never directly transfers media. Management actions use human diagnostics, while status also supports the structured format. Refer to the [state and recovery guide](state-and-installation.md) for exact paths, failure states and installer/uninstaller behavior.
