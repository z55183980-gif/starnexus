package service

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/bytedance/gopkg/util/gopool"
)

type UpstreamAccountErrorDisposition int

var (
	upstreamSensitiveAssignmentPattern = regexp.MustCompile(`(?i)\b(access_token|refresh_token|api[_-]?key|token|authorization)\s*([:=])\s*([^\s,;]+)`)
	upstreamBearerPattern              = regexp.MustCompile(`(?i)\bbearer\s+[^\s,;]+`)
)

const (
	UpstreamAccountErrorNotHandled UpstreamAccountErrorDisposition = iota
	UpstreamAccountErrorRetryAccount
	UpstreamAccountErrorRetryTransport
	// UpstreamAccountErrorRetrySameAccount is reserved for transient failures
	// that are safe to replay on the selected account before failover.
	UpstreamAccountErrorRetrySameAccount
	// UpstreamAccountErrorRetryRequest retries another account for this request
	// without persisting account or proxy health penalties.
	UpstreamAccountErrorRetryRequest
	UpstreamAccountErrorGlobal
)

const (
	// Anthropic API key accounts commonly front an aggregate gateway such as a
	// site router or relay. Bound their automatic cooldowns so one isolated 429
	// or 403 does not freeze the whole gateway for hours.
	anthropicAPIKeyRateLimitMaxCooldownSeconds int64 = 60
	anthropicAPIKeyForbiddenCooldownSeconds    int64 = 30
)

func isAnthropicAPIKeyAccount(account *model.UpstreamAccount) bool {
	return account != nil &&
		account.Platform == constant.UpstreamPlatformAnthropic &&
		account.Type == constant.UpstreamAccountTypeAPIKey
}

func (disposition UpstreamAccountErrorDisposition) Handled() bool {
	return disposition != UpstreamAccountErrorNotHandled
}

func (disposition UpstreamAccountErrorDisposition) RetryWithinPool() bool {
	return disposition == UpstreamAccountErrorRetryAccount || disposition == UpstreamAccountErrorRetryTransport ||
		disposition == UpstreamAccountErrorRetrySameAccount || disposition == UpstreamAccountErrorRetryRequest
}

func (disposition UpstreamAccountErrorDisposition) RetrySameAccount() bool {
	return disposition == UpstreamAccountErrorRetrySameAccount
}

type UpstreamAccountEventInput struct {
	AccountId int
	PoolId    int
	ProxyId   int
	ChannelId int
	RequestId string
	LeaseId   string
	EventType string
	Result    string
	Message   string
	Metadata  map[string]any
}

func recordUpstreamAccountEvent(accountId int, proxyId int, eventType string, result string, message string, metadata map[string]any) {
	RecordUpstreamAccountEvent(UpstreamAccountEventInput{
		AccountId: accountId, ProxyId: proxyId, EventType: eventType,
		Result: result, Message: message, Metadata: metadata,
	})
}

func RecordUpstreamAccountEvent(input UpstreamAccountEventInput) {
	if model.DB == nil || (input.AccountId <= 0 && input.PoolId <= 0 && input.ProxyId <= 0) {
		return
	}
	metadataJSON := "{}"
	if len(input.Metadata) > 0 {
		if encoded, err := common.Marshal(input.Metadata); err == nil {
			metadataJSON = string(encoded)
		}
	}
	event := model.UpstreamAccountEvent{
		RequestId: strings.TrimSpace(input.RequestId),
		LeaseId:   strings.TrimSpace(input.LeaseId),
		EventType: strings.TrimSpace(input.EventType),
		Result:    strings.TrimSpace(input.Result),
		Message:   truncateUpstreamEventText(input.Message, 512),
		Metadata:  metadataJSON,
		CreatedAt: common.GetTimestamp(),
	}
	if input.AccountId > 0 {
		event.AccountId = &input.AccountId
	}
	if input.PoolId > 0 {
		event.PoolId = &input.PoolId
	}
	if input.ProxyId > 0 {
		event.ProxyId = &input.ProxyId
	}
	if input.ChannelId > 0 {
		event.ChannelId = &input.ChannelId
	}
	_ = model.DB.Create(&event).Error
}

