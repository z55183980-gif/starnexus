package service

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

const streamTransportInfoContextKey = "stream_transport_info"

func SetStreamTransportInfo(ctx *gin.Context, downstream, upstream, mode string) {
	if ctx == nil {
		return
	}
	ctx.Set(streamTransportInfoContextKey, map[string]string{
		"downstream": downstream,
		"upstream":   upstream,
		"mode":       mode,
	})
}

func attachQuotaSaturationToOther(other map[string]interface{}, clamp *common.QuotaClamp) {
	if clamp == nil || other == nil {
		return
	}
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok || adminInfo == nil {
		adminInfo = map[string]interface{}{}
		other["admin_info"] = adminInfo
	}
	adminInfo["quota_saturation"] = clamp.AuditMap()
}

func attachQuotaSaturation(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || relayInfo.QuotaClamp == nil {
		return
	}
	clamp := relayInfo.QuotaClamp
	attachQuotaSaturationToOther(other, clamp)
	logger.LogWarn(ctx, fmt.Sprintf("quota saturation on consume log: op=%s kind=%s original=%g clamped=%d user=%d model=%s",
		clamp.Op, clamp.Kind, clamp.Original, clamp.Clamped, relayInfo.UserId, relayInfo.OriginModelName))
}

func appendRequestPath(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if other == nil {
		return
	}
	if ctx != nil && ctx.Request != nil && ctx.Request.URL != nil {
		if path := ctx.Request.URL.Path; path != "" {
			other["request_path"] = path
			return
		}
	}
	if relayInfo != nil && relayInfo.RequestURLPath != "" {
		path := relayInfo.RequestURLPath
		if idx := strings.Index(path, "?"); idx != -1 {
			path = path[:idx]
		}
		other["request_path"] = path
	}
}

func GenerateTextOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelRatio, groupRatio, completionRatio float64,
	cacheTokens int, cacheRatio float64, modelPrice float64, userGroupRatio float64) map[string]interface{} {
	other := make(map[string]interface{})
	other["model_ratio"] = modelRatio
	other["group_ratio"] = groupRatio
	other["completion_ratio"] = completionRatio
	other["cache_tokens"] = cacheTokens
	other["cache_ratio"] = cacheRatio
	other["model_price"] = modelPrice
	other["user_group_ratio"] = userGroupRatio
	logStartTime := relayInfo.GetLogStartTime()
	frt := relayInfo.FirstResponseTime.UnixMilli() - logStartTime.UnixMilli()
	if frt < 0 {
		frt = 0
	}
	if relayInfo.GenerationFirstTokenMs != nil && *relayInfo.GenerationFirstTokenMs >= 0 {
		frt = *relayInfo.GenerationFirstTokenMs
		other["frt_source"] = "upstream_generation"
	}
	other["frt"] = float64(frt)
	if relayInfo.FirstContentMs != nil && *relayInfo.FirstContentMs >= 0 {
		other["first_content_ms"] = *relayInfo.FirstContentMs
	}
	if relayInfo.ContentTimingTracked {
		// Match Sub2API: use the generation receipt when available, otherwise
		// the first upstream SSE data event (including ping/message_start).
		// Downstream content timing must not override that display metric.
		if relayInfo.GenerationFirstTokenMs == nil || *relayInfo.GenerationFirstTokenMs < 0 {
			other["frt_source"] = "upstream_sse"
		}
		if relayInfo.GenerationFirstTokenMs != nil && *relayInfo.GenerationFirstTokenMs >= 0 {
			other["generation_first_token_ms"] = *relayInfo.GenerationFirstTokenMs
		}
	}
	if relayInfo.ReasoningEffort != "" {
		other["reasoning_effort"] = relayInfo.ReasoningEffort
	}
	if relayInfo.IsModelMapped {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = relayInfo.UpstreamModelName
	}

	isSystemPromptOverwritten := common.GetContextKeyBool(ctx, constant.ContextKeySystemPromptOverride)
	if isSystemPromptOverwritten {
		other["is_system_prompt_overwritten"] = true
	}

	adminInfo := make(map[string]interface{})
	adminInfo["use_channel"] = ctx.GetStringSlice("use_channel")
	isMultiKey := common.GetContextKeyBool(ctx, constant.ContextKeyChannelIsMultiKey)
	if isMultiKey {
		adminInfo["is_multi_key"] = true
		adminInfo["multi_key_index"] = common.GetContextKeyInt(ctx, constant.ContextKeyChannelMultiKeyIndex)
	}

	isLocalCountTokens := common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens)
	if isLocalCountTokens {
		adminInfo["local_count_tokens"] = isLocalCountTokens
	}
	if reconcile := getCodexUsageReconcileInfo(ctx); reconcile != nil {
		adminInfo["usage_reconciled"] = true
		adminInfo["usage_reconciled_reason"] = reconcile.Reason
		adminInfo["upstream_prompt_tokens"] = reconcile.UpstreamPromptTokens
		adminInfo["upstream_cache_tokens"] = reconcile.UpstreamCacheTokens
	}

	AppendChannelAffinityAdminInfo(ctx, adminInfo)
	AppendUpstreamAccountAffinityAdminInfo(ctx, adminInfo)
	AppendUpstreamAccountAffinityFallbackAdminInfo(ctx, adminInfo)
	if continuationStatus := ctx.GetString(responsesHTTPStatusContextKey); continuationStatus != "" {
		adminInfo["responses_http_continuation"] = continuationStatus
	}
	if persistStatus := ctx.GetString(responsesHTTPPersistStatusContextKey); persistStatus != "" {
		adminInfo["responses_http_persist"] = persistStatus
	}
	if localCacheStatus := ctx.GetString(responsesHTTPLocalCacheContextKey); localCacheStatus != "" {
		adminInfo["responses_http_local_cache"] = localCacheStatus
	}
	if redisStatus := ctx.GetString(responsesHTTPRedisStatusContextKey); redisStatus != "" {
		adminInfo["responses_http_redis"] = redisStatus
	}
	if v, ok := ctx.Get("context_compaction_admin_info"); ok {
		if info, ok := v.(map[string]interface{}); ok && len(info) > 0 {
			adminInfo["context_compaction"] = info
		}
	}
	if v, ok := common.GetContextKey(ctx, constant.ContextKeyClaudeClientLimitAdminInfo); ok {
		if info, ok := v.(map[string]interface{}); ok && len(info) > 0 {
			adminInfo["claude_client_limit"] = info
		}
	}
	AppendCodexInputRepairAdminInfo(ctx, adminInfo)
	AppendResponsesHTTPReplayCanonicalizationAdminInfo(ctx, adminInfo)
	AppendCodexStructuredOutputCompatAdminInfo(ctx, adminInfo)

	other["admin_info"] = adminInfo
	appendRequestPath(ctx, relayInfo, other)
	appendRequestConversionChain(relayInfo, other)
	appendFinalRequestFormat(relayInfo, other)
	appendStreamTransportInfo(ctx, other)
	appendBillingInfo(relayInfo, other)
	appendParamOverrideInfo(relayInfo, other)
	appendStreamStatus(relayInfo, other)
	return other
}

func AppendCodexInputRepairAdminInfo(ctx *gin.Context, adminInfo map[string]interface{}) {
	if ctx == nil || adminInfo == nil {
		return
	}
	if value, ok := ctx.Get("codex_input_repair_admin_info"); ok {
		if info, ok := value.(map[string]interface{}); ok && len(info) > 0 {
			adminInfo["codex_input_repair"] = info
		}
	}
}

func AppendResponsesHTTPReplayCanonicalizationAdminInfo(ctx *gin.Context, adminInfo map[string]interface{}) {
	if ctx == nil || adminInfo == nil {
		return
	}
	if value, ok := ctx.Get(responsesHTTPReplayCanonicalizationContextKey); ok {
		if info, ok := value.(map[string]interface{}); ok && len(info) > 0 {
			adminInfo["responses_http_replay_canonicalization"] = info
		}
	}
}

