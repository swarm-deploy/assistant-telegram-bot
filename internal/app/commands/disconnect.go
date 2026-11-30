package commands

import (
	"context"
	"errors"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
)

type disconnectCommand struct {
	baseComponent
	topics repository.Topic
}

func (disconnectCommand) names() []string {
	return []string{"disconnect"}
}

func (c disconnectCommand) handle(ctx context.Context, request request) {
	if err := c.topics.Disconnect(ctx, request.key); err != nil && !errors.Is(err, repository.ErrNotFound) {
		c.sendError(ctx, request.key, "Failed to disconnect this topic.", err)
		return
	}
	c.sender.Send(ctx, request.key, "This topic is disconnected from the swarm-deploy assistant.", nil)
}
