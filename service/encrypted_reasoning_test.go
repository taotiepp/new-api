package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAllowEncryptedReasoningRetry(t *testing.T) {
	err := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	err.SetMessage("The encrypted content for item rs_123 could not be verified. Reason: Encrypted content could not be decrypted or parsed.")

	assert.True(t, AllowEncryptedReasoningRetry(true, false, err))
	assert.False(t, AllowEncryptedReasoningRetry(false, false, err))
	assert.False(t, AllowEncryptedReasoningRetry(true, true, err))

	notStored := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	notStored.SetMessage("Item with id 'rs_10d7355c9f9625139770fcdcc352da4e' not found. Items are not persisted when `store` is set to false. Try again with `store` set to true, or remove this item from your input.")
	assert.True(t, AllowEncryptedReasoningRetry(true, false, notStored))
	assert.False(t, AllowEncryptedReasoningRetry(true, true, notStored))

	messageNotStored := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	messageNotStored.SetMessage("Item with id 'msg_123' not found. Items are not persisted when `store` is set to false.")
	assert.False(t, AllowEncryptedReasoningRetry(true, false, messageNotStored))

	other := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	other.SetMessage("invalid request")
	assert.False(t, AllowEncryptedReasoningRetry(true, false, other))

	blocked := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusForbidden,
	)
	blocked.SetMessage("该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session")
	assert.False(t, AllowEncryptedReasoningRetry(true, false, blocked))
	assert.True(t, SessionPolicyBlocked(blocked))
	assert.False(t, SessionPolicyBlocked(err))

	forbidden := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusForbidden,
	)
	forbidden.SetMessage("forbidden")
	assert.False(t, SessionPolicyBlocked(forbidden))

	chineseOnly := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusForbidden,
	)
	chineseOnly.SetMessage("该会话已被网络安全策略屏蔽，请开启新会话")
	assert.False(t, SessionPolicyBlocked(chineseOnly))
}

func TestSessionBindingUnavailable(t *testing.T) {
	unavailable := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)
	unavailable.SetMessage("strict_session_binding_unavailable")
	assert.True(t, SessionBindingUnavailable(unavailable))
	assert.True(t, StaleSessionBoundThinking(unavailable))

	otherStatus := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	otherStatus.SetMessage("strict_session_binding_unavailable")
	assert.False(t, SessionBindingUnavailable(otherStatus))

	otherMessage := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)
	otherMessage.SetMessage("upstream unavailable")
	assert.False(t, SessionBindingUnavailable(otherMessage))
	assert.False(t, SessionBindingUnavailable(nil))

	coded := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)
	coded.SetMessage("upstream unavailable")
	coded.RelayError = types.OpenAIError{Code: "strict_session_binding_unavailable"}
	assert.True(t, SessionBindingUnavailable(coded))

	bodied := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)
	bodied.SetMessage("upstream unavailable")
	bodied.SetUpstreamBody(`{"error":{"code":"strict_session_binding_unavailable"}}`)
	assert.True(t, SessionBindingUnavailable(bodied))
}

func TestInvalidThinkingSignature(t *testing.T) {
	signature := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	signature.SetMessage("messages.31.content.22: Invalid `signature` in `thinking` block")
	assert.True(t, InvalidThinkingSignature(signature))
	assert.True(t, StaleSessionBoundThinking(signature))

	plain := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	plain.SetMessage("messages.1.content.0: Invalid signature in thinking block")
	assert.True(t, InvalidThinkingSignature(plain))

	other := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	other.SetMessage("invalid request")
	assert.False(t, InvalidThinkingSignature(other))
	assert.False(t, StaleSessionBoundThinking(other))

	wrongStatus := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusServiceUnavailable,
	)
	wrongStatus.SetMessage("Invalid `signature` in `thinking` block")
	assert.False(t, InvalidThinkingSignature(wrongStatus))
	assert.False(t, InvalidThinkingSignature(nil))

	bodied := types.NewErrorWithStatusCode(
		assert.AnError,
		types.ErrorCodeBadResponseStatusCode,
		http.StatusBadRequest,
	)
	bodied.SetMessage("bad response status code 400")
	bodied.SetUpstreamBody(`{"type":"error","error":{"type":"invalid_request_error","message":"messages.31.content.22: Invalid ` + "`signature`" + ` in ` + "`thinking`" + ` block"}}`)
	assert.True(t, InvalidThinkingSignature(bodied))
}

