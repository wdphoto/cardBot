# cardBot Changelog

## Unreleased

- Validate command modes and target arguments before setup or writes. Reset requires `--yes`; invalid combinations and flag errors exit 2.
- Require terminal input and prompts for foreground sessions; unattended calls never start setup, and cancelled/EOF setup does not save settings.
- Reserve stdout for requested command results and render the session on stderr. Respect terminal capabilities, no-color settings and CI when styling and animating output.
- Propagate command cancellation through setup, startup, daemon helpers and update; report SIGINT/SIGTERM as 130/143, support operation timeouts, and stop before publishing a cancelled update.
- Add `--offline` and saved `advanced.check_updates`; dry-run no longer writes startup settings/log/version metadata or checks GitHub. Setup no longer synchronizes login jobs.
- Add finite `version` and capability `help` commands, machine-readable results/errors and documented exit classes while preserving the legacy version text and daemon-status JSON schema.
- Add `config show` with effective setting sources and standalone `config setup` with explicit save consent; preserve unrelated saved JSON. Validate one-run naming/verification choices and report normalized values accurately.
- Add read-only `card list` and `card inspect` for a single observation, including media statistics and historical receipt status, without launching a watcher or querying hardware helpers.
- Add `card copy --preview` using the actual read-only plan: full destination paths, selection dates, copy/skip reasons and required bytes. Show concrete actions in legacy dry-run; reject unknown selections and preserve stable names/sidecars.
- Add grouped `daemon run/status/install/uninstall/debug` with legacy spellings retained, staged atomic LaunchAgent replacement and recovery material on partial failure.
- Add `config paths` with the documented legacy singleton namespace; atomically publish/clean only owned PID files. Keep installer record overrides separate from watcher state.
- Make install/uninstall previews non-executing, require explicit elevation/purge consent, report partial failures and retain recovery paths; verify daemon/process cleanup before removing binaries/settings.
- Complete command help/examples, local enum/path completion, `--format text|json` on JSON-capable finite actions and copy progress `--quiet`/`--verbose` without changing the interactive UI.
- Enable explicit `card copy --execute` with the same planner and transfer engine, structured completed-file counts on partial failure, and non-prompting, offline operation. Empty selections never certify a copy; all verified skips count as completed. Store selected dates separately from completion timestamps and coordinate receipt transactions on Darwin/Linux; history-write failures are visible warnings.

## 0.0.11

- An unreadable part of a card or a file that changed size after planning can no longer earn a successful ingest receipt. Fix the cause and retry.
- Reject destinations on the source card, including paths that differ only in case. Replacing a card at the same mount path cannot give the new card the previous card’s scan or receipt.
- Show progress during large file copies; bytes still in a temporary file do not count as completed.
- Deliver observed insertions and removals in order. Reject `--daemon --dry-run` instead of starting a write-enabled session, and report login-agent installation or removal failures.
- Stop setup if settings cannot be saved. Updating the recorded version no longer saves one-run flags as preferences.
- Record absolute install paths. If a legacy uninstall record is relative, supply `--install-dir` rather than risk removing the wrong binary.
- Spring-cleaning cleanup: preserve significant whitespace in manual setup destinations and daemon/launcher working directories; stop rejecting bare-relative edge-space targets; remove the dead daemon-status flag parser; drop unused viper flag bindings; fix Linux volume-UUID basename matching and `/proc/mounts` octal-escape decoding; fsync the updater temp before rename; document safe uninstall via the script.
- Prevent `.cardbot` history writes from following or truncating pre-existing temporary-file symlinks; use exclusive, synced temporary files before publication.
- Isolate tests from live mounts, daemon status, and stdin; add bounded fuzzing and copy/updater fault regressions, and reject empty checksum filenames.
- Refresh SHA-pinned CI/release actions for native Node.js 24 without broadening workflow permissions.
- Harden headless daemon startup, preserve unreadable daemon configuration, and correctly encode executable paths in login plists; add isolated daemon/login lifecycle QA.
- Require Go 1.26.11 or newer for source builds. CI and release builds use the patched toolchain specified in `go.mod`.
- Continue the `0.0.x` patch line toward `0.1.0`. From `0.0.10`, run `cardbot self-update`. Users of older, higher-numbered releases can opt in with the installer; `self-update` will not downgrade them.
- Support timestamp naming beyond 9,999 assets, including selective copies: sequence suffixes grow past four digits without rollover or changing existing mappings.
- Remove speculative card write-access probes; warn only if saving `.cardbot` after an ingest actually fails.
- Describe status as the latest recorded ingest, with historical selection labels rather than implying current backup coverage.
- Group displayed file counts, simplify the completed-scan line, and fix duplicate version prefixes at startup.
- Preserve significant spaces in source/destination paths, fixing planning for Nikon volumes with trailing spaces.
- Isolate detector hardware-lookup test dependencies to avoid races with background card enrichment.
- Bind copy completion to its session, queue insertions while cancellation finishes, and require cancellation before exit/eject during copy.
- Contain destination access with rooted directory handles and reject destination-base replacements between planning and execution.
- Cancel full verification between reads, verify partial files before publication, and recheck planned skips before reporting completion.
- Refuse non-identical destination conflicts and use no-replace final commits.
- Same-stem primaries (such as RAW+JPEG) and their sidecars use the earliest primary's capture time, falling back to file modification time when EXIF is missing. This keeps their folder and timestamp stem together even if only one primary is selected. Existing backups are never renamed or removed; re-ingesting a formerly split pair can create a second copy at its corrected path.
- Preserve malformed/future configuration files and save valid configuration atomically.
- Simplify copy cancellation/event ownership and enforce a real daemon singleton.
- Harden macOS detector lifecycle, updater validation, install/uninstall safety, logging, CI, and release provenance.
- Add external XMP ratings, unsupported-platform build stubs, and representative benchmarks.

## 0.0.10

- Fix cardBot naming conventions
- Fix Go naming conventions
- Clean up project structure

## 0.8.3

- Minor fixes

## 0.8.2

- Changelog shown on first run after update
- Fix cancel copy [\] outside active copy
- Fix timestamp dimming in output

## 0.8.1

- Add changelog output for after cardBot updates

## 0.8.0

- Gear display — shows camera body + lenses from EXIF
- [t] copy today's photos, [y] copy yesterday's photos
- Cleaner timestamp output — no repeated timestamps