func RecordUpstreamAccountEventAsync(input UpstreamAccountEventInput) {
	if len(input.Metadata) > 0 {
		metadata := make(map[string]any, len(input.Metadata))
		for key, value := range input.Metadata {
			metadata[key] = value
		}
		input.Metadata = metadata
	}
	gopool.Go(func() {
		RecordUpstreamAccountEvent(input)
	})
}

func truncateUpstreamEventText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}

func ApplyUpstreamAccountError(accountId int, proxyId int, apiErr *types.NewAPIError) UpstreamAccountErrorDisposition {
	if accountId <= 0 || apiErr == nil {
		return UpstreamAccountErrorNotHandled
	}
	now := common.GetTimestamp()
	message := UpstreamAccountErrorSummary(apiErr)
	updates := map[string]any{
		"error_message": message,
		"updated_at":    now,
	}
	refreshAfterUpdate := false
	disposition := UpstreamAccountErrorRetryAccount

	var account model.UpstreamAccount
	accountLoaded := false
	loadAccount := func() bool {
		if accountLoaded {
			return true
		}
		if err := model.DB.First(&account, accountId).Error; err != nil {
			return false
		}
		accountLoaded = true
		return true
	}
	temporaryStateEnabled := func() bool {
		if !loadAccount() {
			return true
		}
		return upstreamAccountTemporaryStateEnabled(&account)
	}
	mergeExistingRateLimitState := func(resetAt int64, windowStart, windowEnd *int64) (int64, *int64, *int64) {
		// A later 429 must never shorten a cooldown already persisted for this
		// account. This applies to both the generic 429 path and custom rules.
		if !accountLoaded {
			_ = loadAccount()
		}
		if !accountLoaded {
			return resetAt, windowStart, windowEnd
		}
		existingSessionIsSevenDay := account.SessionWindowStart != nil && account.SessionWindowEnd != nil &&
			isCodexSevenDayWindow(*account.SessionWindowStart, *account.SessionWindowEnd)
		existingResetIsSevenDay := existingSessionIsSevenDay && account.RateLimitResetAt != nil &&
			*account.RateLimitResetAt == *account.SessionWindowEnd
		if account.RateLimitResetAt != nil && !existingResetIsSevenDay && *account.RateLimitResetAt > resetAt {
			resetAt = *account.RateLimitResetAt
		}
		if !existingSessionIsSevenDay && account.SessionWindowEnd != nil && *account.SessionWindowEnd > now &&
			(windowEnd == nil || *account.SessionWindowEnd > *windowEnd) {
			resetAt = maxInt64(resetAt, *account.SessionWindowEnd)
			windowEnd = account.SessionWindowEnd
			windowStart = account.SessionWindowStart
		}
		return resetAt, windowStart, windowEnd
	}

	// Team-linked workspace failures must fan out before custom temporary
	// unschedulable rules or other account-error early returns.
	if apiErr.StatusCode == http.StatusPaymentRequired && loadAccount() {
		maybeHandleOpenAITeamLinkedError(&account, apiErr)
	}

	// HTML 403 responses are commonly emitted by Cloudflare or another edge
	// layer. They do not prove that the selected OAuth account is forbidden and
	// must be classified before administrator temp-unschedulable rules.
	if isUpstreamHTMLForbidden(apiErr) {
		return UpstreamAccountErrorRetryRequest
	}
	// Capacity shedding is request-scoped. It must bypass persistent/custom
	// account cooldown rules so one overloaded request cannot sweep the pool.
	// The relay caller immediately fails over to another account for the same
	// model; retrying the account that just returned 529 only amplifies load.
	if isUpstreamOverloadError(apiErr) {
		return UpstreamAccountErrorRetryAccount
	}

	if matched, until, reason := matchUpstreamTempUnschedulableRule(apiErr, loadAccount, &account); matched {
		updates["temp_unschedulable_until"] = until
		updates["temp_unschedulable_reason"] = reason
		// A custom 429 rule is an additional operator safety window; it must
		// not hide a provider-supplied reset time. Merge both windows and keep
		// the later deadline so the account cannot be selected prematurely.
		if apiErr.StatusCode == http.StatusTooManyRequests {
			resetAt, windowStart, windowEnd := upstreamExplicitRateLimitState(apiErr, now)
			if resetAt <= now {
				resetAt = until
			}
			if resetAt < until {
				resetAt = until
			}
			resetAt, windowStart, windowEnd = mergeExistingRateLimitState(resetAt, windowStart, windowEnd)
			updates["rate_limited_at"] = now
			updates["rate_limit_reset_at"] = resetAt
			if windowEnd != nil {
				if windowStart != nil {
					updates["session_window_start"] = *windowStart
				} else {
					updates["session_window_start"] = nil
				}
				updates["session_window_end"] = *windowEnd
				updates["session_window_status"] = "rejected"
			} else {
				updates["session_window_start"] = nil
				updates["session_window_end"] = nil
				updates["session_window_status"] = ""
			}
		}
		_ = model.DB.Model(&model.UpstreamAccount{}).Where("id = ?", accountId).Updates(updates).Error
		return UpstreamAccountErrorRetryAccount
	}

	switch {
	case apiErr.StatusCode == 401:
		if !loadAccount() {
			return UpstreamAccountErrorNotHandled
		}
		if isPermanentUpstreamAuthenticationError(apiErr) || !canRefreshUpstreamAuthentication(&account) {
			updates["status"] = constant.UpstreamStatusError
			updates["schedulable"] = false
			updates["temp_unschedulable_until"] = nil
			if isRefreshableUpstreamOAuthAccount(account.Platform, account.Type) &&
				account.OAuthRefreshOwner == constant.UpstreamOAuthRefreshOwnerStarNexus {
				updates["temp_unschedulable_reason"] = constant.UpstreamAccountReasonOAuthRefreshPermanent
			} else {
				updates["temp_unschedulable_reason"] = constant.UpstreamAccountReasonAuthenticationFailed
			}
		} else {
			updates["status"] = constant.UpstreamStatusActive
			updates["schedulable"] = true
			if temporaryStateEnabled() {
				updates["temp_unschedulable_until"] = now + int64((10 * time.Minute).Seconds())
				updates["temp_unschedulable_reason"] = constant.UpstreamAccountReasonOAuthRefreshPending
			} else {
				updates["temp_unschedulable_until"] = nil
				updates["temp_unschedulable_reason"] = ""
			}
			refreshAfterUpdate = true
		}
	case apiErr.StatusCode == 402:
		updates["status"] = constant.UpstreamStatusError
		updates["schedulable"] = false
		updates["temp_unschedulable_until"] = nil
		updates["temp_unschedulable_reason"] = "payment_required"
	case apiErr.StatusCode == 403:
		if temporaryStateEnabled() {
			cooldownSeconds := int64((5 * time.Minute).Seconds())
			if loadAccount() && isAnthropicAPIKeyAccount(&account) {
				cooldownSeconds = anthropicAPIKeyForbiddenCooldownSeconds
			}
			until := now + cooldownSeconds
			updates["temp_unschedulable_until"] = until
			updates["temp_unschedulable_reason"] = message
		} else {
			updates["temp_unschedulable_until"] = nil
			updates["temp_unschedulable_reason"] = ""
		}
	case apiErr.StatusCode == 429:
		if temporaryStateEnabled() {
			if loadAccount() && isAnthropicAPIKeyAccount(&account) {
				resetAt, _, _ := upstreamRateLimitState(apiErr, now)
				maxResetAt := now + anthropicAPIKeyRateLimitMaxCooldownSeconds
				if resetAt > maxResetAt {
					resetAt = maxResetAt
				}
				if account.RateLimitResetAt != nil && *account.RateLimitResetAt > resetAt && *account.RateLimitResetAt <= maxResetAt {
					resetAt = *account.RateLimitResetAt
				}
				updates["rate_limited_at"] = now
				updates["rate_limit_reset_at"] = resetAt
				updates["temp_unschedulable_reason"] = "rate_limited"
				updates["session_window_start"] = nil
				updates["session_window_end"] = nil
				updates["session_window_status"] = ""
			} else {
				resetAt, windowStart, windowEnd := upstreamRateLimitState(apiErr, now)
				resetAt, windowStart, windowEnd = mergeExistingRateLimitState(resetAt, windowStart, windowEnd)
				updates["rate_limited_at"] = now
				updates["rate_limit_reset_at"] = resetAt
				updates["temp_unschedulable_reason"] = "rate_limited"
				if windowEnd != nil {
					if windowStart != nil {
						updates["session_window_start"] = *windowStart
					} else {
						updates["session_window_start"] = nil
					}
					updates["session_window_end"] = *windowEnd
					updates["session_window_status"] = "rejected"
				} else {
					updates["session_window_start"] = nil
					updates["session_window_end"] = nil
					updates["session_window_status"] = ""
				}
			}
		} else {
			updates["rate_limited_at"] = nil
			updates["rate_limit_reset_at"] = nil
			updates["temp_unschedulable_reason"] = ""
			updates["session_window_start"] = nil
			updates["session_window_end"] = nil
			updates["session_window_status"] = ""
		}
	case apiErr.StatusCode == 408 || isUpstreamTransportError(apiErr):
		disposition = UpstreamAccountErrorRetryTransport
		updates = nil
	case apiErr.StatusCode >= 500 && hasUpstreamHTTPResponse(apiErr):
		if loadAccount() && isAnthropicAPIKeyAccount(&account) {
			return UpstreamAccountErrorRetryAccount
		}
		return UpstreamAccountErrorGlobal
	default:
		return UpstreamAccountErrorNotHandled
	}
	if len(updates) > 0 {
		_ = model.DB.Model(&model.UpstreamAccount{}).Where("id = ?", accountId).Updates(updates).Error
	}
	if refreshAfterUpdate {
		refreshUpstreamAccountAfterAuthenticationFailure(accountId)
	}
	if disposition == UpstreamAccountErrorRetryTransport && proxyId > 0 {
		_ = model.DB.Model(&model.UpstreamProxy{}).Where("id = ?", proxyId).Updates(map[string]any{
			"last_test_at": now, "latency_status": "error", "latency_message": message, "updated_at": now,
		}).Error
	}
	return disposition
}