func AppendCodexStructuredOutputCompatAdminInfo(ctx *gin.Context, adminInfo map[string]interface{}) {
	if ctx == nil || adminInfo == nil {
		return
	}
	if value, ok := ctx.Get("codex_structured_output_compat"); ok {
		if info, ok := value.(map[string]interface{}); ok && len(info) > 0 {
			adminInfo["codex_structured_output_compat"] = info
		}
	}
}

func appendStreamTransportInfo(ctx *gin.Context, other map[string]interface{}) {
	if ctx == nil || other == nil {
		return
	}
	value, ok := ctx.Get(streamTransportInfoContextKey)
	if !ok {
		return
	}
	info, ok := value.(map[string]string)
	if !ok || len(info) == 0 {
		return
	}
	other["stream_transport"] = info
}

func appendParamOverrideInfo(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil || len(relayInfo.ParamOverrideAudit) == 0 {
		return
	}
	other["po"] = relayInfo.ParamOverrideAudit
}

func appendStreamStatus(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil || !relayInfo.IsStream || relayInfo.StreamStatus == nil {
		return
	}
	ss := relayInfo.StreamStatus
	streamInfo := map[string]interface{}{
		"status":     ss.LogStatus(),
		"end_reason": string(ss.EndReason),
	}
	if ss.EndError != nil {
		streamInfo["end_error"] = ss.EndError.Error()
	}
	if ss.ErrorCount > 0 {
		streamInfo["error_count"] = ss.ErrorCount
		messages := make([]string, 0, len(ss.Errors))
		for _, e := range ss.Errors {
			messages = append(messages, e.Message)
		}
		streamInfo["errors"] = messages
	}
	other["stream_status"] = streamInfo
}

func appendBillingInfo(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	// billing_source: "wallet" or "subscription"
	if relayInfo.BillingSource != "" {
		other["billing_source"] = relayInfo.BillingSource
	}
	if relayInfo.UserSetting.BillingPreference != "" {
		other["billing_preference"] = relayInfo.UserSetting.BillingPreference
	}
	if relayInfo.BillingSource == "subscription" {
		if relayInfo.SubscriptionId != 0 {
			other["subscription_id"] = relayInfo.SubscriptionId
		}
		if relayInfo.SubscriptionPreConsumed > 0 {
			other["subscription_pre_consumed"] = relayInfo.SubscriptionPreConsumed
		}
		// post_delta: settlement delta applied after actual usage is known (can be negative for refund)
		if relayInfo.SubscriptionPostDelta != 0 {
			other["subscription_post_delta"] = relayInfo.SubscriptionPostDelta
		}
		if relayInfo.SubscriptionPlanId != 0 {
			other["subscription_plan_id"] = relayInfo.SubscriptionPlanId
		}
		if relayInfo.SubscriptionPlanTitle != "" {
			other["subscription_plan_title"] = relayInfo.SubscriptionPlanTitle
		}
		// Compute "this request" subscription consumed + remaining
		consumed := relayInfo.SubscriptionPreConsumed + relayInfo.SubscriptionPostDelta
		usedFinal := relayInfo.SubscriptionAmountUsedAfterPreConsume + relayInfo.SubscriptionPostDelta
		if consumed < 0 {
			consumed = 0
		}
		if usedFinal < 0 {
			usedFinal = 0
		}
		if relayInfo.SubscriptionAmountTotal > 0 {
			remain := relayInfo.SubscriptionAmountTotal - usedFinal
			if remain < 0 {
				remain = 0
			}
			other["subscription_total"] = relayInfo.SubscriptionAmountTotal
			other["subscription_used"] = usedFinal
			other["subscription_remain"] = remain
		}
		if consumed > 0 {
			other["subscription_consumed"] = consumed
		}
		// Wallet quota is not deducted when billed from subscription.
		other["wallet_quota_deducted"] = 0
	}
}

