package middleware

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Availability probes (channel monitors such as check-cx, "." pings with
// max_tokens=1) are tiny, non-streaming, tool-free, single-user-message
// requests. A channel may name a probe redirect channel in its settings
// (probe_redirect_channel_id); when normal routing selects that channel for
// such a probe, the first attempt goes to the redirect channel instead. If the
// redirected attempt fails before any response bytes reach the client, the
// next attempt goes back to the source channel once.
const (
	probeMaxTokensLimit = 64
	probeMaxTextRunes   = 200
	probeMaxBodyBytes   = 16 << 10
)

// isAvailabilityProbePath limits detection to the two request shapes whose
// message structure is understood here.
func isAvailabilityProbePath(requestPath string) bool {
	path := strings.SplitN(strings.TrimSpace(requestPath), "?", 2)[0]
	path = strings.TrimSuffix(path, "/")
	return path == "/v1/messages" || path == "/v1/chat/completions"
}

func isAvailabilityProbeRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	if !isAvailabilityProbePath(c.Request.URL.Path) {
		return false
	}
	if !strings.HasPrefix(c.Request.Header.Get("Content-Type"), "application/json") {
		return false
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil || storage.Size() <= 0 || storage.Size() > probeMaxBodyBytes {
		return false
	}
	body, err := storage.Bytes()
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr == nil {
		c.Request.Body = io.NopCloser(storage)
	}
	if err != nil {
		return false
	}
	return isAvailabilityProbeBody(body)
}

// isAvailabilityProbeBody reports whether a Claude Messages or OpenAI Chat
// Completions body looks like an availability probe: not streaming, an
// explicit max_tokens of at most probeMaxTokensLimit, no tools, exactly one
// user message, text-only content, and short user/system text.
func isAvailabilityProbeBody(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() || root.Get("stream").Bool() {
		return false
	}
	maxTokens := root.Get("max_tokens")
	if !maxTokens.Exists() {
		maxTokens = root.Get("max_completion_tokens")
	}
	if maxTokens.Type != gjson.Number {
		return false
	}
	if limit := maxTokens.Int(); limit <= 0 || limit > probeMaxTokensLimit {
		return false
	}
	for _, field := range []string{"tools", "functions"} {
		if value := root.Get(field); value.Exists() && value.Type != gjson.Null {
			if !value.IsArray() || len(value.Array()) > 0 {
				return false
			}
		}
	}

	systemRunes := 0
	if system := root.Get("system"); system.Exists() && system.Type != gjson.Null {
		runes, ok := probeTextRunes(system)
		if !ok {
			return false
		}
		systemRunes += runes
	}

	messages := root.Get("messages")
	if !messages.IsArray() {
		return false
	}
	userMessages := 0
	userRunes := 0
	for _, message := range messages.Array() {
		runes, ok := probeTextRunes(message.Get("content"))
		if !ok {
			return false
		}
		switch message.Get("role").String() {
		case "user":
			userMessages++
			userRunes += runes
		case "system", "developer":
			systemRunes += runes
		default:
			return false
		}
	}
	return userMessages == 1 &&
		userRunes > 0 && userRunes <= probeMaxTextRunes &&
		systemRunes <= probeMaxTextRunes
}

// probeTextRunes counts text in a string or an array of text blocks. Any
// non-text block (image, document, tool_result, ...) disqualifies the probe.
func probeTextRunes(value gjson.Result) (int, bool) {
	if value.Type == gjson.String {
		return utf8.RuneCountInString(value.String()), true
	}
	if !value.IsArray() {
		return 0, false
	}
	total := 0
	for _, block := range value.Array() {
		if block.Get("type").String() != "text" {
			return 0, false
		}
		total += utf8.RuneCountInString(block.Get("text").String())
	}
	return total, true
}

// probeRedirectTarget returns the channel a detected probe should use instead
// of source, or nil when the request stays on source.
func probeRedirectTarget(c *gin.Context, source *model.Channel, modelName string, filter func(*model.Channel) bool) *model.Channel {
	if source == nil {
		return nil
	}
	targetID := source.GetOtherSettings().ProbeRedirectChannelId
	if targetID <= 0 || targetID == source.Id {
		return nil
	}
	if !isAvailabilityProbeRequest(c) {
		return nil
	}
	target, err := model.CacheGetChannel(targetID)
	if err != nil || target == nil {
		logger.LogWarn(c, fmt.Sprintf("probe redirect skipped: channel #%d names redirect channel #%d, which is unavailable", source.Id, targetID))
		return nil
	}
	if target.Status != common.ChannelStatusEnabled {
		logger.LogWarn(c, fmt.Sprintf("probe redirect skipped: redirect channel #%d is disabled", targetID))
		return nil
	}
	if filter != nil && !filter(target) {
		logger.LogWarn(c, fmt.Sprintf("probe redirect skipped: redirect channel #%d does not support %s", targetID, c.Request.URL.Path))
		return nil
	}
	if !service.ChannelServesModel(target, modelName) {
		logger.LogWarn(c, fmt.Sprintf("probe redirect skipped: redirect channel #%d does not list model %s", targetID, modelName))
		return nil
	}
	return target
}

func markProbeRedirect(c *gin.Context, source *model.Channel, target *model.Channel) {
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, source.Id)
	logger.LogInfo(c, fmt.Sprintf("probe redirect: channel #%d -> #%d", source.Id, target.Id))
}