func isUpstreamHTMLForbidden(apiErr *types.NewAPIError) bool {
	if apiErr == nil || apiErr.StatusCode != 403 {
		return false
	}
	header, body := apiErr.UpstreamResponse()
	contentType := strings.ToLower(strings.TrimSpace(header.Get("Content-Type")))
	return strings.Contains(contentType, "text/html") || looksLikeHTMLBody(string(body))
}

const upstreamTempUnschedReasonLimit = 128

func matchUpstreamTempUnschedulableRule(
	apiErr *types.NewAPIError,
	loadAccount func() bool,
	account *model.UpstreamAccount,
) (bool, int64, string) {
	if apiErr == nil || apiErr.StatusCode <= 0 || account == nil || !loadAccount() {
		return false, 0, ""
	}
	credentials, _ := DecryptUpstreamAccountCredentials(account)
	options, err := model.ParseUpstreamAccountOptionsWithCredentials(account.Extra, credentials)
	if err != nil {
		options, err = model.ParseUpstreamAccountOptions(account.Extra)
		if err != nil {
			return false, 0, ""
		}
	}
	if !options.TempUnschedulableEnabled || len(options.TempUnschedulableRules) == 0 {
		return false, 0, ""
	}
	_, body := apiErr.UpstreamResponse()
	var searchParts []string
	if len(body) > 0 {
		searchParts = append(searchParts, string(body))
	}
	if msg := strings.TrimSpace(apiErr.Error()); msg != "" {
		searchParts = append(searchParts, msg)
	}
	if summary := UpstreamAccountErrorSummary(apiErr); summary != "" {
		searchParts = append(searchParts, summary)
	}
	searchText := strings.ToLower(strings.Join(searchParts, "\n"))
	if strings.TrimSpace(searchText) == "" {
		return false, 0, ""
	}
	for _, rule := range options.TempUnschedulableRules {
		if rule.ErrorCode != apiErr.StatusCode {
			continue
		}
		matchedKeyword := matchUpstreamTempUnschedKeyword(searchText, rule.Keywords)
		if matchedKeyword == "" {
			continue
		}
		until := common.GetTimestamp() + int64(rule.DurationSeconds)
		reason := strings.TrimSpace(rule.Description)
		if reason == "" {
			reason = matchedKeyword
		}
		return true, until, truncateUpstreamEventText(reason, upstreamTempUnschedReasonLimit)
	}
	return false, 0, ""
}

