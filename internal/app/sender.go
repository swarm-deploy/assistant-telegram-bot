package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

const (
	telegramMessageLimit = 3900
	typingRefresh        = 4 * time.Second
)

// messageSender owns Telegram-specific answer presentation and delivery.
type telegramMessageTransport interface {
	SendMessage(ctx context.Context, chatID, threadID, replyToMessageID int64, text string, parseMode telegram.ParseMode, markup *telegram.InlineKeyboardMarkup) (telegram.Message, error)
	SendTyping(ctx context.Context, chatID, threadID int64) error
}

type messageSender struct {
	telegram telegramMessageTransport
	logger   *slog.Logger
}

func newMessageSender(telegramClient telegramMessageTransport, logger *slog.Logger) *messageSender {
	return &messageSender{telegram: telegramClient, logger: logger}
}

// Send delivers a plain Telegram message.
func (s *messageSender) Send(
	ctx context.Context,
	key model.TopicKey,
	text string,
	markup *telegram.InlineKeyboardMarkup,
) {
	s.reply(ctx, key, text, markup, 0)
}

func (s *messageSender) reply(
	ctx context.Context,
	key model.TopicKey,
	text string,
	markup *telegram.InlineKeyboardMarkup,
	replyToMessageID int64,
) {
	if err := s.sendChunks(ctx, key, text, markup, replyToMessageID, false); err != nil {
		s.logger.ErrorContext(ctx, "failed to send Telegram message", slogx.Error(err))
	}
}

func (s *messageSender) sendMarkdown(
	ctx context.Context,
	key model.TopicKey,
	text string,
	markup *telegram.InlineKeyboardMarkup,
	replyToMessageID int64,
) error {
	return s.sendChunks(ctx, key, text, markup, replyToMessageID, true)
}

func (s *messageSender) sendChunks(
	ctx context.Context,
	key model.TopicKey,
	text string,
	markup *telegram.InlineKeyboardMarkup,
	replyToMessageID int64,
	markdown bool,
) error {
	chunks := splitText(text, telegramMessageLimit)
	for index, chunk := range chunks {
		parseMode := telegram.ParseMode("")
		if markdown {
			formatted, err := telegram.MarkdownToHTML(chunk)
			if err != nil {
				return fmt.Errorf("format assistant answer: %w", err)
			}
			chunk = formatted
			parseMode = telegram.ParseModeHTML
		}

		var chunkMarkup *telegram.InlineKeyboardMarkup
		if index == len(chunks)-1 {
			chunkMarkup = markup
		}
		chunkReplyToMessageID := int64(0)
		if index == 0 {
			chunkReplyToMessageID = replyToMessageID
		}
		if _, err := s.telegram.SendMessage(
			ctx,
			key.ChatID,
			key.ThreadID,
			chunkReplyToMessageID,
			chunk,
			parseMode,
			chunkMarkup,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *messageSender) startTyping(ctx context.Context, key model.TopicKey) func() {
	typingCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		send := func() {
			if err := s.telegram.SendTyping(typingCtx, key.ChatID, key.ThreadID); err != nil && typingCtx.Err() == nil {
				s.logger.DebugContext(typingCtx, "failed to refresh Telegram typing indicator", slogx.Error(err))
			}
		}
		send()
		ticker := time.NewTicker(typingRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-ticker.C:
				send()
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func splitText(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{" "}
	}
	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}
	runes := []rune(text)
	chunks := make([]string, 0, len(runes)/maxRunes+1)
	for len(runes) > maxRunes {
		cut := maxRunes
		for index := maxRunes; index > maxRunes/2; index-- {
			if runes[index-1] == '\n' || runes[index-1] == ' ' {
				cut = index
				break
			}
		}
		chunks = append(chunks, strings.TrimSpace(string(runes[:cut])))
		runes = runes[cut:]
	}
	if tail := strings.TrimSpace(string(runes)); tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}
