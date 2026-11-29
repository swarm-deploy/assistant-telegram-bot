package app

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

func TestParseCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input   string
		command string
		is      bool
	}{
		{input: "/connect", command: "connect", is: true},
		{input: "/new@assistant_bot", command: "new", is: true},
		{input: "/unknown", command: "", is: true},
		{input: "show services", command: "", is: false},
	}
	for _, test := range tests {
		command, is := parseCommand(test.input)
		if command != test.command || is != test.is {
			t.Errorf("parseCommand(%q) = %q, %v", test.input, command, is)
		}
	}
}

func TestSplitText(t *testing.T) {
	t.Parallel()
	chunks := splitText("one two three four", 8)
	if len(chunks) != 3 || chunks[0] != "one two" || chunks[1] != "three" || chunks[2] != "four" {
		t.Fatalf("splitText() = %#v", chunks)
	}
	for _, chunk := range splitText("абвгдеёжзий", 4) {
		if len([]rune(chunk)) > 4 {
			t.Fatalf("chunk %q exceeds rune limit", chunk)
		}
	}
}

func TestTopicConversationLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{response: swarmdeploy.Response{
		Status: "completed", ConversationID: "conversation-1", Answer: "healthy",
	}}
	repositories := newMemoryRepositories()
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	message := telegram.Message{
		Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 42,
		From: &telegram.User{ID: 12345, Username: "operator"},
	}

	message.Text = "/connect"
	application.handleMessage(ctx, message)
	message.Text = "show unhealthy services"
	application.handleMessage(ctx, message)

	if len(assistantClient.inputs) != 1 {
		t.Fatalf("assistant calls = %d", len(assistantClient.inputs))
	}
	if !assistantClient.inputs[0].ReadOnly || assistantClient.inputs[0].ConversationID != "" {
		t.Fatalf("assistant input = %#v", assistantClient.inputs[0])
	}
	if assistantClient.inputs[0].Login != "telegram:12345" {
		t.Fatalf("assistant login = %q", assistantClient.inputs[0].Login)
	}
	topic, found, err := repositories.Find(ctx, model.TopicKey{ChatID: -1001, ThreadID: 42})
	if err != nil || !found || topic.ConversationID != "conversation-1" {
		t.Fatalf("topic = %#v, found %v, error %v", topic, found, err)
	}
	message.Text = "and show its logs"
	application.handleMessage(ctx, message)
	if assistantClient.inputs[1].ConversationID != "conversation-1" {
		t.Fatalf("follow-up input = %#v", assistantClient.inputs[1])
	}
	message.Text = "/new"
	application.handleMessage(ctx, message)
	topic, _, _ = repositories.Find(ctx, model.TopicKey{ChatID: -1001, ThreadID: 42})
	if topic.ConversationID != "" {
		t.Fatalf("conversation after /new = %q", topic.ConversationID)
	}
	if len(telegramClient.messages) < 4 {
		t.Fatalf("Telegram messages = %#v", telegramClient.messages)
	}
	if telegramClient.parseModes[1] != telegram.ParseModeHTML {
		t.Fatalf("assistant answer parse mode = %q", telegramClient.parseModes[1])
	}
}

func TestExpiredConversationStartsNewChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{response: swarmdeploy.Response{
		Status: "completed", ConversationID: "conversation-2", Answer: "new chat",
	}}
	repositories := newMemoryRepositories()
	key := model.TopicKey{ChatID: -1001, ThreadID: 42}
	repositories.topics[key] = model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, ConversationID: "conversation-1",
		CreatedAt: time.Now().Add(-2 * time.Hour), UpdatedAt: time.Now().Add(-2 * time.Hour),
	}
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))

	application.handleMessage(ctx, telegram.Message{
		Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID,
		From: &telegram.User{ID: 12345}, Text: "show services",
	})

	if len(assistantClient.inputs) != 1 || assistantClient.inputs[0].ConversationID != "" {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
	}
	topic, found, err := repositories.Find(ctx, key)
	if err != nil || !found || topic.ConversationID != "conversation-2" {
		t.Fatalf("topic = %#v, found %v, error %v", topic, found, err)
	}
}

