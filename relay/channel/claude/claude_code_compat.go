package claude

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
)

const (
	defaultClaudeCodeVersion = "2.1.86"
	claudeCodeBillingSalt    = "59cf53e54c78"
	claudeCodeSystemIdentity = "You are Claude Code, Anthropic's official CLI for Claude."
	claudeCodeBillingPrefix  = "x-anthropic-billing-header:"
)

var (
	claudeCodeUARegex = regexp.MustCompile(`(?i)^claude-cli/(\d+)\.(\d+)\.(\d+)(?:$|\s|\(|[+-])`)

	claudeCodeDefaultBetas = []string{
		"claude-code-20250219",
		"interleaved-thinking-2025-05-14",
		"fine-grained-tool-streaming-2025-05-14",
	}

	claudeCodeExactPassthroughHeaders = []string{
		"User-Agent",
		"X-App",
		"Anthropic-Dangerous-Direct-Browser-Access",
		"X-Claude-Code-Session-Id",
		"X-Client-Request-Id",
	}

	// claudeCodeVersionCache remembers the highest validated claude-cli version
	// seen per channel so mimicked requests stay monotonically aligned.
	claudeCodeVersionCache sync.Map // map[int]string
)

func isClaudeCodeCompatEnabled(info *relaycommon.RelayInfo) bool {
	return info != nil && info.HasChannelMeta() && info.ChannelOtherSettings.ClaudeCodeCompat
}

// IsNativeClaudeCodeRequest reports whether the incoming HTTP request carries a
// valid official Claude Code CLI User-Agent.
func IsNativeClaudeCodeRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	_, _, ok := parseClaudeCodeSemver(c.Request.Header.Get("User-Agent"))
	return ok
}