func appendRequestConversionChain(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	if len(relayInfo.RequestConversionChain) == 0 {
		return
	}
	chain := make([]string, 0, len(relayInfo.RequestConversionChain))
	for _, f := range relayInfo.RequestConversionChain {
		switch f {
		case types.RelayFormatOpenAI:
			chain = append(chain, "OpenAI Compatible")
		case types.RelayFormatClaude:
			chain = append(chain, "Claude Messages")
		case types.RelayFormatGemini:
			chain = append(chain, "Google Gemini")
		case types.RelayFormatOpenAIResponses:
			chain = append(chain, "OpenAI Responses")
		default:
			chain = append(chain, string(f))
		}
	}
	if len(chain) == 0 {
		return
	}
	other["request_conversion"] = chain
}

func appendFinalRequestFormat(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	if relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		// claude indicates the final upstream request format is Claude Messages.
		// Frontend log rendering uses this to keep the original Claude input display.
		other["claude"] = true
	}
}

func GenerateWssOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.RealtimeUsage, modelRatio, groupRatio, completionRatio, audioRatio, audioCompletionRatio, modelPrice, userGroupRatio float64) map[string]interface{} {
	info := GenerateTextOtherInfo(ctx, relayInfo, modelRatio, groupRatio, completionRatio, 0, 0.0, modelPrice, userGroupRatio)
	tokenPricingCtx := tokenPricingContextFromRelayInfo(relayInfo)
	info["ws"] = true
	info["audio_input"] = billing_setting.ApplyInputTokenPricingForContext(usage.InputTokenDetails.AudioTokens, tokenPricingCtx)
	info["audio_output"] = billing_setting.ApplyOutputTokenPricingForContext(usage.OutputTokenDetails.AudioTokens, tokenPricingCtx)
	info["text_input"] = billing_setting.ApplyInputTokenPricingForContext(usage.InputTokenDetails.TextTokens, tokenPricingCtx)
	info["text_output"] = billing_setting.ApplyOutputTokenPricingForContext(usage.OutputTokenDetails.TextTokens, tokenPricingCtx)
	info["audio_ratio"] = audioRatio
	info["audio_completion_ratio"] = audioCompletionRatio
	return info
}

func GenerateAudioOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, modelRatio, groupRatio, completionRatio, audioRatio, audioCompletionRatio, modelPrice, userGroupRatio float64) map[string]interface{} {
	info := GenerateTextOtherInfo(ctx, relayInfo, modelRatio, groupRatio, completionRatio, 0, 0.0, modelPrice, userGroupRatio)
	tokenPricingCtx := tokenPricingContextFromRelayInfo(relayInfo)
	info["audio"] = true
	info["audio_input"] = billing_setting.ApplyInputTokenPricingForContext(usage.PromptTokensDetails.AudioTokens, tokenPricingCtx)
	info["audio_output"] = billing_setting.ApplyOutputTokenPricingForContext(usage.CompletionTokenDetails.AudioTokens, tokenPricingCtx)
	info["text_input"] = billing_setting.ApplyInputTokenPricingForContext(usage.PromptTokensDetails.TextTokens, tokenPricingCtx)
	info["text_output"] = billing_setting.ApplyOutputTokenPricingForContext(usage.CompletionTokenDetails.TextTokens, tokenPricingCtx)
	info["audio_ratio"] = audioRatio
	info["audio_completion_ratio"] = audioCompletionRatio
	return info
}

