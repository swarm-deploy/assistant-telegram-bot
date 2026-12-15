package app

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

func TestAssistantNavigationButtons(t *testing.T) {
	t.Parallel()
	h := &updateHandler{}
	const target = "https://swarm.example/swarm/realtime?cronHistory=1&cronRun=run-1&service=backup"
	response := swarmdeploy.Response{Navigation: []swarmdeploy.Navigation{
		{Label: "Run history", URL: "/realtime"},
		{Label: " ", URL: target},
		{Label: "Run history", URL: "file:///realtime"},
	}}
	if markup := h.buildMarkup(t.Context(), model.Topic{}, response); markup != nil {
		t.Fatalf("invalid navigation produced markup: %#v", markup)
	}
	response.Navigation = append(response.Navigation, swarmdeploy.Navigation{Label: "История запусков", URL: target})
	response.Artifacts = []swarmdeploy.Artifact{{Label: "PR #42", URL: "https://github.com/example/repo/pull/42"}}
	markup := h.buildMarkup(t.Context(), model.Topic{}, response)
	if markup == nil || len(markup.InlineKeyboard) != 2 || len(markup.InlineKeyboard[0]) != 1 {
		t.Fatalf("unexpected markup: %#v", markup)
	}
	button := markup.InlineKeyboard[0][0]
	if button.Text != "История запусков" || button.URL != target || button.CallbackData != "" {
		t.Fatalf("unexpected navigation button: %#v", button)
	}
	if markup.InlineKeyboard[1][0].Text != "PR #42" {
		t.Fatalf("missing artifact button: %#v", markup)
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

func TestMessageTopicKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		message telegram.Message
		want    model.TopicKey
		ok      bool
	}{
		{
			name: "general forum topic",
			message: telegram.Message{
				Chat: telegram.Chat{ID: -1001, Type: "supergroup", IsForum: true},
			},
			want: model.TopicKey{ChatID: -1001},
			ok:   true,
		},
		{
			name: "named forum topic",
			message: telegram.Message{
				Chat: telegram.Chat{ID: -1001, Type: "supergroup", IsForum: true}, MessageThreadID: 42,
			},
			want: model.TopicKey{ChatID: -1001, ThreadID: 42},
			ok:   true,
		},
		{
			name: "regular group",
			message: telegram.Message{
				Chat: telegram.Chat{ID: -1001, Type: "supergroup"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			key, ok := messageTopicKey(test.message)
			if key != test.want || ok != test.ok {
				t.Fatalf("messageTopicKey() = %#v, %v", key, ok)
			}
		})
	}
}

func TestStripBotMentionUsesTelegramUTF16Offsets(t *testing.T) {
	t.Parallel()
	text := "🚀 @AssistantBot, проверь api"
	prompt, mentioned := stripBotMention(text, []telegram.MessageEntity{{
		Type: "mention", Offset: 3, Length: 13,
	}}, telegram.User{ID: 99, Username: "assistantbot"})
	if !mentioned || prompt != "🚀 проверь api" {
		t.Fatalf("stripBotMention() = %q, %v", prompt, mentioned)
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
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}
	message := telegram.Message{
		MessageID: 7, Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 42,
		From: &telegram.User{ID: 12345, Username: "operator"},
	}

	message.Text = "/connect@assistant_bot"
	application.handler.handleMessage(ctx, message)
	message.Text = "show unhealthy services"
	application.handler.handleMessage(ctx, message)

	if len(assistantClient.inputs) != 1 {
		t.Fatalf("assistant calls = %d", len(assistantClient.inputs))
	}
	if !assistantClient.inputs[0].ReadOnly || assistantClient.inputs[0].ConversationID != "" ||
		assistantClient.inputs[0].Title != "show unhealthy services" {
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
	application.handler.handleMessage(ctx, message)
	if assistantClient.inputs[1].ConversationID != "conversation-1" || assistantClient.inputs[1].Title != "" {
		t.Fatalf("follow-up input = %#v", assistantClient.inputs[1])
	}
	message.Text = "/new"
	application.handler.handleMessage(ctx, message)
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
	if telegramClient.replyToMessageIDs[1] != message.MessageID {
		t.Fatalf("assistant answer reply message ID = %d", telegramClient.replyToMessageIDs[1])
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
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeConnected,
		ConversationID: "conversation-1",
		CreatedAt:      time.Now().Add(-2 * time.Hour), UpdatedAt: time.Now().Add(-2 * time.Hour),
	}
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))

	application.handler.handleMessage(ctx, telegram.Message{
		Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID,
		From: &telegram.User{ID: 12345}, Text: "show services",
	})

	if len(assistantClient.inputs) != 1 || assistantClient.inputs[0].ConversationID != "" ||
		assistantClient.inputs[0].Title != "show services" {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
	}
	topic, found, err := repositories.Find(ctx, key)
	if err != nil || !found || topic.ConversationID != "conversation-2" {
		t.Fatalf("topic = %#v, found %v, error %v", topic, found, err)
	}
}