func TestStripSessionBoundThinking(t *testing.T) {
	body := []byte(`{
		"thinking":{"type":"enabled","budget_tokens":1024},
		"reasoning":{"effort":"high"},
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","reasoning_content":"secret","reasoning":"secret","content":[
				{"type":"thinking","thinking":"secret","signature":"sig"},
				{"type":"redacted_thinking","data":"cipher"},
				{"type":"text","text":"answer"}
			]},
			{"role":"assistant","content":[{"type":"thinking","thinking":"only"}]}
		],
		"input":[
			{"type":"reasoning","encrypted_content":"cipher","summary":[]},
			{"type":"message","role":"user","content":"next"}
		],
		"contents":[
			{"role":"model","parts":[
				{"text":"hidden","thought":true,"thoughtSignature":"sig"},
				{"text":"visible","thoughtSignature":"sig"}
			]}
		]
	}`)

	parsed := gjson.ParseBytes(StripSessionBoundThinking(body))
	assert.Equal(t, "enabled", parsed.Get("thinking.type").String())
	assert.Equal(t, int64(1024), parsed.Get("thinking.budget_tokens").Int())
	assert.Equal(t, "high", parsed.Get("reasoning.effort").String())
	require.Equal(t, 2, len(parsed.Get("messages").Array()))
	assert.Equal(t, "hi", parsed.Get("messages.0.content").String())
	require.Equal(t, 1, len(parsed.Get("messages.1.content").Array()))
	assert.Equal(t, "text", parsed.Get("messages.1.content.0.type").String())
	assert.Equal(t, "answer", parsed.Get("messages.1.content.0.text").String())
	assert.False(t, parsed.Get("messages.1.reasoning_content").Exists())
	assert.False(t, parsed.Get("messages.1.reasoning").Exists())
	require.Equal(t, 1, len(parsed.Get("input").Array()))
	assert.Equal(t, "message", parsed.Get("input.0.type").String())
	require.Equal(t, 1, len(parsed.Get("contents.0.parts").Array()))
	assert.Equal(t, "visible", parsed.Get("contents.0.parts.0.text").String())
	assert.False(t, parsed.Get("contents.0.parts.0.thoughtSignature").Exists())
}

func TestClearUnavailableSessionBinding(t *testing.T) {
	body := `{
		"model":"claude",
		"previous_response_id":"resp_old",
		"thinking":{"type":"enabled","budget_tokens":1024},
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","content":[
				{"type":"thinking","thinking":"secret","signature":"sig"},
				{"type":"text","text":"answer"}
			]}
		]
	}`
	ctx, info := newSessionRetry(t, body, map[string]string{"session_id": "sess-old"})
	info.Request = &dto.ClaudeRequest{
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: []any{
				map[string]any{"type": "thinking", "thinking": "secret", "signature": "sig"},
				map[string]any{"type": "text", "text": "answer"},
			}},
		},
	}

	ClearUnavailableSessionBinding(ctx, info)

	sessionID := ctx.Request.Header.Get("session_id")
	require.NotEmpty(t, sessionID)
	assert.NotEqual(t, "sess-old", sessionID)
	assert.True(t, info.SessionBindingCleared)
	stored := storedSessionBody(t, ctx)
	assert.False(t, stored.Get("previous_response_id").Exists())
	assert.Equal(t, "enabled", stored.Get("thinking.type").String())
	assert.Equal(t, "answer", stored.Get("messages.1.content.0.text").String())
	assert.False(t, strings.Contains(stored.Raw, "secret"))
	req := info.Request.(*dto.ClaudeRequest)
	require.Len(t, req.Messages, 2)
	assistant, err := common.Marshal(req.Messages[1].Content)
	require.NoError(t, err)
	assert.NotContains(t, string(assistant), "thinking")
	assert.Contains(t, string(assistant), "answer")

	ClearUnavailableSessionBinding(ctx, info)
	assert.Equal(t, sessionID, ctx.Request.Header.Get("session_id"))
}

