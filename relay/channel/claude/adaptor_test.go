package claude

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertClaudeRequestTreatsZeroMaxTokensAsUnset(t *testing.T) {
	zero := uint(0)
	req := &dto.ClaudeRequest{
		Model:     "claude-sonnet-4-5",
		MaxTokens: &zero,
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-sonnet-4-5",
		},
	}

	out, err := (&Adaptor{}).ConvertClaudeRequest(nil, info, req)
	require.NoError(t, err)
	converted, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok)
	require.NotNil(t, converted.MaxTokens)
	assert.Equal(t, uint(model_setting.GetClaudeSettings().GetDefaultMaxTokens(req.Model)), *converted.MaxTokens)
}

func TestConvertClaudeRequestPreservesNativeClaudeCodeThinking(t *testing.T) {
	budget := 10000
	maxTokens := uint(20000)
	temperature := 0.7
	topP := 0.9
	req := &dto.ClaudeRequest{
		Model:        "claude-opus-4-8",
		MaxTokens:    &maxTokens,
		Temperature:  &temperature,
		TopP:         &topP,
		Thinking:     &dto.Thinking{Type: "enabled", BudgetTokens: &budget},
		OutputConfig: []byte(`{"effort":"high"}`),
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: req.Model,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: req.Model,
		},
	}

	out, err := (&Adaptor{}).ConvertClaudeRequest(nil, info, req)
	require.NoError(t, err)
	converted, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok)
	require.NotNil(t, converted.Thinking)
	assert.Equal(t, "enabled", converted.Thinking.Type)
	require.NotNil(t, converted.Thinking.BudgetTokens)
	assert.Equal(t, budget, *converted.Thinking.BudgetTokens)
	assert.Equal(t, temperature, *converted.Temperature)
	assert.Equal(t, topP, *converted.TopP)
	assert.JSONEq(t, `{"effort":"high"}`, string(converted.OutputConfig))
	assert.Empty(t, info.ConversionDiagnostics())
}

func TestConvertClaudeRequestZeroMaxTokensStillRaisesThinkingBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	zero := uint(0)
	original := &dto.ClaudeRequest{
		Model:     "claude-3-7-sonnet-thinking",
		MaxTokens: &zero,
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-3-7-sonnet-thinking",
		Request:         original,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-3-7-sonnet-thinking",
		},
	}
	outbound, err := common.DeepCopy(original)
	require.NoError(t, err)
	require.NoError(t, helper.ModelMappedHelper(c, info, outbound))
	err = helper.ApplyReasoningModelSuffix(nil, info, outbound)
	require.NoError(t, err)

	out, err := (&Adaptor{}).ConvertClaudeRequest(nil, info, outbound)
	require.NoError(t, err)
	converted, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok)
	assert.Equal(t, "claude-3-7-sonnet", converted.Model)
	require.NotNil(t, converted.Thinking)
	require.NotNil(t, converted.MaxTokens)
	assert.Greater(t, *converted.MaxTokens, uint(1024))
}

func TestConvertClaudeRequestDoesNotOverwriteTrimmedUpstreamModelName(t *testing.T) {
	req := &dto.ClaudeRequest{
		Model: "claude-3-7-sonnet-thinking",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-3-7-sonnet",
		},
	}

	_, err := (&Adaptor{}).ConvertClaudeRequest(nil, info, req)
	require.NoError(t, err)
	assert.Equal(t, "claude-3-7-sonnet", info.UpstreamModelName)
}

func geminiToClaudeInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: "claude-3-7-sonnet",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-3-7-sonnet",
		},
	}
}