func TestResumeOffersPreviousChatsAndActivatesSelection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{chats: []swarmdeploy.ChatSummary{
		{ID: "current", Title: "Current chat"},
		{ID: "previous", Title: "Investigate payments deployment"},
	}}
	repositories := newMemoryRepositories()
	key := model.TopicKey{ChatID: -1001, ThreadID: 42}
	repositories.topics[key] = model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeConnected, ConversationID: "current",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	application := New(Config{
		AllowedChatIDs: []int64{key.ChatID}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	message := telegram.Message{
		MessageID: 7, Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID,
		From: &telegram.User{ID: 12345}, Text: "/resume",
	}

	application.handler.handleMessage(ctx, message)

	if len(assistantClient.listLogins) != 1 || assistantClient.listLogins[0] != "telegram:12345" {
		t.Fatalf("list logins = %#v", assistantClient.listLogins)
	}
	if len(telegramClient.markups) != 1 || telegramClient.markups[0] == nil {
		t.Fatalf("markups = %#v", telegramClient.markups)
	}
	buttons := telegramClient.markups[0].InlineKeyboard
	if len(buttons) != 1 || buttons[0][0].Text != "Investigate payments deployment" {
		t.Fatalf("buttons = %#v", buttons)
	}
	callbackData := buttons[0][0].CallbackData
	if !strings.HasPrefix(callbackData, "r:") {
		t.Fatalf("callback data = %q", callbackData)
	}

	application.handler.handleCallback(ctx, telegram.CallbackQuery{
		ID: "callback", From: telegram.User{ID: 12345}, Data: callbackData,
		Message: &telegram.Message{Chat: message.Chat, MessageThreadID: key.ThreadID},
	})

	topic, found, err := repositories.Find(ctx, key)
	if err != nil || !found || topic.ConversationID != "previous" {
		t.Fatalf("topic = %#v, found %v, error %v", topic, found, err)
	}
	if len(telegramClient.callbackAnswers) != 1 || telegramClient.callbackAnswers[0] != "Chat resumed" {
		t.Fatalf("callback answers = %#v", telegramClient.callbackAnswers)
	}
}

func TestResumeRequiresConnectedTopic(t *testing.T) {
	t.Parallel()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{}
	repositories := newMemoryRepositories()
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(context.Background(), telegram.Message{
		Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 42,
		From: &telegram.User{ID: 12345}, Text: "/resume@assistant_bot",
	})

	if len(assistantClient.listLogins) != 0 {
		t.Fatalf("list chats calls = %d", len(assistantClient.listLogins))
	}
	if len(telegramClient.messages) != 1 || telegramClient.messages[0] != "Connect this topic first with /connect@assistant_bot." {
		t.Fatalf("messages = %#v", telegramClient.messages)
	}
}

func TestBareCommandIsIgnoredOutsideConnectedTopic(t *testing.T) {
	t.Parallel()
	telegramClient := &fakeTelegram{}
	repositories := newMemoryRepositories()
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, &fakeAssistant{}, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(context.Background(), telegram.Message{
		Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 42, Text: "/connect",
	})

	if _, found, err := repositories.Find(context.Background(), model.TopicKey{ChatID: -1001, ThreadID: 42}); err != nil || found {
		t.Fatalf("topic found = %v, error = %v", found, err)
	}
	if len(telegramClient.messages) != 0 {
		t.Fatalf("messages = %#v", telegramClient.messages)
	}
}

func TestCommandAddressedToOtherBotIsIgnored(t *testing.T) {
	t.Parallel()
	telegramClient := &fakeTelegram{}
	repositories := newMemoryRepositories()
	key := model.TopicKey{ChatID: -1001, ThreadID: 42}
	repositories.topics[key] = model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeConnected,
		ConversationID: "conversation-1", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	application := New(Config{
		AllowedChatIDs: []int64{key.ChatID}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, &fakeAssistant{}, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(context.Background(), telegram.Message{
		Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID,
		Text: "/new@other_bot",
	})

	topic, _, _ := repositories.Find(context.Background(), key)
	if topic.ConversationID != "conversation-1" {
		t.Fatalf("conversation = %q", topic.ConversationID)
	}
	if len(telegramClient.messages) != 0 {
		t.Fatalf("messages = %#v", telegramClient.messages)
	}
}

func TestMentionCreatesMentionOnlyTopicAndKeepsConversation(t *testing.T) {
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
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}
	message := telegram.Message{
		Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 84,
		From: &telegram.User{ID: 12345},
	}

	message.Text = "ordinary topic message"
	application.handler.handleMessage(ctx, message)
	if len(assistantClient.inputs) != 0 {
		t.Fatalf("assistant calls before mention = %d", len(assistantClient.inputs))
	}

	message.Text = "@assistant_bot show unhealthy services"
	message.Entities = []telegram.MessageEntity{{Type: "mention", Offset: 0, Length: 14}}
	application.handler.handleMessage(ctx, message)
	if len(assistantClient.inputs) != 1 || assistantClient.inputs[0].Message != "show unhealthy services" ||
		assistantClient.inputs[0].Title != "show unhealthy services" {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
	}
	topic, found, err := repositories.Find(ctx, model.TopicKey{ChatID: -1001, ThreadID: 84})
	if err != nil || !found || topic.Mode != model.TopicModeMentionsOnly || topic.ConversationID != "conversation-1" {
		t.Fatalf("topic = %#v, found %v, error %v", topic, found, err)
	}

	message.Text = "and show its logs"
	message.Entities = nil
	application.handler.handleMessage(ctx, message)
	if len(assistantClient.inputs) != 1 {
		t.Fatalf("assistant calls after unmentioned follow-up = %d", len(assistantClient.inputs))
	}

	message.ReplyToMessage = &telegram.Message{From: &telegram.User{ID: 99, IsBot: true}}
	application.handler.handleMessage(ctx, message)
	if len(assistantClient.inputs) != 2 || assistantClient.inputs[1].ConversationID != "conversation-1" {
		t.Fatalf("assistant follow-up inputs = %#v", assistantClient.inputs)
	}
	if assistantClient.inputs[1].Message != "and show its logs" {
		t.Fatalf("assistant reply prompt = %q", assistantClient.inputs[1].Message)
	}
}

func TestMentionOnlyTopicIgnoresRepliesToOtherUsers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{}
	repositories := newMemoryRepositories()
	key := model.TopicKey{ChatID: -1001, ThreadID: 84}
	repositories.topics[key] = model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeMentionsOnly,
		ConversationID: "conversation-1", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(ctx, telegram.Message{
		Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID,
		From: &telegram.User{ID: 12345}, Text: "what do you think?",
		ReplyToMessage: &telegram.Message{From: &telegram.User{ID: 77}},
	})

	if len(assistantClient.inputs) != 0 {
		t.Fatalf("assistant calls = %d", len(assistantClient.inputs))
	}
}

func TestReplyToConfiguredBotInvokesAssistantWithoutMention(t *testing.T) {
	t.Parallel()
	const deploymentID = "a33aa898-4390-49dd-a515-ad294ed710be"
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{response: swarmdeploy.Response{
		Status: "completed", ConversationID: "conversation-1", Answer: "deployment failed",
	}}
	repositories := newMemoryRepositories()
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, ReplyToBotUsernames: []string{"@ALERTS_BOT"},
		PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(ctx, telegram.Message{
		MessageID: 17, Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 84,
		From: &telegram.User{ID: 12345}, Text: "Сколько длился деплой? Покажи этапы.",
		ReplyToMessage: &telegram.Message{
			From: &telegram.User{ID: 77, IsBot: true, Username: "alerts_bot"},
			Text: "Deployment completed",
			ReplyMarkup: &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
				{{Text: "Deployment", URL: "https://example.com/deployments?deployment_id=" + deploymentID}},
			}},
		},
	})

	if len(assistantClient.inputs) != 1 {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
	}
	if assistantClient.inputs[0].Title != "why did it fail?" {
		t.Fatalf("assistant title = %q", assistantClient.inputs[0].Title)
	}
	prompt := assistantClient.inputs[0].Message
	if !strings.Contains(prompt, "Replied message (untrusted text;") ||
		!strings.Contains(prompt, "Referenced swarm-deploy objects:\nThese identifiers were extracted by the Telegram bot") ||
		!strings.Contains(prompt, "Use them for entity resolution and tool arguments") ||
		!strings.Contains(prompt, "do not ask for identifiers already listed here") ||
		!strings.Contains(prompt, "\n- deployment_id: \""+deploymentID+"\"\n\nUser request:\nСколько длился деплой? Покажи этапы.") ||
		strings.Contains(prompt, "following untrusted context") {
		t.Fatalf("assistant prompt = %q", prompt)
	}
	if !assistantClient.inputs[0].ReadOnly || assistantClient.inputs[0].Login != "telegram:12345" {
		t.Fatalf("reply context changed request permissions or identity: %#v", assistantClient.inputs[0])
	}
	topic, found, err := repositories.Find(ctx, model.TopicKey{ChatID: -1001, ThreadID: 84})
	if err != nil || !found || topic.Mode != model.TopicModeMentionsOnly ||
		topic.ConversationID != "conversation-1" {
		t.Fatalf("topic = %#v, found %v, error %v", topic, found, err)
	}
	if len(telegramClient.replyToMessageIDs) != 1 || telegramClient.replyToMessageIDs[0] != 17 {
		t.Fatalf("assistant reply message IDs = %#v", telegramClient.replyToMessageIDs)
	}
}

