# Installation

The bot is deployed as a regular stack managed by swarm-deploy. Do not run `docker stack deploy` manually: keep the stack and its configuration in the Git repository watched by swarm-deploy, then let reconciliation apply the desired state.

## Prerequisites

- A Docker Swarm cluster managed by swarm-deploy.
- The swarm-deploy Assistant enabled and reachable from an internal overlay network.
- A Git repository already watched by swarm-deploy.
- A Telegram supergroup with Topics enabled.

## 1. Create the Telegram bot

1. Create a bot with [@BotFather](https://t.me/BotFather).
2. Disable privacy mode with `/setprivacy`. Connected topics and configured replies to other bots accept ordinary messages, so mentions alone are not sufficient.
3. Add the bot to the target supergroup.
4. Keep the token outside Git; it will be exposed to the service through a Docker Secret.

## 2. Add the bot to the GitOps repository

Copy [`deploy/stack.yaml`](../deploy/stack.yaml) and [`config.example.yaml`](../config.example.yaml) into the repository watched by swarm-deploy. A matching layout is:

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

## 3. Configure the bot

Start from [`config.example.yaml`](../config.example.yaml):

```yaml
telegram:
  tokenPath: /run/secrets/telegram-bot-token
  # Optional; the secret contains socks5://[username:password@]host:port.
  # socks5ProxyPath: /run/secrets/telegram-socks5-proxy
  allowedChatIds: [-1001234567890]
  # Optional. Usernames may be written with or without @ and are matched case-insensitively.
  replyToBotUsernames:
    - swarm_deploy_notifications_bot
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

# Tracing is disabled when this section is omitted.
# tracing:
#   transport: grpc
#   exporter:
#     endpoint: $OTEL_EXPORTER_OTLP_ENDPOINT
```

`swarmDeploy.baseUrl` may include swarm-deploy's configured `web.basePath`. The YAML decoder rejects unknown fields to catch configuration mistakes at startup.

Tracing uses the same configuration shape as swarm-deploy. Add the `tracing` section to enable it; omit the section to disable it. `transport` accepts `http` or `grpc`. Exporter endpoints, header values, and sampler settings support environment-variable expressions such as `$OTEL_EXPORTER_OTLP_ENDPOINT` through `spec.Env`.

When `telegram.replyToBotUsernames` contains a bot username, a user's reply to that bot invokes the assistant without an explicit mention. Replies to bots not present in the list remain ignored outside connected topics.

The bot adds the replied message's text or media caption as an untrusted quote, followed by the user's question. Replies to the Assistant omit its own text because it is already in the chat history. If there is no quote, the bot sends the question as written.

The bot sends alert and deployment references separately in the Assistant API's `context` field. It reads `alert_id` from absolute HTTP(S) inline-button URLs ending in `/events` and `deployment_id` from those ending in `/deployments`. This includes buttons on the Assistant's own messages. The Assistant saves the references on that question so they appear as links on the corresponding message in the Web UI.

Message text, captions, button labels and callback data cannot supply references. The bot does not authenticate button hosts or visit button URLs. The Assistant validates the identifiers and applies its normal permissions and confirmation requirements. A button URL grants no access to the linked resource.

### Upgrade order for reply links

1. Deploy swarm-deploy with [Message Context support from #562](https://github.com/swarm-deploy/swarm-deploy/pull/562).
2. Update the Telegram bot.

An older swarm-deploy server may silently ignore `context` and still return HTTP 200. After updating, reply to a notification with an alert or deployment button and check that the corresponding link appears on the question in the Assistant's Web UI.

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

### SOCKS5

To route Telegram Bot API requests through SOCKS5, store the complete proxy URL in a Docker Secret and reference only its mounted path from YAML:

```yaml
telegram:
  socks5ProxyPath: /run/secrets/telegram-socks5-proxy
```

Only Telegram traffic uses this proxy. Requests to swarm-deploy remain on the direct internal connection.

## 4. Prepare cluster-local state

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

The example runs one replica because SQLite is stored on a node-local volume. No ports are published.

## 5. Let swarm-deploy reconcile it

Commit and push the stack, configuration, network, and stack registration. swarm-deploy will pull the desired state and deploy the bot through its normal reconciliation pipeline. Follow the deployment and sync status in the swarm-deploy UI.

## 6. Connect a topic

Choose the bot's `/connect` command in the topic that should host the assistant. Telegram sends it as `/connect@<bot_username>`. In any other topic, mention the bot by username when a response is needed.

If the group ID is unknown, send `/connect@<bot_username>` once and inspect the service log entry `rejected /connect from a Telegram chat outside the allowlist`. Add the logged `telegram.chat.id` to `telegram.allowedChatIds`, then commit and push the configuration update.
