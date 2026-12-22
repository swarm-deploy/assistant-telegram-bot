# Agent instructions

## Scope and approval

- Identify the root cause and fix it in the component that owns the behavior.
- Keep changes focused on the request. Reuse existing components and contracts.
- If requirements conflict or the expected behavior is unclear, explain the options and trade-offs. Recommend one and ask the maintainer before continuing the affected work.
- Get explicit approval before changing architectural boundaries, moving responsibilities or changing contracts between systems. Approval of a task alone does not cover architectural changes.
- Local refactoring that preserves behavior, responsibilities and contracts needs no separate approval.

## Ownership

The bot connects Telegram topics to the swarm-deploy Assistant. Keep domain validation, tool policies and conversation history in swarm-deploy.

| Package | Responsibility |
| --- | --- |
| `internal/app` | Coordinate updates, topic state and Assistant requests. |
| `internal/app/commands` | Handle Telegram commands and their callbacks. |
| `internal/telegram` | Call the Telegram Bot API and render replies. |
| `internal/swarmdeploy` | Handle the Assistant API contract, authentication and polling. |
| `internal/repository` | Define persistence interfaces for topic bindings and callback selections. |
| `internal/config` | Load YAML, apply defaults and validate settings. |

For example, extract alert and deployment references from Telegram buttons in the bot. Let swarm-deploy validate object IDs and enforce limits on message context.

## Go

- Give each component one cohesive responsibility. Avoid pass-through wrappers and interfaces added solely for mocks or hypothetical extensions.
- Inject service dependencies through constructors. Treat them as required unless explicitly optional. Do not mask missing dependencies with nil guards or fallback implementations.
- Document interface methods and exported struct fields.
- For formatting changes, extend `MarkdownToHTML` in `internal/telegram/markdown.go`. Use `goldmark` to parse Markdown and filter its output to Telegram’s supported HTML subset.

### Persistence

- Keep models in `internal/model`. Access Telegram state through repository methods.
- Build SQLite queries in `internal/repository/sqlite` with the existing `goqu` dialect. Use `.Prepared(true).ToSQL()` and pass the arguments separately to `database/sql`.
- Add schema changes as numbered `goose` migrations in `migrations/sqlite` with `Up` and `Down` sections. Leave released migrations unchanged.

### Logging and tracing

- Use the configured `slog` logger with context, structured attributes and `slogx.Error(err)`.
- Keep secrets, credentials and message bodies out of logs and traces.
- Propagate context through repository and HTTP calls to preserve OpenTelemetry traces. Let `downward-otel` supply Swarm metadata.

### Tests

- Use table-driven tests for variations of the same behavior. Reuse existing test helpers.
- Run `make check` after Go changes. Report any failed or skipped checks and why.

## Configuration and deployment

- Read secrets from mounted files. Put only file paths in YAML.
- When changing settings, defaults, validation or accepted YAML, update the affected configuration tests, `config.example.yaml`, `deploy/stack.yaml` and `docs/installation.md` together.
- Check the example image against `.github/workflows/release.yaml` and a successful release build. Docker Hub tags omit the leading `v`.

## Documentation

Write in English. Update docs only when the reader needs to do something differently or the current instructions are wrong.

| Reader needs to… | Edit |
| --- | --- |
| Understand or use the bot | `README.md` — navigation, one Telegram example and a command table. Keep it under 40 lines. |
| Install, configure, upgrade or troubleshoot | `docs/installation.md` — operator steps and consequences. |
| Copy configuration or stack settings | `config.example.yaml` or `deploy/stack.yaml`. Link to these examples from the guide. |
| Build, run locally or test | `CONTRIBUTING.md` — reproducible steps. |
| Follow repository rules as an agent | `AGENTS.md`. |

- Give each instruction one home. Edit an existing paragraph or row before adding a section.
- Keep PR numbers, commit hashes, test reports and change history out of guides. Link a published release only for a minimum version or upgrade step.
- Record reusable coding conventions here. Keep implementation details in code and tests, out of user and contributor guides.
- Use only real, anonymized Telegram recordings for demo media. No mock screenshots or placeholder links.
- Check commands against handlers, settings against runtime defaults and examples, and links against their targets.

## Commits and pull requests

- Use Conventional Commits for commit messages and PR titles. Write a lowercase type, optional scope and a short English imperative description, e.g. `fix: preserve the active chat on reconnect`.
- Describe the observable effect on Telegram users and operators in the PR body. If there is none, say so. Recheck the description against the final diff after review changes.

## Release notes

- Write in English. Compare the previous release tag with the intended release commit or tag. Verify merged PR references against the diff.
- Start with a brief summary. Group user-visible changes under Features, Improvements, Bug fixes and Breaking changes as applicable. Omit empty sections and routine internal changes.
- Use Upgrade notes for required actions, changed defaults, minimum swarm-deploy versions and upgrade order. Verify compatibility against published releases.
- End with a Full changelog link to the tag comparison.