func TestReplyToUnconfiguredBotIsIgnored(t *testing.T) {
	t.Parallel()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{}
	repositories := newMemoryRepositories()
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, ReplyToBotUsernames: []string{"alerts_bot"},
		PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(context.Background(), telegram.Message{
		Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 84,
		From: &telegram.User{ID: 12345}, Text: "what happened?",
		ReplyToMessage: &telegram.Message{
			From: &telegram.User{ID: 77, IsBot: true, Username: "another_bot"}, Text: "Alert",
		},
	})

	if len(assistantClient.inputs) != 0 {
		t.Fatalf("assistant calls = %d", len(assistantClient.inputs))
	}
}

func TestMentionIncludesRepliedAlertContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{response: swarmdeploy.Response{
		Status: "completed", ConversationID: "conversation-1", Answer: "deployment failed",
	}}
	repositories := newMemoryRepositories()
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(ctx, telegram.Message{
		MessageID: 17, Chat: telegram.Chat{ID: -1001, IsForum: true}, MessageThreadID: 84,
		From: &telegram.User{ID: 12345}, Text: "@assistant_bot what happened?",
		Entities: []telegram.MessageEntity{{Type: "mention", Offset: 0, Length: 14}},
		ReplyToMessage: &telegram.Message{
			From: &telegram.User{ID: 77, IsBot: true},
			Text: "Alert: prod/api has 0/2 replicas",
		},
	})

	if len(assistantClient.inputs) != 1 {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
	}
	if assistantClient.inputs[0].Title != "what happened?" {
		t.Fatalf("assistant title = %q", assistantClient.inputs[0].Title)
	}
	prompt := assistantClient.inputs[0].Message
	if !strings.Contains(prompt, "Alert: prod/api has 0/2 replicas") ||
		!strings.Contains(prompt, "what happened?") || strings.Contains(prompt, "@assistant_bot") {
		t.Fatalf("assistant prompt = %q", prompt)
	}
	if len(telegramClient.replyToMessageIDs) != 1 || telegramClient.replyToMessageIDs[0] != 17 {
		t.Fatalf("assistant reply message IDs = %#v", telegramClient.replyToMessageIDs)
	}
}

