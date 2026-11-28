package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetUpdates(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/bottoken/getUpdates" {
			t.Errorf("path = %q", request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"result":[{"update_id":7,"message":{"message_id":3,"message_thread_id":42,"chat":{"id":-1001,"type":"supergroup","is_forum":true},"text":"hello"}}]}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "token", server.Client())
	updates, err := client.GetUpdates(context.Background(), 0, 30)
	if err != nil {
		t.Fatalf("GetUpdates() error = %v", err)
	}
	if len(updates) != 1 || updates[0].Message == nil || updates[0].Message.MessageThreadID != 42 {
		t.Fatalf("GetUpdates() = %#v", updates)
	}
}

func TestErrorRedactsToken(t *testing.T) {
	t.Parallel()
	const token = "secret-token"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadGateway)
		_, _ = writer.Write([]byte("failed for secret-token"))
	}))
	defer server.Close()
	client := NewClient(server.URL, token, server.Client())
	_, err := client.GetUpdates(context.Background(), 0, 30)
	if err == nil {
		t.Fatal("GetUpdates() error = nil")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("error contains token: %v", err)
	}
}
