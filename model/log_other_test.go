package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogOtherScopesAndMerges(t *testing.T) {
	var other LogOther

	assert.True(t, other.SetPublic("request_path", "/v1/chat/completions"))
	other.MergePublic(map[string]any{
		"zero": 0,
	})
	assert.True(t, other.SetAdmin("use_channel", []string{"channel-a"}))
	other.MergeAdmin(map[string]any{
		"rejected": false,
	})
	assert.True(t, other.SetRoot("upstream_request_id", "upstream-private"))
	other.MergeRoot(map[string]any{
		"generation": 0,
	})
	assert.True(t, other.SetAudit("method", "POST"))
	other.MergeAudit(map[string]any{
		"success": false,
	})

	require.JSONEq(t, `{
		"request_path": "/v1/chat/completions",
		"zero": 0,
		"admin_info": {
			"use_channel": ["channel-a"],
			"rejected": false
		},
		"root_info": {
			"upstream_request_id": "upstream-private",
			"generation": 0
		},
		"audit_info": {
			"method": "POST",
			"success": false
		}
	}`, other.JSONString())
}

func TestStreamFailureEndReason(t *testing.T) {
	timeoutLog := NewLogOther()
	timeoutLog.SetPublic("stream_status", map[string]any{"status": "error", "end_reason": "timeout"})
	assert.Equal(t, "timeout", streamFailureEndReason(timeoutLog))

	clientGoneLog := NewLogOther()
	clientGoneLog.SetPublic("stream_status", map[string]any{"status": "error", "end_reason": "client_gone"})
	assert.Equal(t, "client_gone", streamFailureEndReason(clientGoneLog))

	normalLog := NewLogOther()
	normalLog.SetPublic("stream_status", map[string]any{"status": "ok", "end_reason": "eof"})
	assert.Empty(t, streamFailureEndReason(normalLog))
	assert.Empty(t, streamFailureEndReason(nil))
}

func TestClientClosedRequestLogUses499(t *testing.T) {
	other := NewLogOther()
	other.SetPublic("stream_status", map[string]any{"status": "error", "end_reason": "client_gone"})

	logType, content := applyStreamEndLog("output tokens", other)

	assert.Equal(t, LogTypeError, logType)
	assert.Equal(t, "status_code=499, client closed request, output tokens", content)
	assert.Equal(t, statusClientClosedRequest, other.public["status_code"])
}

func TestStreamTimeoutLogIsNotClientClosed(t *testing.T) {
	other := NewLogOther()
	other.SetPublic("stream_status", map[string]any{"status": "error", "end_reason": "timeout"})

	logType, content := applyStreamEndLog("", other)

	assert.Equal(t, LogTypeError, logType)
	assert.Equal(t, "stream ended: reason=timeout", content)
	_, ok := other.public["status_code"]
	assert.False(t, ok)
}

func TestLogOtherRejectsSensitivePublicFields(t *testing.T) {
	other := NewLogOther()

	for _, key := range []string{
		"admin_info",
		"root_info",
		"audit_info",
		"channel_id",
		"channel_name",
		"channel_type",
		"reject_reason",
	} {
		assert.False(t, other.SetPublic(key, "must-not-leak"), key)
	}
	other.MergePublic(map[string]any{
		"request_path": "/v1/responses",
		"channel_name": "still-must-not-leak",
		"admin_info":   map[string]any{"secret": true},
	})

	require.JSONEq(t, `{"request_path":"/v1/responses"}`, other.JSONString())
	require.JSONEq(t, `{}`, NewLogOther().JSONString())
}

func TestLogOtherJSONStringDoesNotMutateReceiver(t *testing.T) {
	other := NewLogOther()
	require.True(t, other.SetPublic("request_path", "/v1/chat/completions"))
	require.True(t, other.SetAdmin("rejected", false))

	before := other.Snapshot()
	first := other.JSONString()
	after := other.Snapshot()
	second := other.JSONString()

	require.Equal(t, before, after)
	require.Equal(t, first, second)
}
