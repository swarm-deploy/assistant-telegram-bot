package commands

import (
	"context"
	"errors"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
)

type newChatCommand struct {
	baseComponent
	topics repository.Topic
}

func (newChatCommand) names() []string {
	return []string{"new"}
}

func (c newChatCommand) handle(ctx context.Context, request request) {
	if err := c.topics.ResetConversation(ctx, request.key); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.sender.Send(
				ctx,
				request.key,
				"Connect this topic first with "+addressed(request.bot, "connect")+".",
				nil,
			)
			return
		}
		c.sendError(ctx, request.key, "Failed to start a new assistant chat.", err)
		return
	}
	c.sender.Send(ctx, request.key, "The next message will start a new assistant chat.", nil)
}