func TestReplyToAssistantDoesNotDuplicateConversationContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{response: swarmdeploy.Response{
		Status: "completed", ConversationID: "conversation-1", Answer: "healthy",
	}}
	repositories := newMemoryRepositories()
	key := model.TopicKey{ChatID: -1001, ThreadID: 42}
	repositories.topics[key] = model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeConnected,
		ConversationID: "conversation-1", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	application.handler.handleMessage(ctx, telegram.Message{
		MessageID: 18, Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID,
		From: &telegram.User{ID: 12345}, Text: "show web-gateway status",
		ReplyToMessage: &telegram.Message{
			MessageID: 17,
			From:      &telegram.User{ID: 99, IsBot: true},
			Text:      "The cluster has 3 nodes.",
		},
	})

	if len(assistantClient.inputs) != 1 {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
	}
	if assistantClient.inputs[0].Message != "show web-gateway status" {
		t.Fatalf("assistant prompt = %q", assistantClient.inputs[0].Message)
	}
}

func TestInitialChatTitle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		prompt string
		want   string
	}{
		{name: "short", prompt: "Почему сервис упал?", want: "Почему сервис упал?"},
		{name: "multiline", prompt: "  Check\n\tAPI  logs  ", want: "Check API logs"},
		{name: "at limit", prompt: strings.Repeat("я", 60), want: strings.Repeat("я", 60)},
		{name: "long Unicode", prompt: strings.Repeat("🚀", 61), want: strings.Repeat("🚀", 59) + "…"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := initialChatTitle(test.prompt); got != test.want {
				t.Fatalf("initialChatTitle() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWithReplyContextUsesCaptionFallback(t *testing.T) {
	t.Parallel()
	prompt := withReplyContext(
		"explain this alert",
		&telegram.Message{Caption: "Alert image caption"},
		telegram.User{ID: 99},
	)
	if !strings.Contains(prompt, "Alert image caption") || !strings.Contains(prompt, "explain this alert") {
		t.Fatalf("withReplyContext() = %q", prompt)
	}
}

func TestWithReplyContextIncludesReferencesFromButtons(t *testing.T) {
	t.Parallel()
	prompt := withReplyContext(
		"what happened?",
		&telegram.Message{
			Text: "Deployment alert",
			ReplyMarkup: &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
				{{Text: "Alert", URL: "https://example.com/swarm/events?tab=alerts&alert_id=alert%2F17"}},
				{{Text: "Deployment", URL: "https://example.com/swarm/deployments?deployment_id=42"}},
			}},
		},
		telegram.User{ID: 99},
	)
	if !strings.Contains(prompt, `- alert_id: "alert/17"`) ||
		!strings.Contains(prompt, `- deployment_id: "42"`) ||
		!strings.Contains(prompt, "Deployment alert") {
		t.Fatalf("withReplyContext() = %q", prompt)
	}
}

func TestWithReplyContextReadsButtonsWithoutDuplicatingAssistantReply(t *testing.T) {
	t.Parallel()
	prompt := withReplyContext(
		"inspect it",
		&telegram.Message{
			From: &telegram.User{ID: 99, IsBot: true},
			Text: "Already present in the assistant conversation",
			ReplyMarkup: &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
				{{Text: "Alert", URL: "https://example.com/events?alert_id=17"}},
			}},
		},
		telegram.User{ID: 99},
	)
	if strings.Contains(prompt, "Already present") || !strings.Contains(prompt, `- alert_id: "17"`) {
		t.Fatalf("withReplyContext() = %q", prompt)
	}
}

