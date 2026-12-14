package providers

import (
	"context"
	"net"
	"net/http"
	"time"
)

// SharedTransport is a single pooled HTTP/2-capable transport reused across
// all upstream proxy, discovery, and validation calls.
var SharedTransport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           dialUpstream,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          100,
	MaxIdleConnsPerHost:   20,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   15 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

// StreamClient has no overall Client.Timeout so long-lived SSE streams are bounded
// by request context and upstream response-header timeouts instead.
var StreamClient = &http.Client{
	Transport: SharedTransport,
}

type dialTimeoutKey struct{}

// WithDialTimeout attaches the runtime connection timeout to ctx so the shared
// transport dials with that limit. Callers that do not set it keep a 15s dial.
func WithDialTimeout(ctx context.Context, timeout time.Duration) context.Context {
	if timeout <= 0 {
		return ctx
	}
	return context.WithValue(ctx, dialTimeoutKey{}, timeout)
}

func dialUpstream(ctx context.Context, network, addr string) (net.Conn, error) {
	timeout := 15 * time.Second
	if v, ok := ctx.Value(dialTimeoutKey{}).(time.Duration); ok && v > 0 {
		timeout = v
	}
	return (&net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}).DialContext(ctx, network, addr)
}

// NewTimedClient returns a client sharing SharedTransport with the given request timeout.
func NewTimedClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{
		Transport: SharedTransport,
		Timeout:   timeout,
	}
}
