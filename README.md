# swarm-deploy Assistant Telegram Bot

Telegram forum-topic adapter for the [swarm-deploy](https://github.com/swarm-deploy/swarm-deploy) assistant.
The bot runs as a separate Go service. It owns Telegram integration and topic-to-chat mapping, while swarm-deploy remains responsible for the LLM, assistant tools, safety restrictions and persistent chat history.

```mermaid
flowchart LR
    Telegram[Telegram Bot API] --> Bot[Assistant Telegram Bot]
    Bot -->|dedicated overlay network| Assistant[swarm-deploy Assistant API]
    Assistant --> LLM[LLM and tools]
```

## Behavior

- `/connect` connects the current Telegram forum topic.
- Every subsequent text message in that topic is sent to the same swarm-deploy assistant chat without mentions or replies.
- In other topics of an allowed group, mentioning the bot starts or continues an independent mention-only assistant chat. Replies to the bot continue that chat without another mention; unrelated messages remain ignored.
- When a handled message replies to another Telegram message, the replied text or media caption is passed to the assistant as quoted context. This allows users to reply to alert notifications and ask the bot about that specific alert.
- A later `/connect` promotes a mention-only topic while preserving its active assistant chat.
- `/new` starts a new assistant chat for the next message. Previous chats remain in the common swarm-deploy history.
- `/resume` shows up to 10 recent previous chats and resumes the selected chat in the current topic.
- `/disconnect` stops handling messages from the topic.
- Assistant chats expire after `assistant.chatTTL` of inactivity. The next message starts a new chat while the topic remains connected.
- Messages are processed sequentially within a topic and concurrently across different topics.
- Assistant selections are rendered as inline buttons. Pull requests and other artifacts are rendered as URL buttons.
- `assistant.readOnly` is applied when the bot creates a chat. The mode of an existing chat is immutable, so changing the setting affects new chats only.

The bot uses Telegram long polling and does not expose an inbound port.

## Telegram setup

1. Create a bot with [@BotFather](https://t.me/BotFather).
2. Disable privacy mode with `/setprivacy`. This is required because connected topics do not use mentions.
3. Add the bot to a supergroup with Topics enabled.
4. Put the bot token into a file or Docker Secret. Do not store it in YAML.
5. Add the group's numeric ID to `telegram.allowedChatIds`.
6. Start the service and send `/connect` inside the topic that should always host the assistant. In other topics, mention the bot by username when a response is needed.

If the group ID is unknown, send `/connect` once and inspect the service log entry `rejected /connect from a Telegram chat outside the allowlist`. Add the logged `telegram.chat.id` to the configuration and restart the service.

## Configuration

Copy [`config.example.yaml`](config.example.yaml) to `config.yaml` and adjust it:

```yaml
telegram:
  tokenPath: /run/secrets/telegram-bot-token
  # Optional; the secret contains socks5://[username:password@]host:port.
  # socks5ProxyPath: /run/secrets/telegram-socks5-proxy
  allowedChatIds: [-1001234567890]
  pollTimeout: 30s

swarmDeploy:
  baseUrl: http://swarm-deploy:8080
  requestTimeout: 35s

assistant:
  readOnly: true
  maxWait: 5m
  chatTTL: 1h

storage:
  path: /var/lib/assistant-telegram-bot/bot.db

log:
  level: info
  format: json

tracing:
  enabled: false
  serviceName: assistant-telegram-bot
  endpoint: otel-collector:4317
  insecure: true
```

`swarmDeploy.baseUrl` may include swarm-deploy's configured `web.basePath`. If swarm-deploy uses built-in HTTP Basic authentication, configure the service account without putting its password in YAML:

```yaml
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
  basicAuth:
    username: telegram-bot
    passwordPath: /run/secrets/swarm-deploy-password
```

If swarm-deploy uses trusted auth proxy authentication, configure its login header instead:

```yaml
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
  authProxy:
    loginHeader: X-Forwarded-User
```

For every message, the bot sends a stable synthetic login based on Telegram's numeric user ID, for example `telegram:123456789`. Telegram usernames are not used as identities because they are optional and mutable. Inline-button actions are attributed to the user who clicked the button. Messages from an anonymous sender chat fall back to `telegram:chat:<chat-id>`.

The auth proxy header affects authentication and audit attribution. The assistant chat itself stores only the creator of the chat; individual persisted turns do not currently contain author metadata.

Configure either `basicAuth` or `authProxy`, not both. Direct auth proxy header injection is safe only when the swarm-deploy listener is reachable exclusively by trusted services, such as through the dedicated internal overlay network described below.

The YAML decoder rejects unknown fields to catch configuration typos at startup.

To route Telegram Bot API requests through SOCKS5, store the complete proxy URL in a secret file and reference only its path from YAML:

```bash
printf '%s' 'socks5://username:password@proxy.example:1080' > telegram-socks5-proxy
```

```yaml
telegram:
  socks5ProxyPath: /run/secrets/telegram-socks5-proxy
```

Only Telegram traffic uses this proxy. Requests to swarm-deploy remain on their direct internal connection.

## Run locally

Requirements: Go 1.27 or newer and a reachable swarm-deploy instance with the assistant enabled.

```bash
cp config.example.yaml config.yaml
mkdir -p data
go run ./cmd/assistant-telegram-bot -config ./config.yaml
```

Run checks with:

```bash
make check
```

## Docker

```bash
docker build -t assistant-telegram-bot:local .
docker run --rm \
  -v "$PWD/config.yaml:/etc/assistant-telegram-bot/config.yaml:ro" \
  -v "$PWD/telegram-token:/run/secrets/telegram-bot-token:ro" \
  -v "$PWD/data:/var/lib/assistant-telegram-bot" \
  assistant-telegram-bot:local
```

When SOCKS5 is configured, also mount `telegram-socks5-proxy` read-only at the path specified by `telegram.socks5ProxyPath`.

## Docker Swarm

Create a dedicated internal overlay network shared only by swarm-deploy and the bot:

```bash
docker network create --driver overlay --internal assistant-backplane
printf '%s' "$TELEGRAM_BOT_TOKEN" | docker secret create telegram-bot-token -
# Optional:
printf '%s' "$TELEGRAM_SOCKS5_PROXY_URL" | docker secret create telegram-socks5-proxy -
docker node update --label-add assistant-telegram-bot.data=true <node>
```

When using the optional proxy, attach `telegram-socks5-proxy` to the service in the stack file and set `telegram.socks5ProxyPath` to `/run/secrets/telegram-socks5-proxy`.

Attach the swarm-deploy service to `assistant-backplane`. The bot must also have a regular egress network so it can reach either `api.telegram.org` directly or the configured SOCKS5 proxy; the example stack already defines one.

Then create `config.yaml` next to the deployment command and deploy:

```bash
docker stack deploy -c deploy/stack.yaml assistant-telegram-bot
```

No ports are published. The example runs one replica because SQLite is stored on a node-local volume.

## Persistence

SQLite stores:

- connected and mention-only Telegram topics;
- the active swarm-deploy `conversation_id` for each topic;
- short-lived inline-selection callback values.

The persistence layer follows model/repository boundaries. Runtime SQL is built with [goqu](https://github.com/doug-martin/goqu); static schema DDL is embedded as a migration.

## Observability

Logs are emitted through `slog` with `slogx` middleware. JSON and text formats are supported. Active OpenTelemetry trace and span IDs are added to log records.

When tracing is enabled, the service exports OTLP traces over gRPC. Spans cover:

- Telegram Bot API calls;
- topic message and callback processing;
- swarm-deploy Assistant API calls and polling;
- SQLite repository operations.

Trace context is propagated to swarm-deploy through the HTTP client.

## Security notes

- Only groups listed in `telegram.allowedChatIds` can connect topics.
- Bot and swarm-deploy should communicate over a dedicated overlay network.
- The bot token and optional swarm-deploy password are read from files intended for Docker Secrets.
- The optional Telegram SOCKS5 URL, including credentials, is read from a file intended for Docker Secrets.
- With auth proxy authentication, each request is attributed to `telegram:<numeric-user-id>`.
- `assistant.readOnly: true` disables writable assistant tools for newly created chats.
- The current swarm-deploy Assistant API shares its HTTP listener with the rest of the Web API. The dedicated network limits clients but does not provide endpoint-level authorization; treat the bot container as a trusted service.