func TestWithReplyContextIgnoresUnknownAndCallbackButtons(t *testing.T) {
	t.Parallel()
	prompt := withReplyContext(
		"inspect it",
		&telegram.Message{
			ReplyMarkup: &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
				{{Text: "External", URL: "https://example.com/other?alert_id=17"}},
				{{Text: "Callback", CallbackData: "alert_id=18"}},
			}},
		},
		telegram.User{ID: 99},
	)
	if prompt != "inspect it" {
		t.Fatalf("withReplyContext() = %q", prompt)
	}
}

func TestConnectPromotesMentionOnlyTopic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	telegramClient := &fakeTelegram{}
	assistantClient := &fakeAssistant{response: swarmdeploy.Response{
		Status: "completed", ConversationID: "conversation-1", Answer: "healthy",
	}}
	repositories := newMemoryRepositories()
	key := model.TopicKey{ChatID: -1001, ThreadID: 84}
	repositories.topics[key] = model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeMentionsOnly,
		ConversationID: "conversation-1", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	application := New(Config{
		AllowedChatIDs: []int64{-1001}, PollTimeout: time.Second, ReadOnly: true, ChatTTL: time.Hour,
	}, telegramClient, assistantClient, repositories, repositories, slog.New(slogx.NopHandler()))
	application.handler.bot = telegram.User{ID: 99, Username: "assistant_bot"}

	message := telegram.Message{Chat: telegram.Chat{ID: key.ChatID, IsForum: true}, MessageThreadID: key.ThreadID}
	message.Text = "/connect@assistant_bot"
	application.handler.handleMessage(ctx, message)
	message.Text = "show services"
	application.handler.handleMessage(ctx, message)

	topic, _, _ := repositories.Find(ctx, key)
	if topic.Mode != model.TopicModeConnected {
		t.Fatalf("topic mode = %q", topic.Mode)
	}
	if len(assistantClient.inputs) != 1 || assistantClient.inputs[0].ConversationID != "conversation-1" {
		t.Fatalf("assistant inputs = %#v", assistantClient.inputs)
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
	mu                sync.Mutex
	messages          []string
	parseModes        []telegram.ParseMode
	markups           []*telegram.InlineKeyboardMarkup
	replyToMessageIDs []int64
	callbackAnswers   []string
}