func TestConvertGeminiRequestMapsSystemInstructionToolsAndMultimodal(t *testing.T) {
	req := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{
				Role: "user",
				Parts: []dto.GeminiPart{
					{Text: "What is in this image?"},
					{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "aGVsbG8="}},
				},
			},
		},
		SystemInstructions: &dto.GeminiChatContent{
			Parts: []dto.GeminiPart{{Text: "You are a helpful assistant."}},
		},
	}
	req.SetTools([]dto.GeminiChatTool{
		{
			FunctionDeclarations: []dto.FunctionRequest{
				{
					Name:        "lookup",
					Description: "Lookup data",
					Parameters: map[string]any{
						"type":       "object",
						"properties": map[string]any{"q": map[string]any{"type": "string"}},
					},
				},
			},
		},
	})

	out, err := (&Adaptor{}).ConvertGeminiRequest(nil, geminiToClaudeInfo(), req)
	require.NoError(t, err)
	converted, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok)

	system := converted.ParseSystem()
	require.NotEmpty(t, system)
	assert.Contains(t, system[0].GetText(), "You are a helpful assistant.")
	require.NotEmpty(t, converted.Messages)
	assert.Equal(t, "user", converted.Messages[0].Role)

	blocks, parseErr := converted.Messages[0].ParseContent()
	require.NoError(t, parseErr)
	var foundImage bool
	for _, block := range blocks {
		if block.Type == "image" || (block.Source != nil && block.Source.Type == "base64") {
			foundImage = true
			break
		}
	}
	assert.True(t, foundImage)

	require.NotNil(t, converted.Tools)
	tools, err := common.Marshal(converted.Tools)
	require.NoError(t, err)
	assert.Contains(t, string(tools), `"lookup"`)
	require.NotNil(t, converted.MaxTokens)
	assert.Greater(t, *converted.MaxTokens, uint(0))
}

func TestConvertGeminiRequestThinkingConfigUsesReasoningIntent(t *testing.T) {
	budget := 1024
	maxTokens := uint(4096)
	req := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{Role: "user", Parts: []dto.GeminiPart{{Text: "think"}}},
		},
		GenerationConfig: dto.GeminiChatGenerationConfig{
			MaxOutputTokens: &maxTokens,
			ThinkingConfig:  &dto.GeminiThinkingConfig{ThinkingBudget: &budget},
		},
	}

	out, err := (&Adaptor{}).ConvertGeminiRequest(nil, geminiToClaudeInfo(), req)
	require.NoError(t, err)
	converted, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok)
	require.NotNil(t, converted.Thinking)
	assert.Equal(t, "enabled", converted.Thinking.Type)
	require.NotNil(t, converted.Thinking.BudgetTokens)
	assert.Equal(t, 1024, *converted.Thinking.BudgetTokens)
}

func TestConvertGeminiRequestNilRequest(t *testing.T) {
	_, err := (&Adaptor{}).ConvertGeminiRequest(nil, geminiToClaudeInfo(), nil)
	require.Error(t, err)
}

func TestClaudeCodeCompatHeadersAndURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const channelID = 900101
	claudeCodeVersionCache.Delete(channelID)
	t.Cleanup(func() { claudeCodeVersionCache.Delete(channelID) })

	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-sonnet-4-5",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:      channelID,
			ChannelBaseUrl: "https://sub2api.example.com",
			ApiKey:         "sk-test",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ClaudeCodeCompat: true,
			},
		},
	}

	adaptor := &Adaptor{}
	reqURL, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://sub2api.example.com/v1/messages?beta=true", reqURL)

	// 1. Native Claude Code request: passthrough headers and learn higher version.
	nativeCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	nativeCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	nativeCtx.Request.Header.Set("User-Agent", "claude-cli/2.1.90 (external, cli)")
	nativeCtx.Request.Header.Set("X-App", "cli")
	nativeCtx.Request.Header.Set("X-Stainless-Runtime", "node")
	nativeCtx.Request.Header.Set("X-Stainless-OS", "Linux")
	nativeCtx.Request.Header.Set("X-Claude-Code-Session-Id", "sess-123")
	nativeCtx.Request.Header.Set("anthropic-beta", "claude-code-20250219")

	nativeHeaders := make(http.Header)
	require.NoError(t, adaptor.SetupRequestHeader(nativeCtx, &nativeHeaders, info))
	assert.Equal(t, "claude-cli/2.1.90 (external, cli)", nativeHeaders.Get("User-Agent"))
	assert.Equal(t, "cli", nativeHeaders.Get("X-App"))
	assert.Equal(t, "node", nativeHeaders.Get("X-Stainless-Runtime"))
	assert.Equal(t, "Linux", nativeHeaders.Get("X-Stainless-OS"))
	assert.Equal(t, "sess-123", nativeHeaders.Get("X-Claude-Code-Session-Id"))
	assert.Equal(t, "claude-code-20250219", nativeHeaders.Get("anthropic-beta"))

	// 2. Implausible synthetic version must not poison version cache.
	poisonCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	poisonCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	poisonCtx.Request.Header.Set("User-Agent", "claude-cli/999.0.0-local")
	assert.False(t, IsNativeClaudeCodeRequest(poisonCtx))

	// 3. Generic client: mimicked with learned version 2.1.90 and full Stainless headers.
	genericCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	genericCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	genericCtx.Request.Header.Set("User-Agent", "OpenAI/JS 4.0.0")
	genericCtx.Request.Header.Set("anthropic-beta", "prompt-caching-2024-07-31")

	genericHeaders := make(http.Header)
	require.NoError(t, adaptor.SetupRequestHeader(genericCtx, &genericHeaders, info))
	assert.Equal(t, "claude-cli/2.1.90 (external, cli)", genericHeaders.Get("User-Agent"))
	assert.Equal(t, "cli", genericHeaders.Get("X-App"))
	assert.Equal(t, "js", genericHeaders.Get("X-Stainless-Lang"))
	assert.Equal(t, "node", genericHeaders.Get("X-Stainless-Runtime"))
	assert.NotEmpty(t, genericHeaders.Get("X-Client-Request-Id"))
	assert.Contains(t, genericHeaders.Get("anthropic-beta"), "prompt-caching-2024-07-31")
	assert.Contains(t, genericHeaders.Get("anthropic-beta"), "claude-code-20250219")
}

func TestClaudeCodeCompatBodyMimicryAndIdempotency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	ctx.Request.Header.Set("User-Agent", "custom-client/1.0")

	info := &relaycommon.RelayInfo{
		UserId:          42,
		TokenId:         7,
		OriginModelName: "claude-sonnet-4-5",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:         900102,
			UpstreamModelName: "claude-sonnet-4-5",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ClaudeCodeCompat: true,
			},
		},
	}

	req := &dto.ClaudeRequest{
		Model:  "claude-sonnet-4-5",
		System: "Be concise.",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "Explain how TCP handshake works in detail."},
		},
	}

	out, err := (&Adaptor{}).ConvertClaudeRequest(ctx, info, req)
	require.NoError(t, err)
	converted, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok)

	blocks := converted.ParseSystem()
	require.Len(t, blocks, 3)
	assert.Contains(t, blocks[0].GetText(), "x-anthropic-billing-header: cc_version=")
	assert.Contains(t, blocks[0].GetText(), "cc_entrypoint=cli; cch=")
	assert.Equal(t, claudeCodeSystemIdentity, blocks[1].GetText())
	assert.Equal(t, "Be concise.", blocks[2].GetText())

	var meta map[string]string
	require.NoError(t, common.Unmarshal(converted.Metadata, &meta))
	assert.Regexp(t, `^user_[0-9a-f]{64}_account_[0-9a-f-]{36}_session_[0-9a-f-]{36}$`, meta["user_id"])

	// Re-applying must be idempotent and preserve existing billing header and user_id.
	existingUserID := meta["user_id"]
	existingBilling := blocks[0].GetText()
	applyClaudeCodeBodyCompat(ctx, info, converted)
	blocksAfter := converted.ParseSystem()
	require.Len(t, blocksAfter, 3)
	assert.Equal(t, existingBilling, blocksAfter[0].GetText())
	var metaAfter map[string]string
	require.NoError(t, common.Unmarshal(converted.Metadata, &metaAfter))
	assert.Equal(t, existingUserID, metaAfter["user_id"])
}
