package commands

import (
	"context"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
)

type connectCommand struct {
	baseComponent
	topics repository.Topic
}

func (connectCommand) names() []string {
	return []string{"connect"}
}

func (c connectCommand) handle(ctx context.Context, request request) {
	if _, err := c.topics.Connect(ctx, request.key); err != nil {
		c.sendError(ctx, request.key, "Failed to connect this topic.", err)
		return
	}
	c.sender.Send(ctx, request.key, "This topic is connected to the swarm-deploy assistant.", nil)
}
