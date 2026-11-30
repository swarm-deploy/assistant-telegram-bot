package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/app"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/config"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/logging"
	sqliterepository "github.com/swarm-deploy/assistant-telegram-bot/internal/repository/sqlite"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
	apptracing "github.com/swarm-deploy/assistant-telegram-bot/internal/tracing"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func main() {
	if err := run(); err != nil {
		slog.Error("application stopped", slogx.Error(err))
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "config.yaml", "path to YAML configuration")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	logger, err := logging.New(cfg.Log, os.Stdout)
	if err != nil {
		return fmt.Errorf("configure logging: %w", err)
	}
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	shutdownTracing, err := apptracing.Setup(ctx, cfg.Tracing)
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if shutdownErr := shutdownTracing(shutdownCtx); shutdownErr != nil {
			logger.Error("failed to shut down tracing", slogx.Error(shutdownErr))
		}
	}()

	token, err := cfg.ReadTelegramToken()
	if err != nil {
		return err
	}
	telegramSOCKS5Proxy, err := cfg.ReadTelegramSOCKS5Proxy()
	if err != nil {
		return err
	}
	swarmDeployPassword, err := cfg.ReadSwarmDeployPassword()
	if err != nil {
		return err
	}
	telegramTransport, err := telegram.NewTransport(telegramSOCKS5Proxy)
	if err != nil {
		return err
	}
	store, err := sqliterepository.Open(ctx, cfg.Storage.Path)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			logger.Error("failed to close SQLite", slogx.Error(closeErr))
		}
	}()

	telegramHTTP := &http.Client{
		Timeout:   cfg.Telegram.PollTimeout.Value + 10*time.Second,
		Transport: telegramTransport,
	}
	telegramClient := telegram.NewClient(cfg.Telegram.APIBaseURL, token, telegramHTTP)

	transport := http.DefaultTransport.(*http.Transport).Clone()
	swarmHTTP := &http.Client{
		Timeout:   cfg.SwarmDeploy.RequestTimeout.Value,
		Transport: otelhttp.NewTransport(transport),
	}
	assistantClient := swarmdeploy.NewClient(
		cfg.SwarmDeploy.BaseURL,
		swarmHTTP,
		cfg.Assistant.MaxWait.Value,
		swarmdeploy.Authentication{
			BasicUsername:        cfg.SwarmDeploy.BasicAuth.Username,
			BasicPassword:        swarmDeployPassword,
			AuthProxyLoginHeader: cfg.SwarmDeploy.AuthProxy.LoginHeader,
		},
	)

	application := app.New(app.Config{
		AllowedChatIDs:      cfg.Telegram.AllowedChatIDs,
		ReplyToBotUsernames: cfg.Telegram.ReplyToBotUsernames,
		PollTimeout:         cfg.Telegram.PollTimeout.Value,
		ReadOnly:            cfg.Assistant.ReadOnly,
		ChatTTL:             cfg.Assistant.ChatTTL.Value,
	}, telegramClient, assistantClient, store, store, logger)

	logger.InfoContext(ctx, "assistant Telegram bot started",
		slog.Bool("assistant.read_only", cfg.Assistant.ReadOnly),
		slog.Duration("assistant.chat_ttl", cfg.Assistant.ChatTTL.Value),
		slog.Int("telegram.allowed_chats", len(cfg.Telegram.AllowedChatIDs)),
		slog.Int("telegram.reply_to_bots", len(cfg.Telegram.ReplyToBotUsernames)),
		slog.Bool("telegram.socks5_proxy_enabled", telegramSOCKS5Proxy != ""),
	)
	if err = application.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	logger.Info("assistant Telegram bot stopped")
	return nil
}
