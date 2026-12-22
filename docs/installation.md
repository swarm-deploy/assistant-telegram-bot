# Install the Telegram bot

You need a Docker Swarm cluster managed by swarm-deploy, a Git repository it watches and a running swarm-deploy Assistant.

## Telegram setup

1. Create a bot with [@BotFather](https://t.me/BotFather). Keep its token outside Git.
2. Disable privacy mode with `/setprivacy` so the bot can read ordinary messages in connected topics and replies to notifications.
3. Add the bot to a Telegram supergroup with topics enabled.

## Register the stack

Copy [config.example.yaml](../config.example.yaml) to `assistant-telegram-bot/config.yaml` and [deploy/stack.yaml](../deploy/stack.yaml) to `assistant-telegram-bot/deploy/stack.yaml` in your GitOps repository. Pin the image to a release tag or digest.

Add the stack to `stacks.yaml` and the shared network to `networks.yaml`.

```yaml
# stacks.yaml
stacks:
  - name: assistant-telegram-bot
    composeFile: assistant-telegram-bot/deploy/stack.yaml
```

```yaml
# networks.yaml
networks:
  - name: assistant-backplane
    driver: overlay
    internal: true
```

Attach the swarm-deploy service to `assistant-backplane` as an external network. The bot uses `telegram-egress` for outbound Telegram requests and needs no published ports.

## Configure the bot

Edit `config.yaml` before pushing the stack.

- Set `telegram.allowedChatIds` to the numeric IDs of the groups that may use the Assistant. The list must contain at least one ID.
- Set `swarmDeploy.baseUrl` to the internal swarm-deploy URL, including `web.basePath` if configured. Set `web.origin` in swarm-deploy for navigation buttons that open the Web UI.
- Keep `assistant.readOnly: true` from the example to disable write actions in new conversations. Existing conversations keep their original permissions. Use `/new` to apply the new mode in a connected topic.
- Adjust `assistant.chatTTL` if needed. The default is one hour. After that much inactivity, the next message starts a new conversation. The topic stays connected.

### Notification replies

Set `telegram.replyToBotUsernames` to the usernames of the bots whose notifications should trigger the Assistant when someone replies. Remove the example entry if you don’t use notifications.

To see alert and deployment links alongside questions in the Web UI, upgrade swarm-deploy to [v0.16.16](https://github.com/swarm-deploy/swarm-deploy/releases/tag/v0.16.16) or later before upgrading the bot.

### Authentication

If swarm-deploy requires authentication, choose one of the two options in [config.example.yaml](../config.example.yaml).

- **Basic auth** — set `swarmDeploy.basicAuth.username` and mount the service account password as a Docker Secret at `swarmDeploy.basicAuth.passwordPath`. Declare the secret at both the stack and service levels.
- **Auth proxy** — set `swarmDeploy.authProxy.loginHeader` to the header trusted by swarm-deploy. The bot sends `telegram:<user-id>` for the person who sent the message or clicked a button and `telegram:chat:<chat-id>` for anonymous senders.

Only use the auth proxy header when trusted services control access to the listener. The Assistant shares the Web API listener. The internal network alone does not restrict access to individual endpoints.

### Optional settings

- **SOCKS5** — store the full proxy URL in the `telegram-socks5-proxy` secret. Uncomment both secret entries in the stack and `telegram.socks5ProxyPath` in the config. Only Telegram traffic uses the proxy.
- **Tracing** — enable the example `tracing` section and set the OTLP endpoint and transport (`http` or `grpc`). Omit the section to disable tracing.

## Deploy and verify

On a manager, create the token secret and label one node for the bot’s local volume. The volume stores topic bindings. Keep the stack at one replica and set `NODE` to the node name.

```sh
printf '%s' "${TELEGRAM_BOT_TOKEN:?Set the bot token}" | docker secret create telegram-bot-token -
docker node update --label-add assistant-telegram-bot.data=true "${NODE:?Set NODE to the node name}"
```

Commit and push the changes. Once swarm-deploy shows the bot running, choose `/connect` from its menu in a dedicated topic. Ask a question without a mention and check that the bot replies in that topic.

**Missing group ID?** Send `/connect@your_bot` from the unlisted group. Find `telegram.chat.id` in the bot’s `rejected /connect` log entry, add it to `telegram.allowedChatIds` and push the update. Then [connect the topic](../README.md#commands) again.
