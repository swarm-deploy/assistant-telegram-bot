# Contributing

Use Go 1.27 or later. Before submitting changes, run `make check` for race detection and `go vet`.

## Run locally

Use a separate [test bot and group](docs/installation.md#telegram-setup) and a reachable swarm-deploy instance with the Assistant enabled.

```sh
cp config.example.yaml config.yaml
mkdir -p data
```

Edit `config.yaml` before starting the bot.

- Point `telegram.tokenPath` at a local token file outside the repository.
- Set `telegram.allowedChatIds` to the test group ID and remove or replace the example notification bot.
- Set `swarmDeploy.baseUrl` to your instance and [configure authentication](docs/installation.md#authentication) if needed.
- Set `storage.path` to `./data/bot.db` so the bot can write to the local directory.

```sh
go run ./cmd/assistant-telegram-bot -config ./config.yaml
```

Send `/help@your_bot` in a test topic. The bot should reply with its commands. Mention it with a question to check the connection to swarm-deploy.