func matchUpstreamTempUnschedKeyword(bodyLower string, keywords []string) string {
	if bodyLower == "" {
		return ""
	}
	for _, keyword := range keywords {
		k := strings.TrimSpace(keyword)
		if k == "" {
			continue
		}
		if strings.Contains(bodyLower, strings.ToLower(k)) {
			return k
		}
	}
	return ""
}

func refreshUpstreamAccountAfterAuthenticationFailure(accountId int) {
	gopool.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = RefreshUpstreamOAuthAccount(ctx, accountId)
	})
}

func canRefreshUpstreamAuthentication(account *model.UpstreamAccount) bool {
	if account == nil || !isRefreshableUpstreamOAuthAccount(account.Platform, account.Type) ||
		account.OAuthRefreshOwner != constant.UpstreamOAuthRefreshOwnerStarNexus {
		return false
	}
	credentials, err := DecryptUpstreamAccountCredentials(account)
	return err == nil && upstreamCredentialMapString(credentials, "refresh_token") != ""
}

// isUpstreamOverloadError recognizes capacity failures embedded in OpenAI
// Responses terminal events. Those events are transported over an otherwise
// successful SSE response and are therefore wrapped locally as HTTP 500. Treat
// only explicit upstream overload signatures as account-scoped so ordinary
// server errors remain non-account-scoped and are not retried within the pool.
func isUpstreamOverloadError(apiErr *types.NewAPIError) bool {
	if apiErr == nil {
		return false
	}
	if apiErr.StatusCode == 529 {
		return true
	}

	openAIError := apiErr.ToOpenAIError()
	code := strings.ToLower(strings.TrimSpace(fmt.Sprint(openAIError.Code)))
	message := strings.ToLower(strings.TrimSpace(openAIError.Message + " " + apiErr.Error()))
	if upstreamCode, upstreamMessage := upstreamErrorDetails(apiErr); upstreamCode != "" || upstreamMessage != "" {
		code += " " + strings.ToLower(strings.TrimSpace(upstreamCode))
		message += " " + strings.ToLower(strings.TrimSpace(upstreamMessage))
	}

	if strings.Contains(code, "server_is_overloaded") || strings.Contains(code, "slow_down") {
		return true
	}
	return strings.Contains(message, "servers are currently overloaded") ||
		strings.Contains(message, "server is currently overloaded") ||
		strings.Contains(message, "selected model is at capacity")
}

