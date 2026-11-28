package providers

import (
	"net"
	"net/http"
	"time"
)

// SharedTransport is a single pooled HTTP/2-capable transport reused across
// all upstream proxy, discovery, and validation calls.
var SharedTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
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
