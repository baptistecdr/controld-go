package controld

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	// mux is the HTTP request multiplexer used with the test server.
	mux *http.ServeMux

	// client is the API client being tested.
	client *API

	// server is a test HTTP server used to provide mock API responses.
	server *httptest.Server
)

func setup(opts ...Option) {
	// test server
	mux = http.NewServeMux()
	server = httptest.NewServer(mux)

	// disable rate limits and retries in testing - prepended so any provided value overrides this
	opts = append([]Option{UsingRateLimit(100000), UsingRetryPolicy(0, 0, 0)}, opts...)

	// Cloudflare client configured to use test server
	client, _ = New("api.1377", opts...)
	client.BaseURL = server.URL
}

func teardown() {
	server.Close()
}

func TestRateLimitRetriesExhaustedKeepsTypedError(t *testing.T) {
	setup()
	defer teardown()

	mux.HandleFunc("/devices", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})

	_, err := client.makeRequestContext(context.Background(), http.MethodGet, "/devices", nil)

	var rateLimitErr *RatelimitError
	if assert.Error(t, err) {
		assert.ErrorAs(t, err, &rateLimitErr, "errors.As must reach the typed error once retries are exhausted")
		assert.Equal(t, ErrorTypeRateLimit, rateLimitErr.Type())
		assert.Equal(t, "exceeded available rate limit retries", err.Error(),
			"the message must stay byte-identical for callers matching on text")
	}
}

func TestServerErrorRetriesExhaustedKeepsTypedError(t *testing.T) {
	setup()
	defer teardown()

	mux.HandleFunc("/devices", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	_, err := client.makeRequestContext(context.Background(), http.MethodGet, "/devices", nil)

	var serviceErr *ServiceError
	if assert.Error(t, err) {
		assert.ErrorAs(t, err, &serviceErr, "errors.As must reach the typed error once retries are exhausted")
		assert.Equal(t, "received service unavailable response (HTTP 503), please try again later", err.Error(),
			"the message must stay byte-identical for callers matching on text")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRequestURLHasNoDoubleSlash(t *testing.T) {
	tests := map[string]struct {
		opts []Option
		want string
	}{
		"default base URL":        {nil, "https://api.controld.com/devices/abc"},
		"without trailing slash":  {[]Option{BaseURL("https://example.test")}, "https://example.test/devices/abc"},
		"with trailing slash":     {[]Option{BaseURL("https://example.test/")}, "https://example.test/devices/abc"},
		"with path and separator": {[]Option{BaseURL("https://example.test/v1/")}, "https://example.test/v1/devices/abc"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got string
			api, err := New("token", tt.opts...)
			require.NoError(t, err)
			api.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				got = r.URL.String()
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"body":[],"success":true}`)),
				}, nil
			})}

			_, err = api.DeleteDevice(context.Background(), DeleteDeviceParams{DeviceID: "abc"})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