func TestTelegramLogin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		user       *telegram.User
		senderChat *telegram.Chat
		fallback   int64
		want       string
	}{
		{name: "user", user: &telegram.User{ID: 42, Username: "mutable"}, want: "telegram:42"},
		{
			name:       "anonymous sender chat",
			user:       &telegram.User{ID: 1087968824},
			senderChat: &telegram.Chat{ID: -1005},
			want:       "telegram:chat:-1005",
		},
		{name: "fallback chat", fallback: -1007, want: "telegram:chat:-1007"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := telegramLogin(test.user, test.senderChat, test.fallback); got != test.want {
				t.Fatalf("telegramLogin() = %q, want %q", got, test.want)
			}
		})
	}
}

type fakeTelegram struct {
	mu         sync.Mutex
	messages   []string
	parseModes []telegram.ParseMode
}

func (f *fakeTelegram) GetUpdates(context.Context, int64, int) ([]telegram.Update, error) {
	return nil, nil
}

func (f *fakeTelegram) SendMessage(
	_ context.Context,
	_, _ int64,
	text string,
	parseMode telegram.ParseMode,
	_ *telegram.InlineKeyboardMarkup,
) (telegram.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, text)
	f.parseModes = append(f.parseModes, parseMode)
	return telegram.Message{}, nil
}

func (f *fakeTelegram) SendTyping(context.Context, int64, int64) error { return nil }

func (f *fakeTelegram) AnswerCallbackQuery(context.Context, string, string) error { return nil }

type fakeAssistant struct {
	inputs   []swarmdeploy.Input
	response swarmdeploy.Response
}

func (f *fakeAssistant) Chat(_ context.Context, input swarmdeploy.Input) (swarmdeploy.Response, error) {
	f.inputs = append(f.inputs, input)
	return f.response, nil
}

type memoryRepositories struct {
	topics     map[model.TopicKey]model.Topic
	selections map[string]model.Selection
}

func newMemoryRepositories() *memoryRepositories {
	return &memoryRepositories{
		topics: make(map[model.TopicKey]model.Topic), selections: make(map[string]model.Selection),
	}
}

func (r *memoryRepositories) Connect(_ context.Context, key model.TopicKey) (model.Topic, error) {
	if topic, ok := r.topics[key]; ok {
		return topic, nil
	}
	topic := model.Topic{ChatID: key.ChatID, ThreadID: key.ThreadID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	r.topics[key] = topic
	return topic, nil
}

func (r *memoryRepositories) Find(_ context.Context, key model.TopicKey) (model.Topic, bool, error) {
	topic, ok := r.topics[key]
	return topic, ok, nil
}

func (r *memoryRepositories) SetConversation(_ context.Context, key model.TopicKey, id string) error {
	topic, ok := r.topics[key]
	if !ok {
		return repository.ErrNotFound
	}
	topic.ConversationID = id
	topic.UpdatedAt = time.Now()
	r.topics[key] = topic
	return nil
}

func (r *memoryRepositories) ResetConversation(ctx context.Context, key model.TopicKey) error {
	return r.SetConversation(ctx, key, "")
}

func (r *memoryRepositories) Disconnect(_ context.Context, key model.TopicKey) error {
	if _, ok := r.topics[key]; !ok {
		return repository.ErrNotFound
	}
	delete(r.topics, key)
	return nil
}

func (r *memoryRepositories) Save(_ context.Context, selection model.Selection) error {
	r.selections[selection.ID] = selection
	return nil
}

func (r *memoryRepositories) Consume(_ context.Context, id string) (model.Selection, bool, error) {
	selection, ok := r.selections[id]
	delete(r.selections, id)
	return selection, ok, nil
}

func (r *memoryRepositories) Prune(context.Context) error { return nil }
