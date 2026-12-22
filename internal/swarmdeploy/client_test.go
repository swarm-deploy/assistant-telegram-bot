package swarmdeploy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientChatPollsToCompletion(t *testing.T) {
	t.Parallel()
	requests := make(chan chatRequest, 2)
	logins := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer func() { _ = request.Body.Close() }()
		var payload chatRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- payload
		logins <- request.Header.Get("X-Forwarded-User")
		writer.Header().Set("Content-Type", "application/json")
		if payload.Message != "" {
			_, _ = writer.Write([]byte(`{"status":"in_progress","request_id":"request-1","conversation_id":"conversation-1","poll_after_ms":1}`))
			return
		}
		_, _ = writer.Write([]byte(`{"status":"completed","request_id":"request-1","conversation_id":"conversation-1","answer":"done",
   "navigation":[{"type":"cron_history","label":"История запусков","url":"https://swarm.example/swarm/realtime?cronHistory=1&cronRun=run-1","run_id":"run-1"}]}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client(), time.Second, Authentication{
		AuthProxyLoginHeader: "X-Forwarded-User",
	})
	response, err := client.Chat(context.Background(), Input{
		Message: "hello with reply context", Title: "hello", ReadOnly: true, Login: "telegram:42",
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if response.Answer != "done" || response.ConversationID != "conversation-1" {
		t.Fatalf("Chat() = %#v", response)
	}
	if len(response.Navigation) != 1 || response.Navigation[0].Label != "История запусков" ||
		response.Navigation[0].URL != "https://swarm.example/swarm/realtime?cronHistory=1&cronRun=run-1" {
		t.Fatalf("navigation = %#v", response.Navigation)
	}
	first := <-requests
	second := <-requests
	firstLogin := <-logins
	secondLogin := <-logins
	if first.RequestID == "" || first.Message != "hello with reply context" || first.Title != "hello" || !first.ReadOnly {
		t.Fatalf("first request = %#v", first)
	}
	if second.RequestID != "request-1" || second.ConversationID != "conversation-1" || second.Message != "" || second.Title != "" {
		t.Fatalf("second request = %#v", second)
	}
	if firstLogin != "telegram:42" || secondLogin != "telegram:42" {
		t.Fatalf("auth proxy logins = %q, %q", firstLogin, secondLogin)
	}
}

func TestClientChatReturnsHTTPError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte("invalid request"))
	}))
	defer server.Close()
	client := NewClient(server.URL, server.Client(), time.Second, Authentication{})
	_, err := client.Chat(context.Background(), Input{Message: "hello"})
	if err == nil {
		t.Fatal("Chat() error = nil")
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
