// Package commands handles Telegram commands supported by the application.
package commands

import "strings"

// Command is a parsed Telegram command and its optional bot target.
type Command struct {
	Name   string
	Target string
}

// Parse classifies slash-prefixed text as a Telegram command.
func Parse(text string) (Command, bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return Command{}, false
	}
	word := fields[0]
	if !strings.HasPrefix(word, "/") {
		return Command{}, false
	}
	word = strings.TrimPrefix(word, "/")
	word, target, _ := strings.Cut(word, "@")
	command := Command{Target: NormalizeUsername(target)}
	switch strings.ToLower(word) {
	case "stop", "connect", "new", "resume", "disconnect", "help", "start":
		command.Name = strings.ToLower(word)
	default:
		// Keep unknown slash commands classified as commands so they are not
		// forwarded to the assistant as prompts.
	}
	return command, true
}

// NormalizeUsername returns a Telegram bot username without its optional @ prefix.
func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(username), "@"))
}