func TestStripEncryptedReasoningInput(t *testing.T) {
	input := []byte(`[
		{"type":"message","role":"user","content":"hi"},
		{"type":"reasoning","id":"rs_old","encrypted_content":"cipher","summary":[]},
		{"type":"reasoning","id":"rs_keep","encrypted_content":"cipher","summary":[{"type":"summary_text","text":"visible"}]},
		{"type":"function_call","call_id":"call_1","name":"shell","arguments":"{}"}
	]`)

	stripped := StripEncryptedReasoningInput(input)
	parsed := gjson.ParseBytes(stripped)
	require.Equal(t, 2, len(parsed.Array()))
	assert.Equal(t, "message", parsed.Get("0.type").String())
	assert.Equal(t, "function_call", parsed.Get("1.type").String())
	assert.NotContains(t, string(stripped), "rs_")
	assert.Equal(t, `"hi"`, string(StripEncryptedReasoningInput([]byte(`"hi"`))))
}

func TestStripEncryptedReasoningBody(t *testing.T) {
	body := []byte(`{"model":"gpt-5","input":[{"type":"reasoning","encrypted_content":"cipher","summary":[]},{"type":"message","role":"user","content":"hi"}]}`)
	stripped := StripEncryptedReasoningBody(body)
	parsed := gjson.ParseBytes(stripped)
	assert.Equal(t, "gpt-5", parsed.Get("model").String())
	require.Equal(t, 1, len(parsed.Get("input").Array()))
	assert.Equal(t, "message", parsed.Get("input.0.type").String())
}

func TestReplaceEffectiveSession(t *testing.T) {
	const body = `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-old","input":"hi"}`

	t.Run("session header wins and previous response id is removed", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, map[string]string{
			"session_id":        "sess-old",
			"session-id":        "sess-old-hyphen",
			"conversation_id":   "conv-old",
			"X-Session-Id":      "affinity-old",
			"X-Conversation-ID": "xconv-old",
		})
		ReplaceEffectiveSession(ctx, info)

		sessionID := ctx.Request.Header.Get("session_id")
		sessionHyphen := ctx.Request.Header.Get("session-id")
		require.NotEmpty(t, sessionID)
		assert.NotEqual(t, "sess-old", sessionID)
		assert.Equal(t, sessionID, sessionHyphen)
		assert.Equal(t, sessionID, info.RequestHeaders["Session_id"])
		assert.Equal(t, "conv-old", ctx.Request.Header.Get("conversation_id"))
		assert.Equal(t, "affinity-old", ctx.Request.Header.Get("X-Session-Id"))
		assert.Equal(t, "xconv-old", ctx.Request.Header.Get("X-Conversation-ID"))

		stored := storedSessionBody(t, ctx)
		assert.False(t, stored.Get("previous_response_id").Exists())
		assert.Equal(t, "cache-old", stored.Get("prompt_cache_key").String())
		assert.Equal(t, "hi", stored.Get("input").String())
		assert.Empty(t, info.Request.(*dto.OpenAIResponsesRequest).PreviousResponseID)
		assert.Equal(t, "cache-old", gjson.ParseBytes(info.Request.(*dto.OpenAIResponsesRequest).PromptCacheKey).String())
	})

	t.Run("conversation header is next", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, map[string]string{
			"conversation_id":    "conv-old",
			"X-Session-Affinity": "affinity-old",
		})
		ReplaceEffectiveSession(ctx, info)

		next := ctx.Request.Header.Get("conversation_id")
		assert.NotEqual(t, "conv-old", next)
		assert.Equal(t, next, info.RequestHeaders["Conversation_id"])
		assert.Equal(t, "affinity-old", ctx.Request.Header.Get("X-Session-Affinity"))
		assert.Equal(t, "cache-old", storedSessionBody(t, ctx).Get("prompt_cache_key").String())
	})

	t.Run("affinity headers change together", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, map[string]string{
			"X-Session-Affinity": "affinity-old",
			"X-OpenCode-Session": "opencode-old",
			"X-Conversation-ID":  "xconv-old",
		})
		ReplaceEffectiveSession(ctx, info)

		affinity := ctx.Request.Header.Get("X-Session-Affinity")
		openCode := ctx.Request.Header.Get("X-OpenCode-Session")
		require.NotEmpty(t, affinity)
		assert.NotEqual(t, "affinity-old", affinity)
		assert.Equal(t, affinity, openCode)
		assert.Equal(t, "xconv-old", ctx.Request.Header.Get("X-Conversation-ID"))
		assert.Equal(t, "cache-old", storedSessionBody(t, ctx).Get("prompt_cache_key").String())
		assert.Equal(t, affinity, info.RequestHeaders["X-Session-Affinity"])
		assert.Equal(t, affinity, info.RequestHeaders["X-Opencode-Session"])
	})

	t.Run("x conversation id is used when no earlier header exists", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, map[string]string{
			"X-Conversation-ID": "xconv-old",
		})
		ReplaceEffectiveSession(ctx, info)

		next := ctx.Request.Header.Get("X-Conversation-ID")
		assert.NotEqual(t, "xconv-old", next)
		assert.Equal(t, "cache-old", storedSessionBody(t, ctx).Get("prompt_cache_key").String())
		assert.Equal(t, next, info.RequestHeaders["X-Conversation-Id"])
	})

	t.Run("prompt cache key changes only when no session header exists", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, nil)
		ReplaceEffectiveSession(ctx, info)

		stored := storedSessionBody(t, ctx)
		next := stored.Get("prompt_cache_key").String()
		assert.NotEqual(t, "cache-old", next)
		assert.False(t, stored.Get("previous_response_id").Exists())
		assert.Equal(t, next, gjson.ParseBytes(info.Request.(*dto.OpenAIResponsesRequest).PromptCacheKey).String())
		assert.Empty(t, info.Request.(*dto.OpenAIResponsesRequest).PreviousResponseID)
	})

	t.Run("runtime header override is the field in effect", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, map[string]string{
			"X-Conversation-ID": "xconv-old",
		})
		info.UseRuntimeHeadersOverride = true
		info.RuntimeHeadersOverride = map[string]any{
			"session_id": "override-old",
		}
		ReplaceEffectiveSession(ctx, info)

		next, ok := info.RuntimeHeadersOverride["session_id"].(string)
		require.True(t, ok)
		assert.NotEqual(t, "override-old", next)
		assert.Equal(t, "xconv-old", ctx.Request.Header.Get("X-Conversation-ID"))
		assert.Equal(t, "cache-old", storedSessionBody(t, ctx).Get("prompt_cache_key").String())
		assert.False(t, storedSessionBody(t, ctx).Get("previous_response_id").Exists())
	})

	t.Run("compaction request drops previous response id with the cache key", func(t *testing.T) {
		ctx, info := newSessionRetry(t, body, nil)
		info.Request = &dto.OpenAIResponsesCompactionRequest{
			PreviousResponseID: "resp_old",
			PromptCacheKey:     json.RawMessage(`"cache-old"`),
		}
		ReplaceEffectiveSession(ctx, info)

		req := info.Request.(*dto.OpenAIResponsesCompactionRequest)
		assert.Empty(t, req.PreviousResponseID)
		assert.Equal(t, storedSessionBody(t, ctx).Get("prompt_cache_key").String(), gjson.ParseBytes(req.PromptCacheKey).String())
		assert.NotEqual(t, "cache-old", gjson.ParseBytes(req.PromptCacheKey).String())
	})
}

