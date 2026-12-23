package swarmdeploy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	assistantChatPath  = "/api/v1/assistant/chat"
	assistantChatsPath = "/api/v1/assistant/chats"
	waitTimeoutMS      = 30_000
	retryDelay         = time.Second
	maxErrorBodyBytes  = 64 * 1024
	maxChatsBodyBytes  = 4 * 1024 * 1024
	tracerName         = "github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
)

// Client calls the swarm-deploy Assistant API.
type Client struct {
	chatEndpoint  string
	chatsEndpoint string
	http          *http.Client
	maxWait       time.Duration
	auth          Authentication
	tracer        trace.Tracer
}

// Authentication configures one supported swarm-deploy authentication strategy.
type Authentication struct {
	BasicUsername        string
	BasicPassword        string
	AuthProxyLoginHeader string
}

// Input starts or continues one assistant conversation.
type Input struct {
	// OnProgress optionally receives accepted request IDs while polling continues.
	OnProgress     func(Response)
	ConversationID string
	Message        string
	Title          string
	Context        []MessageContext
	ReadOnly       bool
	Login          string
}

// MessageContext is one deployment or alert reference attached to a user message.
type MessageContext struct {
	params contextParams
}

type contextParams interface {
	contextType() string
}

type deploymentContextParams struct {
	DeploymentID string `json:"deployment_id"`
}

func (deploymentContextParams) contextType() string { return "deployment" }

type alertContextParams struct {
	AlertID string `json:"alert_id"`
}

func (alertContextParams) contextType() string { return "alert" }

// DeploymentContext attaches a deployment by ID.
func DeploymentContext(id string) MessageContext {
	return MessageContext{params: deploymentContextParams{DeploymentID: id}}
}

// AlertContext attaches an alert by ID.
func AlertContext(id string) MessageContext {
	return MessageContext{params: alertContextParams{AlertID: id}}
}

func (ref MessageContext) MarshalJSON() ([]byte, error) {
	if ref.params == nil {
		return nil, errors.New("missing message context parameters")
	}
	return json.Marshal(struct {
		Type   string        `json:"type"`
		Params contextParams `json:"params"`
	}{Type: ref.params.contextType(), Params: ref.params})
}

// Response is a progress update or terminal assistant result.
type Response struct {
	// Cancellable is true while the server accepts stop requests.
	Cancellable    bool         `json:"cancellable"`
	Status         string       `json:"status"`
	RequestID      string       `json:"request_id"`
	ConversationID string       `json:"conversation_id"`
	Answer         string       `json:"answer"`
	ErrorMessage   string       `json:"error_message"`
	PollAfterMS    int          `json:"poll_after_ms"`
	Activity       []string     `json:"activity"`
	Selection      *Selection   `json:"selection"`
	Navigation     []Navigation `json:"navigation"`
	Artifacts      []Artifact   `json:"artifacts"`
}

// ChatSummary describes one persisted assistant chat available for resuming.
type ChatSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
	ReadOnly  bool      `json:"read_only"`
}

type chatsResponse struct {
	Chats []ChatSummary `json:"chats"`
}

// Selection contains structured assistant reply options.
type Selection struct {
	Options []SelectionOption `json:"options"`
}

// SelectionOption is one value that may be sent as the next message.
type SelectionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Value       string `json:"value"`
}

// Navigation is a localized link to the swarm-deploy UI.
type Navigation struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// Artifact is a durable output produced by an assistant operation.
type Artifact struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

type chatRequest struct {
	ConversationID string           `json:"conversation_id,omitempty"`
	RequestID      string           `json:"request_id"`
	Message        string           `json:"message,omitempty"`
	Title          string           `json:"title,omitempty"`
	Context        []MessageContext `json:"context,omitempty"`
	ReadOnly       bool             `json:"read_only"`
	WaitTimeoutMS  int              `json:"wait_timeout_ms"`
}

// NewClient constructs an Assistant API client.
func NewClient(baseURL string, httpClient *http.Client, maxWait time.Duration, auth Authentication) *Client {
	baseURL = strings.TrimRight(baseURL, "/")
	return &Client{
		chatEndpoint:  baseURL + assistantChatPath,
		chatsEndpoint: baseURL + assistantChatsPath,
		http:          httpClient,
		maxWait:       maxWait,
		auth:          auth,
		tracer:        otel.Tracer(tracerName),
	}
}

