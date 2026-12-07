# Development workflow

[AGENTS.md](../AGENTS.md) is the working agreement for this repository. This guide describes the branch, ticket, verification and release gates in more detail. The [README](../README.md) explains the product and public release roadmap; the maintainer's local Tank holds the technical backlog and work records.

## Branches

| Branch | Purpose |
| --- | --- |
| `live/v008_namehere` | Active milestone development — the hot mic. Create it from the agreed stage checkpoint. |
| `feat/<ticket>-<subject>`, `fix/<ticket>-<subject>` | Optional isolated work based on the live milestone. |
| `stage` | Accepted milestone integration, final QA and release preparation. |
| `main` | Accepted production source, default branch and only release branch. |

```text
topic work -> live/vNNN_milestone -> stage -> PR -> main -> approved release tag
```

### Milestone and version names

Use `live/vNNN_<milestone-name>` when the three components of the agreed target SemVer are single digits: `v008` refers to `0.0.8`, and `v010` refers to `0.1.0`. These are naming examples, not assignments of a milestone or a release instruction. If a component reaches two digits, use an explicit dotted version (for example `live/v0.10.0_name`) rather than an ambiguous compact code.

Record the full intended version and branch in the agreed milestone plan or Tank. The number in a branch name is a reference, not a source of release metadata. `VERSION` is authoritative for development builds (with `-dev`); release tags always use full stable `vMAJOR.MINOR.PATCH`. Do not infer a version, change VERSION or reserve/publish a tag merely because a ticket or milestone exists.

Prefer one active milestone at a time. Parallel independent tasks can use topic branches and separate worktrees; multiple active milestones need an agreed integration order and synchronization with stage.

### Start work

Before editing:

```sh
git status -sb
git worktree list
git branch -vv
```

Confirm the current branch, base commit, remote (`origin` is the canonical `wdphoto/cardBot` repo), scope, relevant ticket and definition of done with the maintainer. New milestones branch from the current accepted stage checkpoint after agreement on scope and target version. Stage is for integration and approved maintenance, not unplanned feature development; do not develop directly on main.

Do not discard another person's edits, overwrite a worktree, or switch an editing agent's branch underneath it. Preserve unpushed commits. Do not publish branch commits simply because a local task is complete.

## Development, review and integration

1. **Agree on the task.** Alpha understands the required outcome and constraints, relevant Tank ticket, base branch and proposed verification.
2. **Develop.** For behavior changes, follow TDD: write a failing test, see the expected failure, implement the smallest correct change, then refactor. For documentation-only or mechanical changes, use appropriate checks rather than inventing behavior tests.
3. **Review.** For meaningful code changes and changes to safety/release behavior, provide Review a fresh read-only session with the objective, agreed criteria, relevant instructions, base, diff, checks and limitations. Review supplies concrete findings or states none. If independent review is unavailable, disclose that and agree how to proceed; self-review is not independent review.
4. **Resolve and commit.** Alpha checks findings, fixes or explains them, reruns affected tests and records the result. Keep commits focused (e.g. `fix(cli): reject incompatible modes (0010)`) and use configured signing rather than bypassing it. Do not commit unrelated work or secrets.
5. **Integrate.** Bring reviewed topic work into the live milestone, and the accepted milestone into stage. Verify actual ancestry/diff and tests; use a normal merge or fast-forward where appropriate, not a rewrite of shared history. Local integration is fine for an agreed task; a separate PR for every small topic or milestone is optional. The production PR from stage to main is mandatory.

Alpha may answer small tasks in one session. Sidecar is for independent questions or scoped changes, and receives the base, allowed files, requirements and expected checks. Each editing agent works in its own worktree. Alpha alone integrates their results and maintains real project knowledge/tickets. Never let agents edit the same working tree concurrently.

Keep documentation and changelog current where a change justifies them. Do not create process artifacts solely for their own sake. Report the checks actually performed, any findings unresolved, and hardware/other coverage that is still missing.

## Tank

The local maintained core is `.tank/`. Read its root navigation before loading the relevant ticket or documentation. The maintainer and Alpha agree on scope/state; drafts and handoffs are records, not permission to start work. Respect editing modes and use checked saves for authored knowledge. Keep `notebook/TODO.md` and actual ticket evidence up to date, including intentionally deferred findings.

A milestone groups work and can have dependencies; use the allocated numeric ticket IDs in commits and handoffs. Only record completed work or close accepted tickets when the required outcome and verification are established. Don't move or delete historical work as a byproduct of tidying.

The core, local agent settings, generated binaries, local configs/logs and other ignored material are not part of release or PR contents. A fresh clone can use this guide without Tank; if the maintained core isn't available, report the follow-up rather than creating another project backlog.

## Verification

Use synthetic, temporary fixtures for normal tests. They must not read/modify attached cards, real login jobs, user settings, installed binaries or remote services. Do not run actual copy/eject, folder-picker, launchd, install/uninstall, update or permission/sleep/wake tests by default. Ask for explicit approval of live operations, and keep their results separate from unit/contract tests.

Normal local/release builds use the polling macOS detector. The `cardbot_native` build tag is opt-in; keep `CARDBOT_TEST_LIVE_DETECTOR=0` for local automated verification. Hosted CI has an intentional native-backend test.

During a Go change:

```sh
go test ./...
go build ./...
```

Use focused package/test filters during the TDD loop; at integration and before release, run the full applicable checks:

