package swarmdeploy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientChatPollsToCompletion(t *testing.T) {
	t.Parallel()
	requests := make(chan map[string]any, 5)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != assistantChatPath ||
			request.Header.Get("X-Forwarded-User") != "telegram:42" {
			t.Errorf("unexpected request: %s %s, auth proxy login %q",
				request.Method, request.URL.Path, request.Header.Get("X-Forwarded-User"))
		}
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		attempt := attempts.Add(1)
		if attempt <= 5 {
			requests <- payload
		}
		writer.Header().Set("Content-Type", "application/json")
		switch attempt {
		case 1, 4:
			writer.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			_, _ = writer.Write([]byte(`{"status":"in_progress","request_id":"request-1","conversation_id":"conversation-1","poll_after_ms":1}`))
		case 3:
			_, _ = writer.Write([]byte(`{"status":"in_progress","request_id":"request-2","conversation_id":"conversation-2","poll_after_ms":1}`))
		default:
			_, _ = writer.Write([]byte(`{"status":"completed","request_id":"request-2","conversation_id":"conversation-2","answer":"done",
				"navigation":[{"type":"cron_history","label":"История запусков","url":"https://swarm.example/swarm/realtime?cronHistory=1&cronRun=run-1","run_id":"run-1"}]}`))
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client(), 5*time.Second, Authentication{
		AuthProxyLoginHeader: "X-Forwarded-User",
	})
	response, err := client.Chat(t.Context(), Input{
		Message: "hello with reply context", Title: "hello", ReadOnly: true, Login: "telegram:42",
		Context: []MessageContext{DeploymentContext("42"), AlertContext("alert/17")},
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if response.Answer != "done" || response.ConversationID != "conversation-2" {
		t.Fatalf("Chat() = %#v", response)
	}
	if len(response.Navigation) != 1 || response.Navigation[0].Label != "История запусков" ||
		response.Navigation[0].URL != "https://swarm.example/swarm/realtime?cronHistory=1&cronRun=run-1" {
		t.Fatalf("navigation = %#v", response.Navigation)
	}
	if got := attempts.Load(); got != 5 {
		t.Fatalf("request count = %d, want 5", got)
	}
	first := <-requests
	requestID, ok := first["request_id"].(string)
	if !ok || requestID == "" {
		t.Fatalf("initial request ID = %#v", first["request_id"])
	}
	initial := map[string]any{
		"request_id": requestID, "read_only": true, "wait_timeout_ms": float64(30000),
		"message": "hello with reply context", "title": "hello",
		"context": []any{
			map[string]any{"type": "deployment", "params": map[string]any{"deployment_id": "42"}},
			map[string]any{"type": "alert", "params": map[string]any{"alert_id": "alert/17"}},
		},
	}
	firstPoll := map[string]any{
		"request_id": "request-1", "conversation_id": "conversation-1", "read_only": true, "wait_timeout_ms": float64(30000),
	}
	nextPoll := map[string]any{
		"request_id": "request-2", "conversation_id": "conversation-2", "read_only": true, "wait_timeout_ms": float64(30000),
	}
	requestBodies := []map[string]any{first, <-requests, <-requests, <-requests, <-requests}
	for i, want := range []map[string]any{initial, initial, firstPoll, nextPoll, nextPoll} {
		if got := requestBodies[i]; !reflect.DeepEqual(got, want) {
			t.Errorf("request %d = %#v, want %#v", i+1, got, want)
		}
	}
}

func TestClientChatReturnsHTTPError(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		code string
	}{
		{name: "unrelated bad request", code: "invalid_request"},
		{name: "wrong deployment ID", code: "invalid_deployment_id"},
		{name: "wrong alert ID", code: "invalid_alert_id"},
		{name: "invalid attachment", code: "invalid_context"},
		{name: "attachment limit", code: "too_many_contexts"},
		{name: "duplicate attachment", code: "duplicate_context"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				attempts.Add(1)
				var payload struct {
					Context []struct{ Params map[string]string }
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					t.Errorf("decode request: %v", err)
				}
				if len(payload.Context) != 1 || payload.Context[0].Params["deployment_id"] != "42" {
					t.Errorf("context = %#v", payload.Context)
				}
				writer.WriteHeader(http.StatusBadRequest)
				_, _ = writer.Write([]byte(`{"error_code":"` + test.code + `","error_message":"raw response"}`))
			}))
			defer server.Close()
			client := NewClient(server.URL, server.Client(), 3*time.Second, Authentication{})
			_, err := client.Chat(t.Context(), Input{Message: "hello", Context: []MessageContext{DeploymentContext("42")}})
			if test.code == "invalid_request" {
				var httpErr *HTTPError
				if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest {
					t.Fatalf("Chat() error = %v, want HTTP 400", err)
				}
			} else if err != ErrInvalidMessageContext {
				t.Fatalf("Chat() error = %v, want safe context rejection", err)
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("request count = %d, want 1", got)
			}
		})
	}
}

func TestClientChatWithoutContext(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if _, ok := payload["context"]; ok || payload["title"] != "First question" || payload["message"] != "First question" {
			t.Errorf("request without references = %#v", payload)
		}
		_, _ = writer.Write([]byte(`{"status":"completed","answer":"done"}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, server.Client(), time.Second, Authentication{})
	if _, err := client.Chat(t.Context(), Input{Title: "First question", Message: "First question"}); err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
}

func TestClientChatRequiresAuthProxyLogin(t *testing.T) {
	t.Parallel()
	client := NewClient("http://swarm-deploy:8080", http.DefaultClient, time.Second, Authentication{
		AuthProxyLoginHeader: "X-Forwarded-User",
	})
	_, err := client.Chat(context.Background(), Input{Message: "hello"})
	if err == nil {
		t.Fatal("Chat() error = nil")
	}
}

func TestClientListChats(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != assistantChatsPath {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if login := request.Header.Get("X-Forwarded-User"); login != "telegram:42" {
			t.Errorf("login = %q", login)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"chats":[{"id":"chat-1","title":"First chat","updated_at":"2026-11-29T20:00:00Z","read_only":true}]}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client(), time.Second, Authentication{
		AuthProxyLoginHeader: "X-Forwarded-User",
	})
	chats, err := client.ListChats(context.Background(), "telegram:42")
	if err != nil {
		t.Fatalf("ListChats() error = %v", err)
	}
	if len(chats) != 1 || chats[0].ID != "chat-1" || chats[0].Title != "First chat" || !chats[0].ReadOnly {
		t.Fatalf("ListChats() = %#v", chats)
	}
}
