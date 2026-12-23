package commands

import (
	"context"
	"strings"
)

type helpCommand struct {
	sender sender
}

func (helpCommand) names() []string {
	return []string{"help", "start"}
}

func (c helpCommand) handle(ctx context.Context, request request) {
	c.sender.Send(ctx, request.key, strings.Join([]string{
		addressed(request.bot, "connect") + " — handle every message in this topic",
		"/stop — stop generating your current reply",
		"/new — start a new assistant chat",
		"/resume — resume a previous assistant chat",
		"/disconnect — disconnect this topic",
		"/help — show available commands",
	}, "\n"), nil)
}
