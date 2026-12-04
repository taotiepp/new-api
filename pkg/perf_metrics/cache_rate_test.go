package perfmetrics

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCacheRateTokens(t *testing.T) {
	tests := []struct {
		name           string
		prompt         int
		input          int
		cacheRead      int
		cacheWrite     int
		claudeSemantic bool
		wantInput      int64
		wantCache      int64
	}{
		{name: "openai total includes cache", prompt: 1000, cacheRead: 250, wantInput: 1000, wantCache: 250},
		{name: "openai explicit input total", prompt: 1000, input: 1000, cacheRead: 250, wantInput: 1000, wantCache: 250},
		{name: "claude input excludes cache", prompt: 700, cacheRead: 250, cacheWrite: 50, claudeSemantic: true, wantInput: 1000, wantCache: 250},
		{name: "claude normalized input is already complete", prompt: 700, input: 1000, cacheRead: 250, cacheWrite: 50, claudeSemantic: true, wantInput: 1000, wantCache: 250},
		{name: "cache larger than prompt stays within the total", prompt: 10, cacheRead: 40, wantInput: 40, wantCache: 40},
		{name: "negative counts are ignored", prompt: -5, cacheRead: -2, cacheWrite: -3, claudeSemantic: true, wantInput: 0, wantCache: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input, cache := CacheRateTokens(tc.prompt, tc.input, tc.cacheRead, tc.cacheWrite, tc.claudeSemantic)
			assert.Equal(t, tc.wantInput, input)
			assert.Equal(t, tc.wantCache, cache)
		})
	}
}

func TestBuildQueryResultCacheRateWeightsTokens(t *testing.T) {
	merged := map[bucketKey]counters{
		{model: "gpt", group: "default", bucketTs: 10}: {requestCount: 1, inputTokens: 100, cacheTokens: 25},
		{model: "gpt", group: "default", bucketTs: 20}: {requestCount: 1, inputTokens: 300, cacheTokens: 0},
		{model: "gpt", group: "vip", bucketTs: 10}:     {requestCount: 1},
	}
	result := buildQueryResult("gpt", merged)
	require.Len(t, result.Groups, 2)

	byGroup := map[string]GroupResult{}
	for _, group := range result.Groups {
		byGroup[group.Group] = group
	}
	assert.InDelta(t, 6.25, byGroup["default"].CacheRate, 0.001)
	assert.Equal(t, int64(400), byGroup["default"].InputTokens)
	assert.Equal(t, int64(25), byGroup["default"].CacheTokens)
	assert.Zero(t, byGroup["vip"].CacheRate)
	assert.Zero(t, byGroup["vip"].InputTokens)
	require.Len(t, byGroup["default"].Series, 2)
	assert.InDelta(t, 25, byGroup["default"].Series[0].CacheRate, 0.001)
	assert.Equal(t, int64(100), byGroup["default"].Series[0].InputTokens)
	assert.Equal(t, int64(25), byGroup["default"].Series[0].CacheTokens)
	assert.Zero(t, byGroup["default"].Series[1].CacheRate)
	assert.Equal(t, int64(300), byGroup["default"].Series[1].InputTokens)
	assert.Zero(t, byGroup["default"].Series[1].CacheTokens)
}