func IsUpstreamCapacityError(apiErr *types.NewAPIError) bool {
	return isUpstreamOverloadError(apiErr)
}

func isPermanentUpstreamAuthenticationError(apiErr *types.NewAPIError) bool {
	code, message := upstreamErrorDetails(apiErr)
	code = strings.ToLower(strings.TrimSpace(code))
	message = strings.ToLower(strings.TrimSpace(message))
	return code == "token_invalidated" || code == "token_revoked" ||
		message == "unauthorized" || strings.Contains(message, "invalidated oauth token") ||
		strings.Contains(message, "token revoked")
}

func isUpstreamTransportError(apiErr *types.NewAPIError) bool {
	if apiErr == nil {
		return false
	}
	switch apiErr.GetErrorCode() {
	case types.ErrorCodeDoRequestFailed, types.ErrorCodeReadResponseBodyFailed, types.ErrorCodeBadResponse, types.ErrorCodeEmptyResponse:
		return true
	default:
		return false
	}
}

func hasUpstreamHTTPResponse(apiErr *types.NewAPIError) bool {
	if apiErr == nil {
		return false
	}
	header, body := apiErr.UpstreamResponse()
	return len(header) > 0 || len(body) > 0 || apiErr.GetErrorCode() == types.ErrorCodeBadResponseStatusCode
}

func ShouldRetryUpstreamAccount(failovers int, startedAt time.Time) bool {
	maxFailovers := common.GetEnvOrDefault("UPSTREAM_ACCOUNT_MAX_FAILOVERS", 3)
	if maxFailovers < 0 {
		maxFailovers = 0
	}
	if failovers >= maxFailovers {
		return false
	}
	budgetMs := common.GetEnvOrDefault("UPSTREAM_ACCOUNT_FAILOVER_BUDGET_MS", 5000)
	if budgetMs <= 0 || startedAt.IsZero() {
		return true
	}
	return time.Since(startedAt) < time.Duration(budgetMs)*time.Millisecond
}

