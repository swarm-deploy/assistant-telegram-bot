# Telegram interface for the swarm-deploy Assistant

Bring the assistant already running in [swarm-deploy](https://github.com/swarm-deploy/swarm-deploy) into your team's Telegram topics.

This project is **not another AI assistant**. It does not run its own LLM, define a second set of tools, or maintain a separate assistant history. It is a new interaction interface for the existing swarm-deploy Assistant: Telegram messages go to the same assistant API, use the same tools and safety policies, and appear in the same conversation history.

The bot is useful when infrastructure discussions already happen in Telegram. A team can keep one dedicated assistant topic for ongoing work and mention the bot from another topic when a question comes up in context.

## What you get

- A dedicated assistant topic: run `/connect` once, then write normally without mentions.
- Contextual help elsewhere: mention the bot in any other topic of an allowed group.
- One assistant experience: the LLM, service catalog context, diagnostic tools, writable-tool policy, and chat history remain in swarm-deploy.
- Team-friendly conversations: messages are serialized within a topic but different topics can work concurrently.
- Native Telegram interactions: assistant selections use inline buttons; pull requests and other artifacts become URL buttons.
- A safe default: new chats can be created in read-only mode, with writable assistant tools disabled by swarm-deploy.

```mermaid
flowchart LR
    Telegram[Telegram topics] --> Bot[Telegram interface]
    Bot -->|Assistant API| Assistant[Existing swarm-deploy Assistant]
    Assistant --> Tools[Catalog, diagnostics and tools]
```

The bot runs as a separate Go service. It owns only the Telegram integration, topic-to-conversation mapping, and Telegram rendering. swarm-deploy remains responsible for the assistant itself.

## How topics behave

- `/connect` turns the current forum topic into a dedicated assistant topic.
- Every subsequent text message in a connected topic is sent to its active swarm-deploy conversation.
- In other topics of an allowed group, mentioning the bot starts or continues an independent mention-only conversation. Messages without a mention are ignored.
- A later `/connect` promotes a mention-only topic without losing its active conversation.
- `/new` starts a new conversation for the next message. Previous conversations remain available in swarm-deploy history.
- `/resume` shows up to 10 recent conversations and resumes the selected one in the current topic.
- `/disconnect` stops handling messages from the topic.
- After `assistant.chatTTL` of inactivity, the next message starts a new conversation while the topic remains connected.
- `assistant.readOnly` is applied when a conversation is created. Existing conversations keep their original mode.

The bot uses Telegram long polling and does not publish an inbound port.

## Deploy with swarm-deploy

### Prerequisites

- A Docker Swarm cluster managed by swarm-deploy.
- The swarm-deploy Assistant enabled and reachable from an internal overlay network.
- A Git repository already watched by swarm-deploy.
- A Telegram supergroup with Topics enabled.

### 1. Create the Telegram bot

1. Create a bot with [@BotFather](https://t.me/BotFather).
2. Disable privacy mode with `/setprivacy`. Connected topics accept ordinary messages, so mentions alone are not sufficient.
3. Add the bot to the target supergroup.
4. Keep the token outside Git; it will be exposed to the service through a Docker Secret.

### 2. Add the bot to the GitOps repository

Copy [`deploy/stack.yaml`](deploy/stack.yaml) and [`config.example.yaml`](config.example.yaml) into the repository watched by swarm-deploy. A matching layout is:

```text
assistant-telegram-bot/
├── config.yaml
└── deploy/
    └── stack.yaml
```

Adjust `config.yaml`, including `telegram.allowedChatIds` and `swarmDeploy.baseUrl`. Pin the image in `stack.yaml` to the tag or digest allowed by your image policy.

Register the Compose file in the repository's `stacks.yaml`:

```yaml
stacks:
  - name: assistant-telegram-bot
    composeFile: assistant-telegram-bot/deploy/stack.yaml
```

The bot and swarm-deploy communicate through the external `assistant-backplane` network. Manage it through the same GitOps repository by adding it to `networks.yaml`:

```yaml
networks:
  - name: assistant-backplane
    driver: overlay
    internal: true
```

Attach the swarm-deploy service to `assistant-backplane` as an external network in its own Compose definition. The bot also uses its stack-local `telegram-egress` network to reach `api.telegram.org` or the configured SOCKS5 proxy.

### 3. Prepare cluster-local state

Create the external secret and pin the bot's local SQLite volume to a labelled node:

```bash
printf '%s' "$TELEGRAM_BOT_TOKEN" | docker secret create telegram-bot-token -
docker node update --label-add assistant-telegram-bot.data=true <node>
```

If Telegram traffic must use SOCKS5, create the optional secret as well:

```bash
printf '%s' "$TELEGRAM_SOCKS5_PROXY_URL" | docker secret create telegram-socks5-proxy -
```

Then uncomment the secret in `stack.yaml` and set `telegram.socks5ProxyPath` in `config.yaml`.

### 4. Let swarm-deploy reconcile it

Commit and push the stack, configuration, network, and stack registration. swarm-deploy will pull the desired state and deploy the bot through its normal reconciliation pipeline. Follow the deployment and sync status in the swarm-deploy UI.

The example runs one replica because SQLite is stored on a node-local volume. No ports are published.

### 5. Connect a topic

Send `/connect` in the topic that should host the assistant. In any other topic, mention the bot by username when a response is needed.

If the group ID is unknown, send `/connect` once and inspect the service log entry `rejected /connect from a Telegram chat outside the allowlist`. Add the logged `telegram.chat.id` to `telegram.allowedChatIds`, then commit and push the configuration update.

## Configuration

Start from [`config.example.yaml`](config.example.yaml):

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

`swarmDeploy.baseUrl` may include swarm-deploy's configured `web.basePath`.

### Authentication

If swarm-deploy uses built-in HTTP Basic authentication, configure a service account without putting its password in YAML:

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

For every message, the bot sends a stable synthetic login based on the Telegram numeric user ID, for example `telegram:123456789`. Telegram usernames are not used as identities because they are optional and mutable. Inline-button actions are attributed to the user who clicked the button. Messages from an anonymous sender chat fall back to `telegram:chat:<chat-id>`.

The auth proxy header affects authentication and audit attribution. The assistant conversation itself stores only its creator; individual persisted turns do not currently contain author metadata.

Configure either `basicAuth` or `authProxy`, not both. Direct auth proxy header injection is safe only when the swarm-deploy listener is reachable exclusively by trusted services, such as through `assistant-backplane`.

The YAML decoder rejects unknown fields to catch configuration mistakes at startup.

### SOCKS5

To route Telegram Bot API requests through SOCKS5, store the complete proxy URL in a Docker Secret and reference only its mounted path from YAML:

```yaml
telegram:
  socks5ProxyPath: /run/secrets/telegram-socks5-proxy
```

Only Telegram traffic uses this proxy. Requests to swarm-deploy remain on the direct internal connection.

## Local development

Requirements: Go 1.27 or newer and a reachable swarm-deploy instance with the Assistant enabled.

```bash
cp config.example.yaml config.yaml
mkdir -p data
go run ./cmd/assistant-telegram-bot -config ./config.yaml
```

Run all checks with:

```bash
make check
```

## Persistence

SQLite stores only Telegram interface state:

- connected and mention-only topics;
- the active swarm-deploy `conversation_id` for each topic;
- short-lived inline-selection callback values.

Assistant conversations remain owned and persisted by swarm-deploy. The bot's persistence layer follows model/repository boundaries; runtime SQL is built with [goqu](https://github.com/doug-martin/goqu), and static schema DDL is embedded as a migration.

## Observability

Logs are emitted through `slog` with `slogx` middleware. JSON and text formats are supported. Active OpenTelemetry trace and span IDs are added to log records.

When tracing is enabled, the service exports OTLP traces over gRPC. Spans cover:

- Telegram Bot API calls;
- topic message and callback processing;
- swarm-deploy Assistant API calls and polling;
- SQLite repository operations.

Trace context is propagated to swarm-deploy through the HTTP client.

## Security notes

- Only groups listed in `telegram.allowedChatIds` can connect topics or use mentions.
- Bot and swarm-deploy should communicate over a dedicated internal overlay network.
- Bot credentials and the optional swarm-deploy password are read from files intended for Docker Secrets.
- With auth proxy authentication, every request is attributed to `telegram:<numeric-user-id>`.
- `assistant.readOnly: true` disables writable assistant tools for newly created conversations.
- The swarm-deploy Assistant API shares its HTTP listener with the rest of the Web API. The dedicated network limits clients but does not provide endpoint-level authorization; treat the bot container as a trusted service.