// ListChats returns persisted chats ordered by latest activity.
func (c *Client) ListChats(ctx context.Context, login string) ([]ChatSummary, error) {
	ctx, span := c.tracer.Start(ctx, "Assistant.ListChats")
	defer span.End()
	if err := c.requireLogin(login); err != nil {
		return nil, record(span, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.chatsEndpoint, nil)
	if err != nil {
		return nil, record(span, fmt.Errorf("create assistant chats request: %w", err))
	}
	c.authenticate(req, login)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, record(span, fmt.Errorf("list assistant chats: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		contents, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil, record(span, &HTTPError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(contents))})
	}
	var response chatsResponse
	if err = json.NewDecoder(io.LimitReader(resp.Body, maxChatsBodyBytes)).Decode(&response); err != nil {
		return nil, record(span, fmt.Errorf("decode assistant chats response: %w", err))
	}
	return response.Chats, nil
}

// Chat sends a message and polls until swarm-deploy returns a terminal response.
func (c *Client) Chat(ctx context.Context, input Input) (Response, error) {
	ctx, span := c.tracer.Start(ctx, "Assistant.Chat", trace.WithAttributes(
		attribute.Bool("assistant.read_only", input.ReadOnly),
	))
	defer span.End()
	if input.ConversationID != "" {
		span.SetAttributes(attribute.String("gen_ai.conversation.id", input.ConversationID))
	}
	if err := c.requireLogin(input.Login); err != nil {
		return Response{}, record(span, err)
	}

	ctx, cancel := context.WithTimeout(ctx, c.maxWait)
	defer cancel()
	requestID, err := randomID()
	if err != nil {
		return Response{}, record(span, fmt.Errorf("create request ID: %w", err))
	}
	payload := chatRequest{
		ConversationID: input.ConversationID,
		RequestID:      requestID,
		Message:        input.Message,
		Title:          input.Title,
		Context:        slices.Clone(input.Context),
		ReadOnly:       input.ReadOnly,
		WaitTimeoutMS:  waitTimeoutMS,
	}

	if input.OnProgress != nil {
		// Obtain the server-assigned conversation ID before the first long poll.
		payload.WaitTimeoutMS = 1
	}
	for {
		response, requestErr := c.send(ctx, payload, input.Login)
		if requestErr != nil {
			if !retryable(requestErr) {
				return Response{}, record(span, requestErr)
			}
			if err = wait(ctx, retryDelay); err != nil {
				return Response{}, record(span, fmt.Errorf("wait for assistant response: %w", err))
			}
			continue
		}
		if response.ConversationID != "" {
			payload.ConversationID = response.ConversationID
			span.SetAttributes(attribute.String("gen_ai.conversation.id", response.ConversationID))
		}
		if response.RequestID != "" {
			payload.RequestID = response.RequestID
		}
		switch response.Status {
		case "in_progress":
			if input.OnProgress != nil {
				input.OnProgress(response)
			}
			payload.WaitTimeoutMS = waitTimeoutMS
			payload.Message = ""
			payload.Title = ""
			payload.Context = nil
			if err = wait(ctx, pollDelay(response.PollAfterMS)); err != nil {
				return Response{}, record(span, fmt.Errorf("wait to poll assistant response: %w", err))
			}
		case "completed", "failed", "rejected", "disabled", "cancelled":
			span.SetAttributes(attribute.String("assistant.status", response.Status))
			if response.Status != "completed" && response.Status != "cancelled" {
				span.SetStatus(codes.Error, response.Status)
			}
			return response, nil
		default:
			return Response{}, record(span, fmt.Errorf("unexpected assistant status %q", response.Status))
		}
	}
}

// ErrNotCancellable means the server has already begun committing the result.
var ErrNotCancellable = errors.New("assistant reply can no longer be stopped")

// Cancel requests a stop for one reply. The original poll delivers its final status.
func (c *Client) Cancel(ctx context.Context, conversationID, requestID, login string) error {
	if err := c.requireLogin(login); err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"request_id": requestID})
	if err != nil {
		return err
	}
	endpoint := c.chatsEndpoint + "/" + url.PathEscape(conversationID) + "/cancel"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.authenticate(req, login)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusConflict {
		return ErrNotCancellable
	}
	if resp.StatusCode != http.StatusNoContent {
		return &HTTPError{StatusCode: resp.StatusCode}
	}
	return nil
}

func (c *Client) send(ctx context.Context, payload chatRequest, login string) (Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return Response{}, fmt.Errorf("encode assistant request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.chatEndpoint, bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("create assistant request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	c.authenticate(req, login)
	resp, err := c.http.Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("call assistant API: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		contents, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		if resp.StatusCode == http.StatusBadRequest && len(payload.Context) > 0 && isContextRejection(contents) {
			return Response{}, ErrInvalidMessageContext
		}
		return Response{}, &HTTPError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(contents))}
	}
	var response Response
	if err = json.NewDecoder(io.LimitReader(resp.Body, maxErrorBodyBytes)).Decode(&response); err != nil {
		return Response{}, fmt.Errorf("decode assistant response: %w", err)
	}
	return response, nil
}

func (c *Client) requireLogin(login string) error {
	if c.auth.AuthProxyLoginHeader != "" && strings.TrimSpace(login) == "" {
		return errors.New("auth proxy login is required")
	}
	return nil
}

func (c *Client) authenticate(req *http.Request, login string) {
	if c.auth.BasicUsername != "" {
		req.SetBasicAuth(c.auth.BasicUsername, c.auth.BasicPassword)
	}
	if c.auth.AuthProxyLoginHeader != "" {
		req.Header.Set(c.auth.AuthProxyLoginHeader, login)
	}
}

// ErrInvalidMessageContext indicates that Assistant rejected a message attachment.
var ErrInvalidMessageContext = errors.New("assistant rejected a message context attachment")

func isContextRejection(body []byte) bool {
	var response struct {
		Code string `json:"error_code"`
	}
	if json.Unmarshal(body, &response) != nil {
		return false
	}
	switch response.Code {
	case "invalid_context", "too_many_contexts", "duplicate_context", "invalid_type", "invalid_deployment_id", "invalid_alert_id":
		return true
	default:
		return false
	}
}

// HTTPError describes a non-success response from swarm-deploy.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("assistant API returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("assistant API returned HTTP %d: %s", e.StatusCode, e.Body)
}

func retryable(err error) bool {
	if errors.Is(err, ErrInvalidMessageContext) {
		return false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= http.StatusInternalServerError
	}
	return true
}

func pollDelay(milliseconds int) time.Duration {
	if milliseconds <= 0 {
		return 250 * time.Millisecond
	}
	delay := time.Duration(milliseconds) * time.Millisecond
	if delay > 5*time.Second {
		return 5 * time.Second
	}
	return delay
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func randomID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func record(span trace.Span, err error) error {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	return err
}
