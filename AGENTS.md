# Documentation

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
- Leave implementation details in code and tests. Do not move them into `CONTRIBUTING.md`.
- Use only real, anonymized Telegram recordings for demo media. No mock screenshots or placeholder links.
- Check commands against handlers, settings against runtime defaults and examples, and links against their targets.