// ShouldRetryUpstreamCapacityAccount keeps capacity failover independent from
// the generic account retry budget. A slow 529 response may consume that
// entire budget before the first replacement can be selected, so the first
// capacity failover is always allowed when the count limit permits it.
// Subsequent replacements remain bounded by their own latency budget.
func ShouldRetryUpstreamCapacityAccount(failovers int, startedAt time.Time) bool {
	maxFailovers := common.GetEnvOrDefault("UPSTREAM_ACCOUNT_MAX_FAILOVERS", 3)
	if maxFailovers < 0 {
		maxFailovers = 0
	}
	if failovers >= maxFailovers {
		return false
	}
	if failovers == 0 {
		return true
	}
	budgetMs := common.GetEnvOrDefault("UPSTREAM_ACCOUNT_CAPACITY_FAILOVER_BUDGET_MS", 30000)
	if budgetMs <= 0 || startedAt.IsZero() {
		return true
	}
	return time.Since(startedAt) < time.Duration(budgetMs)*time.Millisecond
}

func RecordUpstreamAccountSuccess(accountId int) {
	RecordUpstreamAccountSuccessForModel(accountId, "")
}

func RecordUpstreamAccountSuccessForModel(accountId int, modelName string) {
	if accountId <= 0 {
		return
	}
	ClearUpstreamAccountModelTransient(accountId, modelName)
	now := common.GetTimestamp()
	_ = model.DB.Model(&model.UpstreamAccount{}).Where("id = ?", accountId).Updates(map[string]any{
		"last_used_at":  now,
		"error_message": "",
		"updated_at":    now,
	}).Error
}

func UpstreamAccountErrorSummary(apiErr *types.NewAPIError) string {
	if apiErr == nil {
		return ""
	}
	_, upstreamMessage := upstreamErrorDetails(apiErr)
	if upstreamMessage == "" {
		upstreamMessage = strings.TrimSpace(apiErr.Error())
	}
	if upstreamMessage == "" {
		upstreamMessage = string(apiErr.GetErrorCode())
	}
	var summary string
	switch {
	case apiErr.StatusCode == 401 && isPermanentUpstreamAuthenticationError(apiErr):
		summary = fmt.Sprintf("Token revoked (401): %s", upstreamMessage)
	case apiErr.StatusCode == 401:
		summary = fmt.Sprintf("Authentication failed (401): %s", upstreamMessage)
	case apiErr.StatusCode == 402:
		summary = fmt.Sprintf("Payment required (402): %s", upstreamMessage)
	case apiErr.StatusCode > 0:
		summary = fmt.Sprintf("%s (%d)", upstreamMessage, apiErr.StatusCode)
	default:
		summary = upstreamMessage
	}
	return sanitizeUpstreamErrorSummary(summary)
}

func sanitizeUpstreamErrorSummary(summary string) string {
	summary = common.MaskSensitiveInfo(summary)
	summary = upstreamSensitiveAssignmentPattern.ReplaceAllString(summary, "$1$2***")
	return upstreamBearerPattern.ReplaceAllString(summary, "Bearer ***")
}

func upstreamErrorDetails(apiErr *types.NewAPIError) (string, string) {
	if apiErr == nil {
		return "", ""
	}
	_, body := apiErr.UpstreamResponse()
	if len(body) == 0 {
		return "", ""
	}
	var payload map[string]any
	if err := common.Unmarshal(body, &payload); err != nil {
		return "", ""
	}
	errorPayload, _ := payload["error"].(map[string]any)
	detailPayload, _ := payload["detail"].(map[string]any)
	code := firstUpstreamErrorString(errorPayload["code"], detailPayload["code"], payload["code"])
	message := firstUpstreamErrorString(errorPayload["message"], detailPayload["message"], payload["detail"], payload["message"])
	return code, message
}

func firstUpstreamErrorString(values ...any) string {
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			if result := strings.TrimSpace(typed); result != "" {
				return result
			}
		case fmt.Stringer:
			if result := strings.TrimSpace(typed.String()); result != "" {
				return result
			}
		case float64:
			return fmt.Sprintf("%g", typed)
		}
	}
	return ""
}