func appendTokenPricingLogInfo(other map[string]interface{}, tokenPricingCtx billing_setting.TokenPricingContext, rawPromptTokens, rawCompletionTokens, rawTotalTokens, billingPromptTokens, billingCompletionTokens int) {
	tokenPricing := billing_setting.GetEffectiveTokenPricing(tokenPricingCtx)
	if other == nil || !tokenPricing.Enabled {
		return
	}
	other["token_pricing_enabled"] = true
	other["token_pricing_input_ratio"] = tokenPricing.InputRatio
	other["token_pricing_output_ratio"] = tokenPricing.OutputRatio
	if len(tokenPricing.RuleNames) > 0 {
		other["token_pricing_rules"] = tokenPricing.RuleNames
	}
	other["raw_prompt_tokens"] = rawPromptTokens
	other["raw_completion_tokens"] = rawCompletionTokens
	other["raw_total_tokens"] = rawTotalTokens
	other["billing_prompt_tokens"] = billingPromptTokens
	other["billing_completion_tokens"] = billingCompletionTokens
	other["billing_total_tokens"] = billingPromptTokens + billingCompletionTokens
}

func GenerateClaudeOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelRatio, groupRatio, completionRatio float64,
	cacheTokens int, cacheRatio float64,
	cacheCreationTokens int, cacheCreationRatio float64,
	cacheCreationTokens5m int, cacheCreationRatio5m float64,
	cacheCreationTokens1h int, cacheCreationRatio1h float64,
	modelPrice float64, userGroupRatio float64) map[string]interface{} {
	info := GenerateTextOtherInfo(ctx, relayInfo, modelRatio, groupRatio, completionRatio, cacheTokens, cacheRatio, modelPrice, userGroupRatio)
	info["claude"] = true
	info["cache_creation_tokens"] = cacheCreationTokens
	info["cache_creation_ratio"] = cacheCreationRatio
	if cacheCreationTokens5m != 0 {
		info["cache_creation_tokens_5m"] = cacheCreationTokens5m
		info["cache_creation_ratio_5m"] = cacheCreationRatio5m
	}
	if cacheCreationTokens1h != 0 {
		info["cache_creation_tokens_1h"] = cacheCreationTokens1h
		info["cache_creation_ratio_1h"] = cacheCreationRatio1h
	}
	return info
}

func GenerateMjOtherInfo(relayInfo *relaycommon.RelayInfo, priceData types.PriceData) map[string]interface{} {
	other := make(map[string]interface{})
	other["model_price"] = priceData.ModelPrice
	other["group_ratio"] = priceData.GroupRatioInfo.GroupRatio
	if priceData.GroupRatioInfo.HasSpecialRatio {
		other["user_group_ratio"] = priceData.GroupRatioInfo.GroupSpecialRatio
	}
	appendRequestPath(nil, relayInfo, other)
	return other
}

// InjectTieredBillingInfo overlays tiered billing fields onto an existing
// module-specific other map. Call this after GenerateTextOtherInfo /
// GenerateClaudeOtherInfo / etc. when the request used tiered_expr billing.
func InjectTieredBillingInfo(other map[string]interface{}, relayInfo *relaycommon.RelayInfo, result *billingexpr.TieredResult) {
	if relayInfo == nil || other == nil {
		return
	}
	snap := relayInfo.TieredBillingSnapshot
	if snap == nil {
		return
	}
	other["billing_mode"] = "tiered_expr"
	other["expr_b64"] = base64.StdEncoding.EncodeToString([]byte(snap.ExprString))
	if result != nil {
		other["matched_tier"] = result.MatchedTier
		if adjustment := result.CacheBilling; adjustment != nil && adjustment.ReclassifiedTokens > 0 {
			adminInfo, ok := other["admin_info"].(map[string]interface{})
			if !ok {
				adminInfo = make(map[string]interface{})
				other["admin_info"] = adminInfo
			}
			adminInfo["cache_billing"] = map[string]interface{}{
				"offset_bps":                adjustment.OffsetBps,
				"total_input_tokens":        adjustment.TotalInputTokens,
				"raw_cache_read_tokens":     adjustment.RawCacheReadTokens,
				"billing_cache_read_tokens": adjustment.BillingCacheReadTokens,
				"reclassified_tokens":       adjustment.ReclassifiedTokens,
			}
		}
	}
}
