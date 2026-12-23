# swarm-deploy Assistant for Telegram

Ask the [swarm-deploy Assistant](https://github.com/swarm-deploy/swarm-deploy) about deployments and alerts from a Telegram group. Each topic has its own conversation, saved in swarm-deploy.

[Install the bot](docs/installation.md) · [Configure notification replies](docs/installation.md#notification-replies) · [Commands](#commands) · [Contributing](CONTRIBUTING.md)

## Example of a deployment investigation

> **Deployment notification** — Deployment of `checkout` failed.<br>
> **You** (reply) — Why did it fail? Which image was running before?<br>
> **Assistant** — The worker couldn’t pull `checkout:1.8.2`. The previous deployment used `checkout:1.8.1`.

Reply directly to a configured notification bot. The Assistant sees the original message, so you can skip the mention and the deployment ID. If the notification has a deployment button, a link to that deployment appears in the swarm-deploy chat.

## Commands

In any allowed group, mention the bot in a topic or reply to its answer. For a dedicated Assistant topic, choose `/connect` from the bot’s menu.

| Command | What it does |
| --- | --- |
| `/connect@your_bot` | Send every text message in this topic to the Assistant. |
| `/stop` | Stop your current reply in this topic. Confirmed operations already in progress continue. |
| `/new` | Start a fresh conversation with your next message. |
| `/resume` | Pick a recent conversation to continue here. |
| `/disconnect` | Stop forwarding every message. Mentions still work. |
| `/help` | Show the available commands. |

Outside a connected topic, address commands to your bot, for example `/help@your_bot`.