func parseClaudeCodeSemver(ua string) (string, [3]int, bool) {
	matches := claudeCodeUARegex.FindStringSubmatch(strings.TrimSpace(ua))
	if len(matches) != 4 {
		return "", [3]int{}, false
	}
	major, err1 := strconv.Atoi(matches[1])
	minor, err2 := strconv.Atoi(matches[2])
	patch, err3 := strconv.Atoi(matches[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return "", [3]int{}, false
	}
	// Reject implausible synthetic versions (e.g. 999.0.0-local) to prevent cache poisoning.
	if major < 1 || major > 99 || minor < 0 || minor > 999 || patch < 0 || patch > 9999 {
		return "", [3]int{}, false
	}
	return fmt.Sprintf("%d.%d.%d", major, minor, patch), [3]int{major, minor, patch}, true
}

func compareSemver(a, b [3]int) int {
	for i := range 3 {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func parseSemverTriple(ver string) ([3]int, bool) {
	parts := strings.Split(strings.TrimSpace(ver), ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i := range 3 {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func resolveClaudeCodeVersion(channelID int, incomingUA string) string {
	best := defaultClaudeCodeVersion
	bestTriple, _ := parseSemverTriple(best)

	if channelID > 0 {
		if cached, ok := claudeCodeVersionCache.Load(channelID); ok {
			if cachedStr, ok := cached.(string); ok {
				if cachedTriple, ok := parseSemverTriple(cachedStr); ok && compareSemver(cachedTriple, bestTriple) > 0 {
					best = cachedStr
					bestTriple = cachedTriple
				}
			}
		}
	}

	if parsed, parsedTriple, ok := parseClaudeCodeSemver(incomingUA); ok && compareSemver(parsedTriple, bestTriple) > 0 {
		best = parsed
		if channelID > 0 {
			claudeCodeVersionCache.Store(channelID, best)
		}
	}
	return best
}

func applyClaudeCodeHeaders(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) {
	if !isClaudeCodeCompatEnabled(info) || req == nil {
		return
	}

	var incomingHeaders http.Header
	if c != nil && c.Request != nil {
		incomingHeaders = c.Request.Header
	}

	incomingUA := ""
	if incomingHeaders != nil {
		incomingUA = incomingHeaders.Get("User-Agent")
	}

	if IsNativeClaudeCodeRequest(c) {
		_ = resolveClaudeCodeVersion(info.ChannelId, incomingUA)
		for _, name := range claudeCodeExactPassthroughHeaders {
			if val := strings.TrimSpace(incomingHeaders.Get(name)); val != "" {
				req.Set(name, val)
			}
		}
		for name, values := range incomingHeaders {
			if strings.HasPrefix(strings.ToLower(name), "x-stainless-") && len(values) > 0 {
				if val := strings.TrimSpace(values[0]); val != "" {
					req.Set(name, val)
				}
			}
		}
		if req.Get("anthropic-beta") == "" {
			req.Set("anthropic-beta", strings.Join(claudeCodeDefaultBetas, ","))
		}
		return
	}

	version := resolveClaudeCodeVersion(info.ChannelId, incomingUA)
	req.Set("User-Agent", fmt.Sprintf("claude-cli/%s (external, cli)", version))
	req.Set("X-App", "cli")
	req.Set("Anthropic-Dangerous-Direct-Browser-Access", "true")
	req.Set("X-Stainless-Lang", "js")
	req.Set("X-Stainless-Package-Version", "0.74.0")
	req.Set("X-Stainless-OS", "MacOS")
	req.Set("X-Stainless-Arch", "arm64")
	req.Set("X-Stainless-Runtime", "node")
	req.Set("X-Stainless-Runtime-Version", "v22.14.0")
	req.Set("X-Stainless-Retry-Count", "0")
	req.Set("X-Stainless-Timeout", "600")
	if req.Get("X-Client-Request-Id") == "" {
		req.Set("X-Client-Request-Id", randomUUIDv4())
	}
	req.Set("anthropic-beta", mergeAnthropicBetas(req.Get("anthropic-beta"), claudeCodeDefaultBetas))
}

func mergeAnthropicBetas(existing string, required []string) string {
	result := make([]string, 0, len(required)+4)
	for item := range strings.SplitSeq(existing, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" && !slices.Contains(result, trimmed) {
			result = append(result, trimmed)
		}
	}
	for _, item := range required {
		if !slices.Contains(result, item) {
			result = append(result, item)
		}
	}
	return strings.Join(result, ",")
}

func applyClaudeCodeBodyCompat(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) {
	if !isClaudeCodeCompatEnabled(info) || request == nil {
		return
	}

	incomingUA := ""
	incomingSessionID := ""
	if c != nil && c.Request != nil {
		incomingUA = c.Request.Header.Get("User-Agent")
		incomingSessionID = strings.TrimSpace(c.Request.Header.Get("X-Claude-Code-Session-Id"))
	}
	version := resolveClaudeCodeVersion(info.ChannelId, incomingUA)

	// Normalize system into block array and ensure billing header + official identity block exist.
	blocks := extractClaudeSystemBlocks(request)
	hasBilling := false
	hasIdentity := false
	for _, blk := range blocks {
		text := strings.TrimSpace(blk.GetText())
		if strings.HasPrefix(text, claudeCodeBillingPrefix) {
			hasBilling = true
		}
		if strings.Contains(text, claudeCodeSystemIdentity) {
			hasIdentity = true
		}
	}

	if !hasIdentity {
		idBlock := dto.ClaudeMediaMessage{Type: dto.ContentTypeText}
		idBlock.SetText(claudeCodeSystemIdentity)
		if hasBilling && len(blocks) > 0 {
			updated := make([]dto.ClaudeMediaMessage, 0, len(blocks)+1)
			updated = append(updated, blocks[0], idBlock)
			updated = append(updated, blocks[1:]...)
			blocks = updated
		} else {
			blocks = append([]dto.ClaudeMediaMessage{idBlock}, blocks...)
		}
	}

	if !hasBilling {
		billingText := buildClaudeCodeBillingHeader(version, extractFirstUserMessageText(request.Messages))
		billingBlock := dto.ClaudeMediaMessage{Type: dto.ContentTypeText}
		billingBlock.SetText(billingText)
		blocks = append([]dto.ClaudeMediaMessage{billingBlock}, blocks...)
	}

	request.System = blocks

	// Ensure metadata.user_id exists in the official Claude Code format.
	ensureClaudeCodeMetadataUserID(info, request, incomingSessionID)
}

func extractClaudeSystemBlocks(request *dto.ClaudeRequest) []dto.ClaudeMediaMessage {
	if request.System == nil {
		return nil
	}
	if request.IsStringSystem() {
		text := strings.TrimSpace(request.GetStringSystem())
		if text == "" {
			return nil
		}
		block := dto.ClaudeMediaMessage{Type: dto.ContentTypeText}
		block.SetText(text)
		return []dto.ClaudeMediaMessage{block}
	}
	return request.ParseSystem()
}

func extractFirstUserMessageText(messages []dto.ClaudeMessage) string {
	for _, msg := range messages {
		if msg.Role != "user" {
			continue
		}
		if msg.IsStringContent() {
			return msg.GetStringContent()
		}
		var sb strings.Builder
		parts, _ := msg.ParseContent()
		for _, part := range parts {
			if part.Type == dto.ContentTypeText {
				sb.WriteString(part.GetText())
			}
		}
		return sb.String()
	}
	return ""
}

func buildClaudeCodeBillingHeader(version string, firstUserText string) string {
	runes := []rune(firstUserText)
	sampleIndices := [3]int{4, 7, 20}
	var sampled strings.Builder
	for _, idx := range sampleIndices {
		if idx < len(runes) {
			sampled.WriteRune(runes[idx])
		} else {
			sampled.WriteByte('0')
		}
	}

	verSum := sha256.Sum256([]byte(claudeCodeBillingSalt + sampled.String() + version))
	verHash := hex.EncodeToString(verSum[:])[:3]

	cch := "00000"
	if firstUserText != "" {
		contentSum := sha256.Sum256([]byte(firstUserText))
		cch = hex.EncodeToString(contentSum[:])[:5]
	}

	return fmt.Sprintf("%s cc_version=%s.%s; cc_entrypoint=cli; cch=%s;", claudeCodeBillingPrefix, version, verHash, cch)
}

func ensureClaudeCodeMetadataUserID(info *relaycommon.RelayInfo, request *dto.ClaudeRequest, sessionID string) {
	meta := make(map[string]any)
	if len(request.Metadata) > 0 {
		_ = common.Unmarshal(request.Metadata, &meta)
	}
	if existing, ok := meta["user_id"].(string); ok && strings.TrimSpace(existing) != "" {
		return
	}

	userHashBytes := sha256.Sum256([]byte(fmt.Sprintf("new-api:cc:user:%d:%d", info.ChannelId, info.UserId)))
	userHash := hex.EncodeToString(userHashBytes[:])
	accountUUID := deterministicUUIDv4(fmt.Sprintf("new-api:cc:account:%d", info.ChannelId))
	if sessionID == "" {
		sessionID = deterministicUUIDv4(fmt.Sprintf("new-api:cc:session:%d:%d:%d", info.ChannelId, info.UserId, info.TokenId))
	}

	meta["user_id"] = fmt.Sprintf("user_%s_account_%s_session_%s", userHash, accountUUID, sessionID)
	if encoded, err := common.Marshal(meta); err == nil {
		request.Metadata = encoded
	}
}

func deterministicUUIDv4(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

func randomUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

func formatUUID(b [16]byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
