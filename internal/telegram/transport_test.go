package telegram

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestNewTransportWithoutProxy(t *testing.T) {
	t.Parallel()
	transport, err := NewTransport("")
	if err != nil {
		t.Fatalf("NewTransport() error = %v", err)
	}
	if transport.Proxy == nil {
		t.Fatal("Proxy = nil, want default environment proxy support")
	}
}

func TestNewTransportConfiguresSOCKS5Dialer(t *testing.T) {
	t.Parallel()
	transport, err := NewTransport("socks5://user:password@127.0.0.1:1080")
	if err != nil {
		t.Fatalf("NewTransport() error = %v", err)
	}
	if transport.Proxy != nil {
		t.Fatal("Proxy != nil, HTTP proxy settings must not wrap the SOCKS5 connection")
	}
	if transport.DialContext == nil {
		t.Fatal("DialContext = nil")
	}
}

func TestNewTransportRejectsInvalidSOCKS5URL(t *testing.T) {
	t.Parallel()
	tests := []string{
		"http://proxy.example:1080",
		"socks5://proxy.example",
		"socks5:///missing-host:1080",
		"socks5://proxy.example:1080/path",
		"socks5://proxy.example:1080?token=secret",
	}
	for _, proxyURL := range tests {
		proxyURL := proxyURL
		t.Run(proxyURL, func(t *testing.T) {
			t.Parallel()
			if _, err := NewTransport(proxyURL); err == nil {
				t.Fatal("NewTransport() error = nil")
			}
		})
	}
}

func TestSOCKS5ProxyErrorsDoNotExposeCredentials(t *testing.T) {
	t.Parallel()
	transport, err := NewTransport("socks5://private-user:private-password@127.0.0.1:1")
	if err != nil {
		t.Fatalf("NewTransport() error = %v", err)
	}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = transport.RoundTrip(request)
	if err == nil {
		t.Fatal("RoundTrip() error = nil")
	}
	if got := err.Error(); containsAny(got, "private-user", "private-password") {
		t.Fatalf("RoundTrip() error exposes proxy credentials: %v", err)
	}
}

func containsAny(value string, values ...string) bool {
	for _, candidate := range values {
		if strings.Contains(value, candidate) {
			return true
		}
	}
	return false
}
