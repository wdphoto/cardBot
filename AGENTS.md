# AGENTS.md

Scope: the entire cardBot repository. Follow more specific guidance in a subdirectory when working there.

## Project

cardBot is a Go CLI for camera memory-card ingest: detection, analysis, selective copying, naming, ingest history and daemon/login workflows. macOS is primary, Linux is best effort, and Windows is not a supported runtime platform.

- Canonical repo: [wdphoto/cardBot](https://github.com/wdphoto/cardBot), with remote `origin`.
- Go module: `github.com/wdphoto/cardBot`. The camel-case spelling is intentional; keep imports, docs, installers and the updater aligned.
- The executable is `cardbot`. Start with the [README's codebase walkthrough](README.md#cardbots-codebase), `cmd/` for CLI routing, `app/` for the interactive session, and `analyze/` and `cardcopy/` for ingest logic. Platform helpers and state have their own packages.

## Workflow

The maintainer and Alpha agree on the task, scope and what counts as done before implementation. Raise risks to user data, release correctness or unnecessary complexity before proceeding. For branches, Tank tickets, testing and releases, follow the [development workflow](docs/development-workflow.md).

### Agents

#### Alpha

**Sol on Max** (preferred)

Alpha runs point. For small tasks, keep planning, code and tests in Alpha's session. When a meaningful code diff is ready, Alpha hands it to Review, checks the findings and reports back to the maintainer.

Alpha maintains Tank and writes the project documentation while the work is in context. Record decisions and why, the checks that ran, their results, and what remains unverified.

#### Review

**Ergo on xhigh** (preferred)

Start a fresh session for every independent code review. Give Review the goal, agreed requirements, relevant project guidance, baseline, diff and test results, not Alpha's chat history. Review reports concrete bugs or missing tests with file and line references, or says it found none. It does not edit the patch. Alpha evaluates and resolves the findings.

#### Sidecar

**Luna on Max** (preferred)

Bring in Sidecar for a question or change that can stand on its own. Give it a clear scope and a separate worktree if it edits code. Sidecar returns findings or a patch with test results; Alpha handles integration.

These assignments are preferences, not requirements for a particular agent harness. If independent review or delegation is unavailable, say so; do not claim it happened. Keep the process proportionate to the work.

## Git workflow

- `live/v008_namehere` is an example active milestone branch (target version `0.0.8`). **live is the hot mic:** day-to-day development happens here.
- `stage` is the integration, final QA and release-preparation branch.
- `main` is the accepted production/default and release branch.

**Start:** Check `git status -sb`, `git worktree list` and the relevant ticket. Work from the agreed active live branch, or on stage for approved integration/maintenance. Do not touch other checkouts or sandbox copies.

**Split:** Use `feat/<ticket>-<subject>` or `fix/<ticket>-<subject>` from the live milestone when useful. Give each editing agent its own worktree.

**Integrate:** Keep commits focused and include the ticket ID where applicable. Alpha checks the diff, Review's findings and tests before integrating topics into live and accepted milestones into stage.

**Accept and release:** Complete integration and release checks on stage, then open a PR to main. Merge only after explicit maintainer approval. Publication (tag/push) needs separate release approval. Synchronize stage with accepted main before the next milestone.

Never bypass the production PR, force-push or rewrite shared history. Do not delete branches, tags or worktrees without explicit confirmation. Keep approved changes committed and the tree clean unless the maintainer requests otherwise; preserve unrelated edits.

## Code

Write idiomatic, concise code for the next human reader. Use clear names and comments that explain why a non-obvious choice matters. Prefer small, focused changes over abstractions or unrelated cleanup.

### Go and CLI

Use `gofmt`, explicit error handling with operation context, typed settings, and appropriate context propagation. Keep platform-specific behavior behind existing OS files/build constraints. See [go-skills](https://github.com/spf13/go-skills) for Go and Cobra/Viper conventions.

Use [CLI Style](https://cli.style/) for new CLI work, particularly safe previews, terminal detection, stdout/stderr, machine results and actionable errors. Preserve the interactive workflow, existing command compatibility and safety invariants; change user-facing text intentionally and update golden tests when needed.

### Tools

Prefer Homebrew for standalone macOS developer tools; check availability before adding them. Prefer Python's standard library for scripts, or a project-local virtual environment if a third-party package is necessary. Avoid unnecessary dependencies and do not vendor without approval.

## Testing

**TDD first.** Before changing behavior, write a test for the outcome we want. For a bug fix, reproduce it in the test and see it fail for the expected reason. Make the smallest change that passes, then refactor while keeping it green.

Use fast unit tests for rules and integration/contract tests for boundaries. Cover normal inputs, edge cases and failures; table-driven tests and small synthetic fixtures work well. Run focused tests during the TDD loop and broader suites at integration.

For Go code changes, run at least:

```sh
go test ./...
go build ./...
```

Prefer `CARDBOT_TEST_LIVE_DETECTOR=0 make test` (full race suite) before committing meaningful Go changes. `make build` stamps the dev binary; `go vet ./...` and shell syntax/CI checks are described in the [development workflow](docs/development-workflow.md).

Test with temporary cards, destinations, configuration and fake system services. Leave live detector opt-ins disabled locally. Do not run hardware smoke tests, real media transfers, eject, live picker/login changes, installer/uninstaller or self-update as routine QA. Each requires explicit approval for its actual side effects. If a check cannot run, say why and what is needed next.

## Safety and local files

- Never delete or format source media, overwrite an existing ingest destination, or weaken source identity, verification, atomic publication or cancellation safeguards. The on-card receipt records an ingest, not proof that all current files are backed up.
- Keep release guards, stable tag policy and existing historical tags intact. Release publication requires explicit approval; simulated tests are not hardware sign-off.
- Never commit credentials, private keys, `.env*`, local settings, logs, caches or generated binaries. The root `cardbot` binary, `.tank/`, `.pi/`, `.agents/`, legacy local agent material and local drafts are ignored; do not force-add them.
- Work only in the agreed canonical checkout or assigned worktree. Do not edit or remove another checkout, including the old sandbox, without explicit approval. Avoid leaking local paths or private data in public changes.

## Project knowledge

Alpha reads the local Tank root navigation (`.tank/_index.md`) when available. Keep the technical backlog (`.tank/notebook/TODO.md`), relevant tickets and durable decisions current; use checked saves and honor editing modes. Draft tickets or historical notes are not authorization to implement them.

Tank is maintainer-local, not published documentation. Review and Sidecar receive scoped handoffs rather than changing real tickets independently. If the core is unavailable, report the follow-up instead of creating a second backlog.
