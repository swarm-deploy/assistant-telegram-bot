# Agent instructions

## Code conventions

- Access Telegram state through the interfaces in `internal/repository`. Keep conversation history in swarm-deploy.
- Build SQLite queries in `internal/repository/sqlite` with the existing `goqu` dialect. Use `.Prepared(true).ToSQL()` and pass the arguments separately to `database/sql`.
- Add schema changes as numbered `goose` migrations in `migrations/sqlite` with `Up` and `Down` sections. Leave released migrations unchanged.
- Use the configured `slog` logger with context and `slogx.Error(err)`. Pass the current context through repository and HTTP calls to preserve OpenTelemetry traces. Let `downward-otel` supply Swarm metadata.
- For formatting changes, extend `MarkdownToHTML` in `internal/telegram/markdown.go`. Use `goldmark` to parse Markdown and filter its output to Telegram’s supported HTML subset.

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