```sh
CARDBOT_TEST_LIVE_DETECTOR=0 make test
go build ./...
go vet ./...
for script in scripts/*.sh; do bash -n "$script"; done
bash scripts/qa_release_version.sh
```

`make test` runs `go test ./... -count=1 -race`. Run `gofmt` on changed Go files. `make build` builds a development binary using VERSION and build metadata; `make clean` removes generated output. Keep shell and installer QA isolated to temporary homes and fake commands (`bash scripts/qa_052_installer_safety.sh`, also run in Linux/macOS CI); do not run all smoke/capture scripts indiscriminately.

For changes to the terminal presentation or cancellation lifecycle, the Go suite retains plain/color operator-view goldens in `cmd/testdata/startup_*.golden` and `app/testdata/operator_*.golden`. They quote control bytes and normalize fixture paths and timestamps; review intentional changes before regenerating with `go test ./cmd ./app -run '^Test(StartupOperatorViewGolden|OperatorViewGolden)$' -update`. On macOS/Linux also run `python3 scripts/qa_cli_terminal.py`: it builds a temporary test binary and exercises actual PTY cursor controls, interrupted synthetic copies and full-verification cleanup with fake detection. This is automated terminal QA, not physical-card or real GUI sign-off.

[CI](../.github/workflows/ci.yml) runs the same uncached race suite as local QA on Linux and macOS, plus synthetic PTY checks, vet, Staticcheck and release-build vulnerability scans on both platforms. It also checks formatting, shell/release-version policy, build/version output, platform compilation, and the artifact upload/download round trip. The `cardbot_native` detector has separate native-tag checks on hosted macOS. Use the actual candidate and inspect CI results before acceptance. For platform-specific changes, cross-target Staticcheck (for example `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 staticcheck ./...` on macOS) helps catch unused or invalid code excluded by the local build tags.

CI runs on pushes to live milestone branches, stage and main, and PRs targeting those branches. The named **CI gate** job succeeds only if all verification jobs succeed; it is the stable check to require in GitHub's main-branch rules. Repository protection is configured separately by the maintainer. Keep the compatible Go version in `go.mod`, the full-SHA action pins and pinned analysis tools current through reviewed maintenance; the CI and release workflows must use matching shared build/artifact actions. The supported release matrix is macOS/Linux arm64 and amd64; Windows cross-builds are not runtime support.

If a check fails or cannot run, distinguish a real regression from an environmental limitation. Explain what remains unverified and the next check required. Do not waive a safety or release gate merely to get green output.

## Stage, production and release

### Prepare on stage

After the accepted live work comes together on stage, review the integrated change, resolve integration findings and run applicable local and hosted release checks. Ensure the intended target version and CHANGELOG/README agree. Keep `VERSION` in development form, e.g. `0.1.0-dev`; the tagged release workflow supplies the stable version via build flags. Do not set a stable VERSION on the source candidate.

For a planned release, obtain approval for real hardware verification. Use the candidate commit's normal polling build, a spare card with known contents (preferably write-protected), a new empty destination off the card with sufficient space, and full verification. Compare actual media counts and SHA-256 hashes independently, accounting for deliberate renaming. Record the commit, platform, result and receipt warnings/limitations. A read-only preview or tiny synthetic transfer is not a physical-transfer sign-off. If hardware QA is not possible, only an explicit maintainer exception **for that release** can substitute; prior exceptions do not carry forward.

Validate prospective release tag names without publishing:

```sh
set -o pipefail
dev=$(< VERSION)
git ls-remote --refs --tags origin 'v*' | awk -F'refs/tags/' '{print $2}' |
  bash scripts/check-release-version.sh "v${dev%-dev}" "$dev"
bash scripts/qa_release_version.sh
```

Use the complete remote tag list, not just local tags or the numerically highest historical tag. Preserve reserved historical tags and the active-line monotonic policy in [check-release-version.sh](../scripts/check-release-version.sh). Never reuse or move a historical tag (including `v0.1.2`), relax the guard or weaken the updater's no-downgrade policy.

### Accept on main

Open a PR from stage to main with the milestone scope, relevant ticket IDs, review findings, test/CI results and remaining limitations. **Merge only after explicit maintainer approval.** No direct feature or release-preparation commits to main. Review the final accepted commit and confirm that the build-relevant contents match the tested candidate; if they differ, repeat affected verification. Main is production source, and a merge is not itself permission to publish a binary.

### Publish separately

Only after explicit release approval, use the accepted, verified commit on origin/main for the agreed stable tag. Confirm the tag matches VERSION without `-dev`, the approved commit is on main, the preflight/CI and hardware sign-off (or explicit exception) are current, and the release scope is correct.

The [release workflow](../.github/workflows/release.yml) is triggered by a pushed tag. It validates ancestry and version/tag reserved names, builds the supported single-binary assets, publishes their SHA-256 manifest and attests provenance. Use the configured release-tag signing and verify the signature; never disable signing to bypass a failure. Use explicit refspecs with `--no-follow-tags` when publishing the approved ref; do not accidentally push unrelated tags or replace an existing one. Verify the published tag ancestry, successful workflow, matching assets/checksums/attestations and GitHub Latest after publication. Do not promise release success before checking it.

### Continue

Synchronize stage with the accepted main using a non-rewriting integration. Set the next agreed development VERSION (with `-dev`) on the development path, not by an unapproved direct commit to main. Start the next live milestone from the synchronized stage. Verify that topic/milestone branches and worktrees are fully integrated and obtain explicit approval before deleting or removing them. Never force-push or rewrite shared history.