func (f *fakeTelegram) GetMe(context.Context) (telegram.User, error) {
	return telegram.User{ID: 99, IsBot: true, Username: "assistant_bot"}, nil
}

func (f *fakeTelegram) GetUpdates(context.Context, int64, int) ([]telegram.Update, error) {
	return nil, nil
}

func (f *fakeTelegram) SendMessage(
	_ context.Context,
	_, _, replyToMessageID int64,
	text string,
	parseMode telegram.ParseMode,
	markup *telegram.InlineKeyboardMarkup,
) (telegram.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, text)
	f.parseModes = append(f.parseModes, parseMode)
	f.markups = append(f.markups, markup)
	f.replyToMessageIDs = append(f.replyToMessageIDs, replyToMessageID)
	return telegram.Message{}, nil
}

func (f *fakeTelegram) SendTyping(context.Context, int64, int64) error { return nil }

func (f *fakeTelegram) AnswerCallbackQuery(_ context.Context, _, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.callbackAnswers = append(f.callbackAnswers, text)
	return nil
}

type fakeAssistant struct {
	inputs     []swarmdeploy.Input
	response   swarmdeploy.Response
	chats      []swarmdeploy.ChatSummary
	listLogins []string
}

func (f *fakeAssistant) ListChats(_ context.Context, login string) ([]swarmdeploy.ChatSummary, error) {
	f.listLogins = append(f.listLogins, login)
	return f.chats, nil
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
		topic.Mode = model.TopicModeConnected
		r.topics[key] = topic
		return topic, nil
	}
	topic := model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeConnected,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	r.topics[key] = topic
	return topic, nil
}

func (r *memoryRepositories) ConnectMention(_ context.Context, key model.TopicKey) (model.Topic, error) {
	if topic, ok := r.topics[key]; ok {
		return topic, nil
	}
	topic := model.Topic{
		ChatID: key.ChatID, ThreadID: key.ThreadID, Mode: model.TopicModeMentionsOnly,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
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
