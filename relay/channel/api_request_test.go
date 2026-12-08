package channel

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTaskAPIRequestInheritsClientCancellation(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	requestContext, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(requestContext)

	upstream, err := newTaskAPIRequest(c, "https://provider.example/tasks", nil)
	require.NoError(t, err)
	cancel()

	require.ErrorIs(t, upstream.Context().Err(), context.Canceled)
}

func TestProcessHeaderOverride_ChannelTestSkipsPassthroughRules(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Empty(t, headers)
}

func TestProcessHeaderOverride_ChannelTestSkipsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	_, ok := headers["x-upstream-trace"]
	require.False(t, ok)
}

func TestProcessHeaderOverride_NonTestKeepsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-upstream-trace"])
}

func TestProcessHeaderOverride_RuntimeOverrideIsFinalHeaderMap(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		IsChannelTest:             false,
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]any{
			"x-static":  "runtime-value",
			"x-runtime": "runtime-only",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
				"X-Legacy": "legacy-only",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "runtime-value", headers["x-static"])
	require.Equal(t, "runtime-only", headers["x-runtime"])
	_, exists := headers["x-legacy"]
	require.False(t, exists)
}

func TestProcessHeaderOverride_PassthroughSkipsAcceptEncoding(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")
	ctx.Request.Header.Set("Accept-Encoding", "gzip")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-trace-id"])

	_, hasAcceptEncoding := headers["accept-encoding"]
	require.False(t, hasAcceptEncoding)
}

func TestProcessHeaderOverride_PassHeadersTemplateSetsRuntimeHeaders(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Originator", "Codex CLI")
	ctx.Request.Header.Set("Session_id", "sess-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		RequestHeaders: map[string]string{
			"Originator": "Codex CLI",
			"Session_id": "sess-123",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{
						"mode":  "pass_headers",
						"value": []any{"Originator", "Session_id", "X-Codex-Beta-Features"},
					},
				},
			},
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-4.1"}`), info)
	require.NoError(t, err)
	require.True(t, info.UseRuntimeHeadersOverride)
	require.Equal(t, "Codex CLI", info.RuntimeHeadersOverride["originator"])
	require.Equal(t, "sess-123", info.RuntimeHeadersOverride["session_id"])
	_, exists := info.RuntimeHeadersOverride["x-codex-beta-features"]
	require.False(t, exists)
	require.Equal(t, "legacy-value", info.RuntimeHeadersOverride["x-static"])

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "Codex CLI", headers["originator"])
	require.Equal(t, "sess-123", headers["session_id"])
	_, exists = headers["x-codex-beta-features"]
	require.False(t, exists)

	upstreamReq := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil)
	applyHeaderOverrideToRequest(upstreamReq, headers)
	require.Equal(t, "Codex CLI", upstreamReq.Header.Get("Originator"))
	require.Equal(t, "sess-123", upstreamReq.Header.Get("Session_id"))
	require.Empty(t, upstreamReq.Header.Get("X-Codex-Beta-Features"))
}

func repetitiveJSONOverGzipMin() []byte {
	chunk := `{"role":"user","content":"hello"}`
	return []byte(strings.Repeat(chunk, gzipRequestMinBytes/len(chunk)+8))
}

func TestApplyGzipRequestBodyCompressesRepetitiveJSON(t *testing.T) {
	t.Parallel()

	original := repetitiveJSONOverGzipMin()
	req := httptest.NewRequest(http.MethodPost, "https://example.com/v1/chat/completions", bytes.NewReader(original))
	req.Header.Set("Content-Length", "999")

	stats, err := applyGzipRequestBody(req, false)
	require.NoError(t, err)
	require.True(t, stats.used)
	require.Equal(t, len(original), stats.originalBytes)
	require.Equal(t, int(req.ContentLength), stats.compressedBytes)
	require.Equal(t, "gzip", req.Header.Get("Content-Encoding"))
	require.Empty(t, req.Header.Get("Content-Length"))
	require.Less(t, req.ContentLength, int64(len(original)))

	compressed, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	assert.Len(t, compressed, int(req.ContentLength))

	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, original, decoded)

	replay, err := req.GetBody()
	require.NoError(t, err)
	replayed, err := io.ReadAll(replay)
	require.NoError(t, err)
	assert.Equal(t, compressed, replayed)
}

