package channel

import (
	"net/http"
	"strings"
	"testing"
)

func TestUpstreamResponseRequestID(t *testing.T) {
	header := make(http.Header)
	header.Set("Request-Id", "anthropic-trace")
	if got := upstreamResponseRequestID(header); got != "anthropic-trace" {
		t.Fatalf("got %q", got)
	}
	header.Set("X-Request-Id", "gateway-trace")
	header.Set("X-Oneapi-Request-Id", "relay-trace")
	header.Set("X-Upstream-Request-Id", " provider-trace ")
	if got := upstreamResponseRequestID(header); got != "provider-trace" {
		t.Fatalf("got %q", got)
	}
	header.Set("X-Upstream-Request-Id", strings.Repeat("x", 129))
	if got := upstreamResponseRequestID(header); got != "relay-trace" {
		t.Fatalf("got %q", got)
	}
}
