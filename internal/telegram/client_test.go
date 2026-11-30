package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendMessageUsesHTMLParseMode(t *testing.T) {
	t.Parallel()
	type requestBody struct {
		ChatID          int64            `json:"chat_id"`
		ThreadID        int64            `json:"message_thread_id"`
		Text            string           `json:"text"`
		ParseMode       ParseMode        `json:"parse_mode"`
		ReplyParameters *ReplyParameters `json:"reply_parameters"`
	}
	received := make(chan requestBody, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body requestBody
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		received <- body
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"result":{"message_id":3,"chat":{"id":-1001,"type":"supergroup"}}}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token", server.Client())
	if _, err := client.SendMessage(context.Background(), -1001, 42, 7, "<b>done</b>", ParseModeHTML, nil); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
	body := <-received
	if body.ChatID != -1001 || body.ThreadID != 42 || body.Text != "<b>done</b>" || body.ParseMode != ParseModeHTML {
		t.Fatalf("sendMessage body = %#v", body)
	}
	if body.ReplyParameters == nil || body.ReplyParameters.MessageID != 7 || !body.ReplyParameters.AllowSendingWithoutReply {
		t.Fatalf("reply parameters = %#v", body.ReplyParameters)
	}
}

func TestSendMessageOmitsReplyParametersWithoutReply(t *testing.T) {
	t.Parallel()
	received := make(chan map[string]json.RawMessage, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		received <- body
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"result":{"message_id":3,"chat":{"id":-1001,"type":"supergroup"}}}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token", server.Client())
	if _, err := client.SendMessage(context.Background(), -1001, 42, 0, "done", "", nil); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
	if _, ok := (<-received)["reply_parameters"]; ok {
		t.Fatal("sendMessage body contains reply_parameters")
	}
}

func TestGetUpdates(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/bottoken/getUpdates" {
			t.Errorf("path = %q", request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"result":[{"update_id":7,"message":{"message_id":3,"message_thread_id":42,"chat":{"id":-1001,"type":"supergroup","is_forum":true},"text":"hello","reply_to_message":{"message_id":2,"chat":{"id":-1001,"type":"supergroup"},"text":"alert","reply_markup":{"inline_keyboard":[[{"text":"Alert","url":"https://example.com/events?alert_id=17"}]]}}}}]}`))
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
	reply := updates[0].Message.ReplyToMessage
	if reply == nil || reply.ReplyMarkup == nil || reply.ReplyMarkup.InlineKeyboard[0][0].URL != "https://example.com/events?alert_id=17" {
		t.Fatalf("reply markup = %#v", reply)
	}
}

func TestGetMe(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/bottoken/getMe" {
			t.Errorf("path = %q", request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"result":{"id":99,"is_bot":true,"first_name":"Assistant","username":"assistant_bot"}}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "token", server.Client())
	user, err := client.GetMe(context.Background())
	if err != nil {
		t.Fatalf("GetMe() error = %v", err)
	}
	if user.ID != 99 || user.Username != "assistant_bot" || !user.IsBot {
		t.Fatalf("GetMe() = %#v", user)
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