func TestApplyGzipRequestBodyKeepsSmallerPlainBody(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodPost, "https://example.com/v1/chat/completions", bytes.NewReader([]byte("hi")))
	stats, err := applyGzipRequestBody(req, false)
	require.NoError(t, err)
	require.False(t, stats.used)
	require.Equal(t, 2, stats.originalBytes)
	require.False(t, stats.hasCompressedBytes)
	require.Empty(t, req.Header.Get("Content-Encoding"))

	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	assert.Equal(t, "hi", string(body))
	assert.EqualValues(t, 2, req.ContentLength)
}

func TestApplyGzipRequestBodySkipsCompressibleBodyBelowThreshold(t *testing.T) {
	t.Parallel()

	original := []byte(strings.Repeat(`{"role":"user","content":"hello"}`, 40))
	require.Less(t, len(original), gzipRequestMinBytes)
	req := httptest.NewRequest(http.MethodPost, "https://example.com/v1/chat/completions", bytes.NewReader(original))

	stats, err := applyGzipRequestBody(req, false)
	require.NoError(t, err)
	require.False(t, stats.used)
	require.Equal(t, len(original), stats.originalBytes)
	require.False(t, stats.hasCompressedBytes)
	require.Empty(t, req.Header.Get("Content-Encoding"))

	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	assert.Equal(t, original, body)
}

func TestApplyGzipRequestBodyForceCompressesSmallPayload(t *testing.T) {
	t.Parallel()

	original := []byte("hi")
	req := httptest.NewRequest(http.MethodPost, "https://example.com/v1/chat/completions", bytes.NewReader(original))

	stats, err := applyGzipRequestBody(req, true)
	require.NoError(t, err)
	require.True(t, stats.used)
	require.Equal(t, len(original), stats.originalBytes)
	require.Equal(t, int(req.ContentLength), stats.compressedBytes)
	require.Equal(t, "gzip", req.Header.Get("Content-Encoding"))
	require.Greater(t, req.ContentLength, int64(len(original)))

	compressed, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, original, decoded)
}

func TestApplyGzipRequestBodySkipsEncodedAndGet(t *testing.T) {
	t.Parallel()

	encoded := httptest.NewRequest(http.MethodPost, "https://example.com/v1/chat/completions", bytes.NewReader([]byte("already")))
	encoded.Header.Set("Content-Encoding", "gzip")
	_, err := applyGzipRequestBody(encoded, false)
	require.NoError(t, err)
	body, err := io.ReadAll(encoded.Body)
	require.NoError(t, err)
	assert.Equal(t, "already", string(body))

	getReq := httptest.NewRequest(http.MethodGet, "https://example.com/v1/models", bytes.NewReader([]byte(strings.Repeat("x", 200))))
	_, err = applyGzipRequestBody(getReq, false)
	require.NoError(t, err)
	require.Empty(t, getReq.Header.Get("Content-Encoding"))
}

func TestDoRequestGzipRequestBodySendsCompressedPayload(t *testing.T) {
	service.InitHttpClient()
	gin.SetMode(gin.TestMode)

	original := repetitiveJSONOverGzipMin()
	type received struct {
		encoding string
		body     []byte
	}
	receivedCh := make(chan received, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			body = nil
		}
		receivedCh <- received{encoding: r.Header.Get("Content-Encoding"), body: body}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req, err := http.NewRequest(http.MethodPost, upstream.URL, bytes.NewReader(original))
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{GzipRequestBody: true},
		},
	}

	resp, err := doRequest(ctx, req, info)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	got := <-receivedCh
	assert.Equal(t, "gzip", got.encoding)
	reader, err := gzip.NewReader(bytes.NewReader(got.body))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, original, decoded)
	require.NotNil(t, info.GzipRequest)
	assert.True(t, info.GzipRequest.Used)
	assert.Equal(t, len(original), info.GzipRequest.OriginalBytes)
	assert.Equal(t, len(got.body), info.GzipRequest.CompressedBytes)
}
