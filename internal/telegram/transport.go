package telegram

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/proxy"
)

// NewTransport constructs a Telegram HTTP transport with optional SOCKS5 routing.
func NewTransport(socks5ProxyURL string) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if strings.TrimSpace(socks5ProxyURL) == "" {
		return transport, nil
	}

	parsed, err := url.Parse(socks5ProxyURL)
	if err != nil || parsed.Scheme != "socks5" || parsed.Hostname() == "" || parsed.Port() == "" {
		return nil, errors.New("telegram SOCKS5 proxy must be a socks5:// URL with host and port")
	}
	if parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("telegram SOCKS5 proxy URL must not contain a path, query, or fragment")
	}

	dialer, err := proxy.FromURL(parsed, proxy.Direct)
	if err != nil {
		return nil, errors.New("configure telegram SOCKS5 proxy")
	}
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if contextDialer, ok := dialer.(proxy.ContextDialer); ok {
			return contextDialer.DialContext(ctx, network, address)
		}
		return dialer.Dial(network, address)
	}
	return transport, nil
}