func markClaudeClientRedirect(c *gin.Context, source *model.Channel, target *model.Channel, res service.ClaudeClientLimitResult) {
	common.SetContextKey(c, constant.ContextKeyClaudeClientRedirected, true)
	common.SetContextKey(c, constant.ContextKeyClaudeClientLimitAdminInfo, map[string]interface{}{
		"action":            "redirected",
		"client_type":       res.ClientType,
		"mode":              res.Mode,
		"reason":            res.Reason,
		"source_channel_id": source.Id,
		"target_channel_id": target.Id,
	})
	logger.LogInfo(c, fmt.Sprintf("claude client redirect: channel #%d -> #%d (client=%s, mode=%s, reason=%s)",
		source.Id, target.Id, res.ClientType, res.Mode, res.Reason))
}

func recordClaudeClientAllowed(c *gin.Context, channel *model.Channel, res service.ClaudeClientLimitResult) {
	if !res.Enabled || !res.Allowed || channel == nil {
		return
	}
	common.SetContextKey(c, constant.ContextKeyClaudeClientLimitAdminInfo, map[string]interface{}{
		"action":      "allowed",
		"client_type": res.ClientType,
		"mode":        res.Mode,
		"channel_id":  channel.Id,
	})
}

// ArmProbeRedirectFallback schedules the one-time return to the source
// channel after a failed redirected attempt. It returns false when there is
// nothing to fall back to or the attempt can no longer be repeated.
func ArmProbeRedirectFallback(c *gin.Context, sentResponse bool, apiErr *types.NewAPIError) bool {
	sourceID := common.GetContextKeyInt(c, constant.ContextKeyProbeRedirectSourceChannelId)
	if sourceID <= 0 || sentResponse || apiErr == nil {
		return false
	}
	if apiErr.GetErrorCode() == "managed_partial_response" {
		return false
	}
	if c.Request != nil && c.Request.Context().Err() != nil {
		return false
	}
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, 0)
	common.SetContextKey(c, constant.ContextKeyProbeRedirectFallbackChannelId, sourceID)
	logger.LogWarn(c, fmt.Sprintf("probe redirect attempt failed (%s); falling back to channel #%d", apiErr.Error(), sourceID))
	return true
}

// TakeProbeRedirectFallbackChannel returns the armed fallback channel once,
// or nil when none is armed or it is no longer usable.
func TakeProbeRedirectFallbackChannel(c *gin.Context, filter func(*model.Channel) bool) *model.Channel {
	sourceID := common.GetContextKeyInt(c, constant.ContextKeyProbeRedirectFallbackChannelId)
	if sourceID <= 0 {
		return nil
	}
	common.SetContextKey(c, constant.ContextKeyProbeRedirectFallbackChannelId, 0)
	source, err := model.CacheGetChannel(sourceID)
	if err != nil || source == nil || source.Status != common.ChannelStatusEnabled {
		return nil
	}
	if filter != nil && !filter(source) {
		return nil
	}
	return source
}
