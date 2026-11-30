package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultPollTimeout      = 30 * time.Second
	defaultRequestTimeout   = 35 * time.Second
	defaultAssistantMaxWait = 5 * time.Minute
	defaultAssistantChatTTL = time.Hour
	defaultServiceName      = "assistant-telegram-bot"
)

// Config contains all runtime configuration of the bot.
type Config struct {
	Telegram    TelegramConfig    `yaml:"telegram"`
	SwarmDeploy SwarmDeployConfig `yaml:"swarmDeploy"`
	Assistant   AssistantConfig   `yaml:"assistant"`
	Storage     StorageConfig     `yaml:"storage"`
	Log         LogConfig         `yaml:"log"`
	Tracing     TracingConfig     `yaml:"tracing"`
}

// TelegramConfig configures Telegram Bot API access and the allowed groups.
type TelegramConfig struct {
	TokenPath           string        `yaml:"tokenPath"`
	SOCKS5ProxyPath     string        `yaml:"socks5ProxyPath"`
	APIBaseURL          string        `yaml:"apiBaseUrl"`
	AllowedChatIDs      []int64       `yaml:"allowedChatIds"`
	ReplyToBotUsernames []string      `yaml:"replyToBotUsernames"`
	PollTimeout         time.Duration `yaml:"-"`
	PollTimeoutRaw      string        `yaml:"pollTimeout"`
}

// SwarmDeployConfig configures the swarm-deploy Assistant API client.
type SwarmDeployConfig struct {
	BaseURL           string          `yaml:"baseUrl"`
	RequestTimeout    time.Duration   `yaml:"-"`
	RequestTimeoutRaw string          `yaml:"requestTimeout"`
	BasicAuth         BasicAuthConfig `yaml:"basicAuth"`
	AuthProxy         AuthProxyConfig `yaml:"authProxy"`
}

// BasicAuthConfig optionally authenticates the bot with swarm-deploy HTTP Basic authentication.
type BasicAuthConfig struct {
	Username     string `yaml:"username"`
	PasswordPath string `yaml:"passwordPath"`
}

// AuthProxyConfig optionally authenticates each request with the originating Telegram user.
type AuthProxyConfig struct {
	LoginHeader string `yaml:"loginHeader"`
}

// AssistantConfig configures chat creation and polling behavior.
type AssistantConfig struct {
	ReadOnly   bool          `yaml:"readOnly"`
	MaxWait    time.Duration `yaml:"-"`
	MaxWaitRaw string        `yaml:"maxWait"`
	ChatTTL    time.Duration `yaml:"-"`
	ChatTTLRaw string        `yaml:"chatTTL"`
}

// StorageConfig configures SQLite persistence.
type StorageConfig struct {
	Path string `yaml:"path"`
}

// LogConfig configures structured application logging.
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// TracingConfig configures the OTLP trace exporter.
type TracingConfig struct {
	Enabled     bool   `yaml:"enabled"`
	ServiceName string `yaml:"serviceName"`
	Endpoint    string `yaml:"endpoint"`
	Insecure    bool   `yaml:"insecure"`
}

// Load reads, defaults and validates a YAML configuration file.
func Load(path string) (Config, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	decoder.KnownFields(true)
	if err = decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	cfg.applyDefaults()
	if err = cfg.parseDurations(); err != nil {
		return Config{}, err
	}
	if err = cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if strings.TrimSpace(c.Telegram.APIBaseURL) == "" {
		c.Telegram.APIBaseURL = "https://api.telegram.org"
	}
	if strings.TrimSpace(c.Storage.Path) == "" {
		c.Storage.Path = "./data/assistant-telegram-bot.db"
	}
	if strings.TrimSpace(c.Log.Level) == "" {
		c.Log.Level = "info"
	}
	if strings.TrimSpace(c.Log.Format) == "" {
		c.Log.Format = "json"
	}
	if strings.TrimSpace(c.Tracing.ServiceName) == "" {
		c.Tracing.ServiceName = defaultServiceName
	}
}

func (c *Config) parseDurations() error {
	var err error
	c.Telegram.PollTimeout, err = parseDuration(c.Telegram.PollTimeoutRaw, defaultPollTimeout)
	if err != nil {
		return fmt.Errorf("telegram.pollTimeout: %w", err)
	}
	c.SwarmDeploy.RequestTimeout, err = parseDuration(c.SwarmDeploy.RequestTimeoutRaw, defaultRequestTimeout)
	if err != nil {
		return fmt.Errorf("swarmDeploy.requestTimeout: %w", err)
	}
	c.Assistant.MaxWait, err = parseDuration(c.Assistant.MaxWaitRaw, defaultAssistantMaxWait)
	if err != nil {
		return fmt.Errorf("assistant.maxWait: %w", err)
	}
	c.Assistant.ChatTTL, err = parseDuration(c.Assistant.ChatTTLRaw, defaultAssistantChatTTL)
	if err != nil {
		return fmt.Errorf("assistant.chatTTL: %w", err)
	}
	return nil
}