func TestRotateBlockedSession(t *testing.T) {
	require.NoError(t, blockedSessionCache().Purge())
	t.Cleanup(func() {
		require.NoError(t, blockedSessionCache().Purge())
	})

	const userID = 42
	headers := map[string]string{
		"session_id":         "sess-old",
		"conversation_id":    "conv-old",
		"X-Session-Affinity": "affinity-old",
		"X-Conversation-ID":  "xconv-old",
	}
	ctx, info := newSessionRetry(t, `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-old","input":"hi"}`, headers)
	ctx.Set("id", userID)
	RotateBlockedSession(ctx, info)

	replacement := ctx.Request.Header.Get("session_id")
	require.NotEmpty(t, replacement)
	assert.NotEqual(t, "sess-old", replacement)
	assert.Equal(t, replacement, ctx.Request.Header.Get("conversation_id"))
	assert.Equal(t, replacement, ctx.Request.Header.Get("X-Session-Affinity"))
	assert.Equal(t, replacement, ctx.Request.Header.Get("X-Conversation-ID"))
	assert.Equal(t, replacement, info.RequestHeaders["Session_id"])
	assert.Equal(t, replacement, info.RequestHeaders["Conversation_id"])
	stored := storedSessionBody(t, ctx)
	assert.False(t, stored.Get("previous_response_id").Exists())
	assert.Equal(t, replacement, stored.Get("prompt_cache_key").String())
	assert.Equal(t, replacement, gjson.ParseBytes(info.Request.(*dto.OpenAIResponsesRequest).PromptCacheKey).String())
	assert.Empty(t, info.Request.(*dto.OpenAIResponsesRequest).PreviousResponseID)
	assert.True(t, info.BlockedSessionRewritten)
	assert.True(t, info.RetryWithoutEncryptedContent)

	nextCtx, nextInfo := newSessionRetry(t, `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-old","input":"hi"}`, headers)
	nextCtx.Set("id", userID)
	PrepareBlockedSessionRetry(nextCtx, nextInfo)
	assert.Equal(t, replacement, nextCtx.Request.Header.Get("session_id"))
	assert.Equal(t, replacement, nextCtx.Request.Header.Get("conversation_id"))
	assert.Equal(t, replacement, nextCtx.Request.Header.Get("X-Session-Affinity"))
	assert.Equal(t, replacement, storedSessionBody(t, nextCtx).Get("prompt_cache_key").String())
	assert.False(t, storedSessionBody(t, nextCtx).Get("previous_response_id").Exists())
	assert.True(t, nextInfo.BlockedSessionRewritten)
	assert.False(t, nextInfo.BlockedSessionExhausted)

	NoteBlockedSession(nextCtx, nextInfo)
	assert.True(t, nextInfo.BlockedSessionExhausted)

	againCtx, againInfo := newSessionRetry(t, `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-old","input":"hi"}`, headers)
	againCtx.Set("id", userID)
	PrepareBlockedSessionRetry(againCtx, againInfo)
	assert.Equal(t, "sess-old", againCtx.Request.Header.Get("session_id"))
	assert.Equal(t, "cache-old", storedSessionBody(t, againCtx).Get("prompt_cache_key").String())
	assert.True(t, againInfo.BlockedSessionExhausted)
	assert.False(t, againInfo.BlockedSessionRewritten)

	otherCtx, otherInfo := newSessionRetry(t, `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-old","input":"hi"}`, headers)
	otherCtx.Set("id", userID+1)
	PrepareBlockedSessionRetry(otherCtx, otherInfo)
	assert.False(t, otherInfo.BlockedSessionExhausted)
	assert.False(t, otherInfo.BlockedSessionRewritten)
	assert.Equal(t, "sess-old", otherCtx.Request.Header.Get("session_id"))

	notedCtx, notedInfo := newSessionRetry(t, `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-noted","input":"hi"}`, map[string]string{
		"session_id": "sess-noted",
	})
	notedInfo.Request.(*dto.OpenAIResponsesRequest).PromptCacheKey = json.RawMessage(`"cache-noted"`)
	notedCtx.Set("id", userID+2)
	NoteBlockedSession(notedCtx, notedInfo)
	assert.Equal(t, "sess-noted", notedCtx.Request.Header.Get("session_id"))
	followCtx, followInfo := newSessionRetry(t, `{"model":"gpt-5","previous_response_id":"resp_old","prompt_cache_key":"cache-noted","input":"hi"}`, map[string]string{
		"session_id": "sess-noted",
	})
	followInfo.Request.(*dto.OpenAIResponsesRequest).PromptCacheKey = json.RawMessage(`"cache-noted"`)
	followCtx.Set("id", userID+2)
	PrepareBlockedSessionRetry(followCtx, followInfo)
	notedReplacement := followCtx.Request.Header.Get("session_id")
	require.NotEmpty(t, notedReplacement)
	assert.NotEqual(t, "sess-noted", notedReplacement)
	assert.Equal(t, notedReplacement, storedSessionBody(t, followCtx).Get("prompt_cache_key").String())
	assert.True(t, followInfo.BlockedSessionRewritten)
}

func newSessionRetry(t *testing.T, body string, headers map[string]string) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	for key, value := range headers {
		ctx.Request.Header.Set(key, value)
	}
	storage, err := common.CreateBodyStorage([]byte(body))
	require.NoError(t, err)
	ctx.Set(common.KeyBodyStorage, storage)
	cloned := make(map[string]string, len(ctx.Request.Header))
	for key := range ctx.Request.Header {
		cloned[key] = ctx.Request.Header.Get(key)
	}
	return ctx, &relaycommon.RelayInfo{
		RequestHeaders: cloned,
		Request: &dto.OpenAIResponsesRequest{
			PreviousResponseID: "resp_old",
			PromptCacheKey:     json.RawMessage(`"cache-old"`),
		},
	}
}

func storedSessionBody(t *testing.T, ctx *gin.Context) gjson.Result {
	t.Helper()
	storage, err := common.GetBodyStorage(ctx)
	require.NoError(t, err)
	raw, err := storage.Bytes()
	require.NoError(t, err)
	return gjson.ParseBytes(raw)
}
