package codex

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
}

// Default identity retained as a package constant for setup-level assertions.
// The final request convergence point resolves manual/synchronized versions.
const defaultCodexUserAgent = service.CodexDefaultOriginator + "/" + service.CodexFallbackVersion + " (Ubuntu 22.4.0; x86_64) xterm-256color"

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) ConvertClaudeRequest(*gin.Context, *relaycommon.RelayInfo, *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/messages endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/chat/completions endpoint not supported")
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/rerank endpoint not supported")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/embeddings endpoint not supported")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	openai.NormalizeAstraReasoning(&request)
	isCompact := info != nil && info.RelayMode == relayconstant.RelayModeResponsesCompact
	hadClientInstructions := len(request.Instructions) > 0

	if isCompact {
		// Compact has a deliberately narrower normalization path, but the same
		// ChatGPT Codex backend restriction on role:"system" still applies.
		if err := promoteCodexSystemMessages(&request); err != nil {
			return nil, err
		}
		if err := applyCodexChannelSystemPrompt(info, &request, hadClientInstructions); err != nil {
			return nil, err
		}
		ensureCodexInstructionsField(&request)
		return request, nil
	}
	// Ordinary Responses HTTP cannot forward previous_response_id to the Codex
	// backend. Restore the gateway-owned full input first when it is available;
	// orphan tool outputs fail closed instead of being sent without their call.
	if shouldApplyCodexHTTPReplay(c, info) {
		if apiErr := service.ApplyResponsesHTTPContinuationForCodex(c, &request); apiErr != nil {
			return nil, apiErr
		}
		service.MarkResponsesHTTPContinuationPersistTarget(c)
	}
	repairedInput, err := applyCodexInputRepair(c, request.Input)
	if err != nil {
		return nil, err
	}
	request.Input = repairedInput
	captureCodexInputStatusCandidates(c, request.Input)
	if err := normalizeCodexResponsesRequest(&request); err != nil {
		return nil, types.NewErrorWithStatusCode(
			err,
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if shouldApplyCodexHTTPReplay(c, info) {
		normalizedInput, normalizationResult, err := normalizeCodexReasoningSummaryContent(request.Input)
		if err != nil {
			return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		request.Input = normalizedInput
		if normalizationResult.Modified() {
			mergeCodexReasoningContentRepairInfo(c, map[string]interface{}{
				"reasoning_summary_blocks_migrated": normalizationResult.MovedSummaryBlocks,
				"reasoning_null_content_removed":    normalizationResult.RemovedNullContent,
				"upstream_validation_retry":         false,
			})
		}
		if common.GetContextKeyBool(c, appconstant.ContextKeyCodexReasoningContentRetryArmed) {
			common.SetContextKey(c, appconstant.ContextKeyCodexReasoningContentRetryArmed, false)
			index := common.GetContextKeyInt(c, appconstant.ContextKeyCodexReasoningContentRetryIndex)
			expectedLength := common.GetContextKeyInt(c, appconstant.ContextKeyCodexReasoningContentRetryLength)
			repairedInput, repairResult, retryErr := applyCodexReasoningContentRetry(request.Input, index, expectedLength)
			if retryErr != nil {
				return nil, types.NewErrorWithStatusCode(retryErr, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			request.Input = repairedInput
			mergeCodexReasoningContentRepairInfo(c, map[string]interface{}{
				"reasoning_content_removed":                    repairResult.RemovedContentArrays,
				"reasoning_content_removed_without_encryption": repairResult.RemovedWithoutEncryptedContent,
				"first_removed_index":                          index,
				"upstream_validation_retry":                    true,
			})
		}
	}
	if err := applyCodexChannelSystemPrompt(info, &request, hadClientInstructions); err != nil {
		return nil, err
	}
	applyCodexStructuredOutputCompatibility(c, &request)
	ensureCodexInstructionsField(&request)
	// ChatGPT's Codex Responses endpoint only accepts streaming requests. Keep
	// the downstream stream preference in RelayInfo and force only the outbound
	// request here; non-stream clients are bridged back to JSON in DoResponse.
	stream := true
	request.Stream = &stream
	// ChatGPT's Codex HTTP endpoint does not accept previous_response_id. SUB2API
	// only forwards it when the chosen upstream transport is Responses WS v2;
	// HTTP (including client-WS/http_bridge) must use a full input payload.
	if !ResponsesUsesNativeWebSocket(c, info) {
		request.PreviousResponseID = ""
	}
	// codex: store must be false
	request.Store = json.RawMessage("false")
	// rm max_output_tokens
	request.MaxOutputTokens = nil
	request.Temperature = nil
	return request, nil
}

func mergeCodexReasoningContentRepairInfo(c *gin.Context, values map[string]interface{}) {
	if c == nil || len(values) == 0 {
		return
	}
	repairInfo := map[string]interface{}{}
	if existing, exists := c.Get("codex_input_repair_admin_info"); exists {
		if existingMap, ok := existing.(map[string]interface{}); ok {
			for key, value := range existingMap {
				repairInfo[key] = value
			}
		}
	}
	for key, value := range values {
		repairInfo[key] = value
	}
	c.Set("codex_input_repair_admin_info", repairInfo)
}

func applyCodexInputRepair(c *gin.Context, input json.RawMessage) (json.RawMessage, error) {
	repairedInput, repairResult, err := repairCodexInvalidLocalItemIDs(input)
	if err != nil || !repairResult.Modified() {
		return repairedInput, err
	}
	if c != nil {
		repairInfo := map[string]interface{}{}
		if repairResult.DroppedItems() > 0 {
			repairInfo["dropped_reasoning_items"] = repairResult.DroppedReasoningItems
			repairInfo["dropped_item_references"] = repairResult.DroppedItemReferences
			repairInfo["first_dropped_index"] = repairResult.FirstDroppedIndex
		}
		if repairResult.RemovedMessageIDs > 0 {
			repairInfo["invalid_message_ids_removed"] = repairResult.RemovedMessageIDs
			repairInfo["first_removed_index"] = repairResult.FirstRemovedIndex
			repairInfo["upstream_validation_retry"] = false
		}
		c.Set("codex_input_repair_admin_info", repairInfo)
	}
	if repairResult.RemainingItems == 0 {
		return nil, types.NewErrorWithStatusCode(
			errors.New("Codex input contains only invalid client-local reasoning items; start a new session"),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if repairResult.HasOrphanToolOutput {
		return nil, types.NewErrorWithStatusCode(
			errors.New("Codex input repair would leave a tool output without its matching tool call; resend full history or start a new session"),
			types.ErrorCodeInvalidRequest,
			http.StatusConflict,
			types.ErrOptionWithSkipRetry(),
		)
	}
	return repairedInput, nil
}

func applyCodexChannelSystemPrompt(info *relaycommon.RelayInfo, request *dto.OpenAIResponsesRequest, hadClientInstructions bool) error {
	if info == nil || request == nil || info.ChannelSetting.SystemPrompt == "" {
		return nil
	}

	systemPrompt := info.ChannelSetting.SystemPrompt
	var existing string
	existingValid := len(request.Instructions) > 0 && common.Unmarshal(request.Instructions, &existing) == nil
	existing = strings.TrimSpace(existing)

	// Preserve the previous non-override behavior: a channel prompt is injected
	// when the client omitted the top-level instructions field. A promoted
	// system message is retained after that channel-owned prefix.
	if !hadClientInstructions {
		combined := systemPrompt
		if existingValid && existing != "" {
			combined += "\n" + existing
		}
		encoded, err := common.Marshal(combined)
		if err != nil {
			return err
		}
		request.Instructions = encoded
		return nil
	}

	if !info.ChannelSetting.SystemPromptOverride {
		return nil
	}
	combined := systemPrompt
	if existingValid && existing != "" {
		combined += "\n" + existing
	}
	encoded, err := common.Marshal(combined)
	if err != nil {
		return err
	}
	request.Instructions = encoded
	return nil
}

func ensureCodexInstructionsField(request *dto.OpenAIResponsesRequest) {
	if request != nil && len(request.Instructions) == 0 {
		// Codex backend requires the field even when there is no guidance.
		request.Instructions = json.RawMessage(`""`)
	}
}

// ResponsesUsesNativeWebSocket reports whether a client Responses WebSocket
// turn is forwarded over an upstream WebSocket instead of the HTTP bridge.
func ResponsesUsesNativeWebSocket(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c == nil || info == nil || !common.GetContextKeyBool(c, appconstant.ContextKeyResponsesWebSocketIngress) {
		return false
	}
	mode := strings.TrimSpace(info.ChannelOtherSettings.ResponsesWebSocketV2Mode)
	return mode == model.UpstreamOpenAIWSModeContextPool || mode == model.UpstreamOpenAIWSModePassthrough ||
		(mode == "" && info.ChannelOtherSettings.ResponsesWebSocketV2Enabled)
}

// shouldApplyCodexHTTPReplay distinguishes the HTTP bridge from native
// Responses WebSocket turns. An ingress request with an explicit HTTP bridge
// mode still needs the stateless replay contract; unknown ingress modes retain
// the historical WebSocket behavior until their transport is identified.
func shouldApplyCodexHTTPReplay(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c == nil || info == nil || !common.GetContextKeyBool(c, appconstant.ContextKeyResponsesWebSocketIngress) {
		return true
	}
	return strings.TrimSpace(info.ChannelOtherSettings.ResponsesWebSocketV2Mode) == model.UpstreamOpenAIWSModeHTTPBridge
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	switch info.RelayMode {
	case relayconstant.RelayModeAlphaSearch:
		return nil, types.NewError(errors.New("codex channel: alpha search response should be handled by AlphaSearchHelper"), types.ErrorCodeInvalidRequest)
	case relayconstant.RelayModeResponsesCompact:
		return openai.OaiResponsesCompactionHandler(c, info, resp)
	case relayconstant.RelayModeResponses:
		if info.IsStream {
			return openai.OaiResponsesStreamHandler(c, info, resp)
		}
		return openai.OaiResponsesSSEToNonStreamHandler(c, info, resp)
	default:
		return nil, types.NewError(errors.New("codex channel: endpoint not supported"), types.ErrorCodeInvalidRequest)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	var path string
	switch info.RelayMode {
	case relayconstant.RelayModeResponses:
		path = "/backend-api/codex/responses"
	case relayconstant.RelayModeResponsesCompact:
		path = "/backend-api/codex/responses/compact"
	case relayconstant.RelayModeAlphaSearch:
		path = "/backend-api/codex/alpha/search"
	default:
		return "", errors.New("codex channel: only /v1/responses, /v1/responses/compact and /v1/alpha/search are supported")
	}
	return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, path, info.ChannelType), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	for _, name := range []string{
		"session_id", "conversation_id", "x-codex-turn-state", "x-codex-turn-metadata",
		"x-codex-beta-features", "x-codex-window-id", "x-codex-installation-id", "User-Agent",
	} {
		if value := strings.TrimSpace(c.GetHeader(name)); value != "" && req.Get(name) == "" {
			if name == "session_id" || name == "conversation_id" {
				value = isolateCodexSessionHeader(c, value)
			}
			req.Set(name, value)
		}
	}
	// HTTP and the client-WS/SSE bridge need a stable upstream identity even
	// when the client only supplies prompt_cache_key in the request body.
	// Native upstream WebSocket connections establish identity at handshake
	// time and must retain their existing header behavior.
	if info != nil && !ResponsesUsesNativeWebSocket(c, info) {
		if promptCacheKey := parsePromptCacheKey(info.Request); promptCacheKey != "" {
			isolated := isolateCodexSessionHeader(c, promptCacheKey)
			req.Set("session_id", isolated)
			req.Set("conversation_id", isolated)
		}
	}
	// Native Responses WS conveys Lite per turn through client_metadata. HTTP
	// and the client-WS/SSE bridge need the equivalent real request header.
	if info != nil && info.RelayMode == relayconstant.RelayModeResponses &&
		!ResponsesUsesNativeWebSocket(c, info) && IsResponsesLiteHeader(c.GetHeader(ResponsesLiteHeader)) {
		req.Set(ResponsesLiteHeader, "true")
	}

	key := strings.TrimSpace(info.ApiKey)
	if !strings.HasPrefix(key, "{") {
		return errors.New("codex channel: key must be a JSON object")
	}

	oauthKey, err := ParseOAuthKey(key)
	if err != nil {
		return err
	}

	accessToken := strings.TrimSpace(oauthKey.AccessToken)
	accountID := strings.TrimSpace(oauthKey.AccountID)

	if accessToken == "" {
		return errors.New("codex channel: access_token is required")
	}
	if accountID == "" {
		return errors.New("codex channel: account_id is required")
	}

	req.Set("Authorization", "Bearer "+accessToken)
	req.Set("chatgpt-account-id", accountID)

	// Establish the same baseline identity used by probes. Finalization runs
	// again after header overrides so OAuth requests cannot drift per account.
	service.ApplyCodexOutboundIdentity(*req)

	// chatgpt.com/backend-api/codex/responses is strict about Content-Type.
	// Clients may omit it or include parameters like `application/json; charset=utf-8`,
	// which can be rejected by the upstream. Force the exact media type.
	req.Set("Content-Type", "application/json")
	if info.RelayMode == relayconstant.RelayModeResponses {
		req.Set("Accept", "text/event-stream")
	} else if req.Get("Accept") == "" {
		req.Set("Accept", "application/json")
	}

	return nil
}

func parsePromptCacheKey(request dto.Request) string {
	var raw json.RawMessage
	switch value := request.(type) {
	case *dto.OpenAIResponsesRequest:
		if value != nil {
			raw = value.PromptCacheKey
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var key string
	if err := common.Unmarshal(raw, &key); err != nil {
		return ""
	}
	key = strings.TrimSpace(key)
	if strings.ContainsAny(key, "\r\n") {
		return ""
	}
	return key
}

func isolateCodexSessionHeader(c *gin.Context, value string) string {
	value = strings.TrimSpace(value)
	if c == nil || value == "" {
		return value
	}
	tokenID := common.GetContextKeyInt(c, appconstant.ContextKeyTokenId)
	userID := common.GetContextKeyInt(c, appconstant.ContextKeyUserId)
	accountNamespace := ""
	if selection, ok := common.GetContextKeyType[*service.UpstreamAccountSelection](c, appconstant.ContextKeyUpstreamAccountSelection); ok && selection != nil &&
		selection.Account.Platform == appconstant.UpstreamPlatformOpenAI && selection.Account.Type == appconstant.UpstreamAccountTypeOAuth {
		if seed, seeded := service.CodexFingerprintSeed(selection.Account.Extra); seeded {
			accountNamespace = "seed:" + seed
		} else {
			accountNamespace = firstCredentialString(selection.Credentials, "account_id", "chatgpt_account_id")
		}
	}
	if tokenID <= 0 && userID <= 0 && accountNamespace == "" {
		return value
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s:%s", userID, tokenID, accountNamespace, value)))
	return fmt.Sprintf("%x", sum[:])
}