func parseDuration(value string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	return time.ParseDuration(value)
}

func (c Config) validate() error {
	var errs []error
	if strings.TrimSpace(c.Telegram.TokenPath) == "" {
		errs = append(errs, errors.New("telegram.tokenPath is required"))
	}
	if len(c.Telegram.AllowedChatIDs) == 0 {
		errs = append(errs, errors.New("telegram.allowedChatIds must contain at least one chat"))
	}
	if strings.TrimSpace(c.SwarmDeploy.BaseURL) == "" {
		errs = append(errs, errors.New("swarmDeploy.baseUrl is required"))
	} else if parsed, err := url.ParseRequestURI(c.SwarmDeploy.BaseURL); err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		errs = append(errs, errors.New("swarmDeploy.baseUrl must be an absolute HTTP URL"))
	}
	if parsed, err := url.ParseRequestURI(c.Telegram.APIBaseURL); err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		errs = append(errs, errors.New("telegram.apiBaseUrl must be an absolute HTTP URL"))
	}
	if c.Telegram.PollTimeout < time.Second || c.Telegram.PollTimeout > 50*time.Second {
		errs = append(errs, errors.New("telegram.pollTimeout must be between 1s and 50s"))
	}
	if c.SwarmDeploy.RequestTimeout <= 0 {
		errs = append(errs, errors.New("swarmDeploy.requestTimeout must be positive"))
	}
	if (strings.TrimSpace(c.SwarmDeploy.BasicAuth.Username) == "") !=
		(strings.TrimSpace(c.SwarmDeploy.BasicAuth.PasswordPath) == "") {
		errs = append(errs, errors.New("swarmDeploy.basicAuth.username and passwordPath must be configured together"))
	}
	basicAuthConfigured := strings.TrimSpace(c.SwarmDeploy.BasicAuth.Username) != ""
	authProxyHeader := strings.TrimSpace(c.SwarmDeploy.AuthProxy.LoginHeader)
	if authProxyHeader != "" && textproto.CanonicalMIMEHeaderKey(authProxyHeader) == "" {
		errs = append(errs, errors.New("swarmDeploy.authProxy.loginHeader must be a valid HTTP header name"))
	}
	if basicAuthConfigured && authProxyHeader != "" {
		errs = append(errs, errors.New("swarmDeploy.basicAuth and authProxy are mutually exclusive"))
	}
	if c.Assistant.MaxWait <= 0 {
		errs = append(errs, errors.New("assistant.maxWait must be positive"))
	}
	if c.Assistant.ChatTTL <= 0 {
		errs = append(errs, errors.New("assistant.chatTTL must be positive"))
	}
	if format := strings.ToLower(strings.TrimSpace(c.Log.Format)); format != "json" && format != "text" {
		errs = append(errs, errors.New("log.format must be json or text"))
	}
	if c.Tracing.Enabled && strings.TrimSpace(c.Tracing.Endpoint) == "" {
		errs = append(errs, errors.New("tracing.endpoint is required when tracing is enabled"))
	}
	return errors.Join(errs...)
}

// ReadSwarmDeployPassword loads the optional HTTP Basic password from a secret file.
func (c Config) ReadSwarmDeployPassword() (string, error) {
	if strings.TrimSpace(c.SwarmDeploy.BasicAuth.PasswordPath) == "" {
		return "", nil
	}
	contents, err := os.ReadFile(filepath.Clean(c.SwarmDeploy.BasicAuth.PasswordPath))
	if err != nil {
		return "", fmt.Errorf("read swarm-deploy password: %w", err)
	}
	password := strings.TrimSpace(string(contents))
	if password == "" {
		return "", errors.New("swarm-deploy password file is empty")
	}
	return password, nil
}

// ReadTelegramToken loads the bot token from the configured secret file.
func (c Config) ReadTelegramToken() (string, error) {
	contents, err := os.ReadFile(filepath.Clean(c.Telegram.TokenPath))
	if err != nil {
		return "", fmt.Errorf("read Telegram token: %w", err)
	}
	token := strings.TrimSpace(string(contents))
	if token == "" {
		return "", errors.New("telegram token file is empty")
	}
	return token, nil
}

// ReadTelegramSOCKS5Proxy loads the optional SOCKS5 proxy URL from a secret file.
func (c Config) ReadTelegramSOCKS5Proxy() (string, error) {
	if strings.TrimSpace(c.Telegram.SOCKS5ProxyPath) == "" {
		return "", nil
	}
	contents, err := os.ReadFile(filepath.Clean(c.Telegram.SOCKS5ProxyPath))
	if err != nil {
		return "", fmt.Errorf("read Telegram SOCKS5 proxy: %w", err)
	}
	proxyURL := strings.TrimSpace(string(contents))
	if proxyURL == "" {
		return "", errors.New("telegram SOCKS5 proxy file is empty")
	}
	return proxyURL, nil
}
