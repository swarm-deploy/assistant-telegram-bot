# Telegram interface for the swarm-deploy Assistant

Bring the assistant already running in [swarm-deploy](https://github.com/swarm-deploy/swarm-deploy) into your team's Telegram topics.

This project is **not another AI assistant**. It does not run its own LLM, define a second set of tools, or maintain a separate assistant history. It is a new interaction interface for the existing swarm-deploy Assistant: Telegram messages go to the same assistant API, use the same tools and safety policies, and appear in the same conversation history.

The bot is useful when infrastructure discussions already happen in Telegram. A team can keep one dedicated assistant topic for ongoing work and mention the bot from another topic when a question comes up in context.

## What you get

- A dedicated assistant topic: choose the bot's `/connect` command once, then write normally without mentions.
- Contextual help elsewhere: mention the bot in any other topic of an allowed group.
- Notification follow-ups: reply to a configured bot's message without mentioning the assistant.
- One assistant experience: the LLM, service catalog context, diagnostic tools, writable-tool policy, and chat history remain in swarm-deploy.
- Team-friendly conversations: messages are serialized within a topic but different topics can work concurrently.
- Native Telegram interactions: assistant selections use callback buttons. Navigation and artifacts use URL buttons. Configure `web.origin` in swarm-deploy to enable public navigation links such as Cron run history. The bot skips relative links.
- A safe default: new chats can be created in read-only mode, with writable assistant tools disabled by swarm-deploy.

```mermaid
flowchart LR
    Telegram[Telegram topics] --> Bot[Telegram interface]
    Bot -->|Assistant API| Assistant[Existing swarm-deploy Assistant]
    Assistant --> Tools[Catalog, diagnostics and tools]
```

The bot runs as a separate Go service. It owns only the Telegram integration, topic-to-conversation mapping, and Telegram rendering. swarm-deploy remains responsible for the assistant itself.

## How topics behave

- `/connect@<bot_username>` turns the current forum topic into a dedicated assistant topic. Telegram adds the bot username when the command is selected from its menu.
- Commands addressed to another bot are ignored. Commands without a bot username are accepted only in an already connected assistant topic.
- Every subsequent text message in a connected topic is sent to its active swarm-deploy conversation.
- New assistant chats are titled using the first user request, excluding quoted messages and injected reply context.
- In other topics of an allowed group, mentioning the bot starts or continues an independent mention-only conversation. Replies to the bot continue that conversation without another mention. A reply to a bot listed in `telegram.replyToBotUsernames` also invokes the assistant without a mention; unrelated messages and replies to other bots remain ignored.
- When a handled message replies to an external Telegram message, the replied text or media caption is passed to the assistant as quoted context. Replies to this bot reuse the existing assistant conversation without duplicating the bot response in the prompt. This makes it possible to reply to an alert notification and ask about that specific alert while keeping normal follow-up messages concise.
- A later addressed `/connect` promotes a mention-only topic without losing its active conversation.
- `/new` starts a new conversation for the next message. Previous conversations remain available in swarm-deploy history.
- `/resume` shows up to 10 recent conversations and resumes the selected one in the current topic.
- `/disconnect` stops handling messages from the topic.
- After `assistant.chatTTL` of inactivity, the next message starts a new conversation while the topic remains connected.
- `assistant.readOnly` is applied when a conversation is created. Existing conversations keep their original mode.

The bot uses Telegram long polling and does not publish an inbound port.

## Getting started

Deploy the bot through the same GitOps workflow as the rest of your Docker Swarm services. The [installation guide](docs/installation.md) covers Telegram setup, stack and network registration in swarm-deploy, secrets, authentication, and optional SOCKS5 routing.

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

Assistant conversations remain owned and persisted by swarm-deploy. The bot's persistence layer follows model/repository boundaries; runtime SQL is built with [goqu](https://github.com/doug-martin/goqu), and the embedded SQLite schema is managed by [goose](https://github.com/pressly/goose) migrations from `migrations/sqlite`.

## Observability

Logs are emitted through `slog` with `slogx` middleware. JSON and text formats are supported. Active OpenTelemetry trace and span IDs are added to log records.

When a tracing exporter endpoint is configured, the service exports OTLP traces over HTTP or gRPC. The tracing configuration matches swarm-deploy and resolves exporter endpoints, header values, and sampler settings from environment-variable expressions. Spans cover:

- Telegram Bot API calls;
- topic message and callback processing;
- swarm-deploy Assistant API calls and polling;
- SQLite repository operations.

Trace context is propagated to swarm-deploy through the HTTP client.
When the bot runs in Docker Swarm, `downward-otel` adds stack, service, task, and node metadata to the OpenTelemetry resource.

## Security notes

- Only groups listed in `telegram.allowedChatIds` can connect topics or use mentions.
- Bot and swarm-deploy should communicate over a dedicated internal overlay network.
- Bot credentials and the optional swarm-deploy password are read from files intended for Docker Secrets.
- With auth proxy authentication, every request is attributed to `telegram:<numeric-user-id>`.
- `assistant.readOnly: true` disables writable assistant tools for newly created conversations.
- The swarm-deploy Assistant API shares its HTTP listener with the rest of the Web API. The dedicated network limits clients but does not provide endpoint-level authorization; treat the bot container as a trusted service.
