package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxResponseBytes = 4 * 1024 * 1024
	tracerName       = "github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

// Client implements the Telegram Bot API methods needed by the service.
type Client struct {
	endpoint string
	token    string
	http     *http.Client
	tracer   trace.Tracer
}

// Update is one Telegram update returned by long polling.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

// Message is a Telegram message relevant to the bot.
type Message struct {
	MessageID       int64                 `json:"message_id"`
	MessageThreadID int64                 `json:"message_thread_id,omitempty"`
	From            *User                 `json:"from,omitempty"`
	SenderChat      *Chat                 `json:"sender_chat,omitempty"`
	Chat            Chat                  `json:"chat"`
	Text            string                `json:"text,omitempty"`
	Caption         string                `json:"caption,omitempty"`
	Entities        []MessageEntity       `json:"entities,omitempty"`
	ReplyToMessage  *Message              `json:"reply_to_message,omitempty"`
	ReplyMarkup     *InlineKeyboardMarkup `json:"reply_markup,omitempty"`
}

// MessageEntity describes a special text range using Telegram's UTF-16 offsets.
type MessageEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	User   *User  `json:"user,omitempty"`
}

// User identifies a Telegram user.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username,omitempty"`
}

// Chat identifies the Telegram group containing a forum topic.
type Chat struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"`
	IsForum bool   `json:"is_forum,omitempty"`
}

// CallbackQuery represents an inline button click.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

// InlineKeyboardMarkup contains buttons attached to a message.
type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

// InlineKeyboardButton is a URL or callback button.
type InlineKeyboardButton struct {
	Text         string `json:"text"`
	URL          string `json:"url,omitempty"`
	CallbackData string `json:"callback_data,omitempty"`
}

// ReplyParameters describes the Telegram message being replied to.
type ReplyParameters struct {
	MessageID                int64 `json:"message_id"`
	AllowSendingWithoutReply bool  `json:"allow_sending_without_reply,omitempty"`
}

// ParseMode selects Telegram's server-side entity parser.
type ParseMode string

const (
	// ParseModeHTML enables the restricted HTML syntax supported by Telegram.
	ParseModeHTML ParseMode = "HTML"
)

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code,omitempty"`
	Description string          `json:"description,omitempty"`
}

// NewClient constructs a Telegram Bot API client. The token is never added to traces or logs.
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	return &Client{
		endpoint: strings.TrimRight(baseURL, "/") + "/bot" + token + "/",
		token:    token,
		http:     httpClient,
		tracer:   otel.Tracer(tracerName),
	}
}

// GetMe returns the authenticated bot identity.
func (c *Client) GetMe(ctx context.Context) (User, error) {
	var user User
	if err := c.call(ctx, "getMe", struct{}{}, &user); err != nil {
		return User{}, err
	}
	return user, nil
}

// GetUpdates waits for the next batch of message and callback updates.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSeconds int) ([]Update, error) {
	params := struct {
		Offset         int64    `json:"offset"`
		Timeout        int      `json:"timeout"`
		AllowedUpdates []string `json:"allowed_updates"`
	}{Offset: offset, Timeout: timeoutSeconds, AllowedUpdates: []string{"message", "callback_query"}}
	var updates []Update
	if err := c.call(ctx, "getUpdates", params, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage sends a message to a forum topic.
func (c *Client) SendMessage(
	ctx context.Context,
	chatID, threadID, replyToMessageID int64,
	text string,
	parseMode ParseMode,
	markup *InlineKeyboardMarkup,
) (Message, error) {
	params := struct {
		ChatID          int64                 `json:"chat_id"`
		ThreadID        int64                 `json:"message_thread_id,omitempty"`
		Text            string                `json:"text"`
		ParseMode       ParseMode             `json:"parse_mode,omitempty"`
		ReplyParameters *ReplyParameters      `json:"reply_parameters,omitempty"`
		ReplyMarkup     *InlineKeyboardMarkup `json:"reply_markup,omitempty"`
	}{ChatID: chatID, ThreadID: threadID, Text: text, ParseMode: parseMode, ReplyMarkup: markup}
	if replyToMessageID != 0 {
		params.ReplyParameters = &ReplyParameters{
			MessageID:                replyToMessageID,
			AllowSendingWithoutReply: true,
		}
	}
	var message Message
	if err := c.call(ctx, "sendMessage", params, &message); err != nil {
		return Message{}, err
	}
	return message, nil
}

// SendTyping refreshes Telegram's typing indicator for a topic.
func (c *Client) SendTyping(ctx context.Context, chatID, threadID int64) error {
	params := struct {
		ChatID   int64  `json:"chat_id"`
		ThreadID int64  `json:"message_thread_id,omitempty"`
		Action   string `json:"action"`
	}{ChatID: chatID, ThreadID: threadID, Action: "typing"}
	var result bool
	return c.call(ctx, "sendChatAction", params, &result)
}

// AnswerCallbackQuery acknowledges an inline button click.
func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string) error {
	params := struct {
		ID   string `json:"callback_query_id"`
		Text string `json:"text,omitempty"`
	}{ID: id, Text: text}
	var result bool
	return c.call(ctx, "answerCallbackQuery", params, &result)
}

func (c *Client) call(ctx context.Context, method string, params, result any) error {
	ctx, span := c.tracer.Start(ctx, "Telegram."+method, trace.WithAttributes(
		attribute.String("rpc.system", "telegram.bot_api"),
		attribute.String("rpc.method", method),
	))
	defer span.End()

	body, err := json.Marshal(params)
	if err != nil {
		return record(span, fmt.Errorf("encode Telegram %s request: %w", method, err))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+method, bytes.NewReader(body))
	if err != nil {
		return record(span, fmt.Errorf("create Telegram %s request: %w", method, err))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return record(span, fmt.Errorf("call telegram %s: %s", method, c.sanitize(err.Error())))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		contents, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		return record(span, fmt.Errorf("telegram %s returned HTTP %d: %s", method, resp.StatusCode, c.sanitize(strings.TrimSpace(string(contents)))))
	}
	var response apiResponse
	if err = json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&response); err != nil {
		return record(span, fmt.Errorf("decode Telegram %s response: %w", method, err))
	}
	if !response.OK {
		return record(span, fmt.Errorf("telegram %s failed (%d): %s", method, response.ErrorCode, c.sanitize(response.Description)))
	}
	if result == nil {
		return nil
	}
	if err = json.Unmarshal(response.Result, result); err != nil {
		return record(span, fmt.Errorf("decode Telegram %s result: %w", method, err))
	}
	return nil
}

func (c *Client) sanitize(value string) string {
	return strings.ReplaceAll(value, c.token, "***")
}

func record(span trace.Span, err error) error {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	return err
}
