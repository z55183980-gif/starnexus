package service

import (
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	claudeElectronMaxBodyBytes = 32 << 10
	claudeElectronMaxTokens    = 256
	claudeAuxProbeMaxTokens    = 64
	claudeClientBodyScanMax    = 4 << 20
	claudeClientCacheCtxKey    = "_claude_client_inspection_cache"
)

var (
	claudeCliUAPattern        = regexp.MustCompile(`(?i)^claude-cli/\d+\.\d+\.\d+\b(?:\s*\(([^)]*)\))?`)
	claudeElectronUAPattern   = regexp.MustCompile(`(?i)Mozilla/5\.0\b.*\bClaude/\d+\.\d+\.\d+\b.*\bElectron/\d+\.\d+\.\d+\b`)
	claudeLegacyUserIDPattern = regexp.MustCompile(`^user_[0-9a-fA-F]{32,}_account_[^_]*_session_[0-9a-fA-F-]+$`)
)

var claudeOfficialSystemPrefixes = []string{
	"You are Claude Code,",
	"You are a Claude agent,",
	"You are an agent for Claude Code,",
	"You are a file search specialist for Claude Code,",
	"You are a security monitor for autonomous AI coding agents.",
	"You are a helpful AI assistant tasked with summarizing conversations.",
	"You are naming a coding session",
}

// ClaudeClientLimitResult describes whether a request satisfies a channel's
// Claude client whitelist settings.
type ClaudeClientLimitResult struct {
	Enabled    bool
	Allowed    bool
	ClientType string
	Mode       string
	Reason     string
}

type claudeBodyInspection struct {
	checked             bool
	validJSON           bool
	bodySize            int64
	hasTools            bool
	messageCount        int
	maxTokens           int64
	hasOfficialMetadata bool
	hasBillingHeader    bool
	hasOfficialSystem   bool
}

type claudeRequestInspection struct {
	clientType string
	hasVersion bool
	body       claudeBodyInspection
}

// ClassifyClaudeUserAgent categorizes an HTTP User-Agent into either one of
// the official Claude client identifiers or a descriptive non-official bucket
// for admin observability.
func ClassifyClaudeUserAgent(ua string) string {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return "empty"
	}
	if match := claudeCliUAPattern.FindStringSubmatch(trimmed); match != nil {
		rawParens := strings.TrimSpace(match[1])
		if rawParens == "" {
			return "claude-cli-unknown"
		}
		var entrypoint string
		for _, part := range strings.Split(rawParens, ",") {
			token := strings.ToLower(strings.TrimSpace(part))
			if token == "" || token == "external" || strings.HasPrefix(token, "agent-sdk/") {
				continue
			}
			switch token {
			case dto.ClaudeClientCLI:
				return dto.ClaudeClientCLI
			case dto.ClaudeClientDesktop3P:
				return dto.ClaudeClientDesktop3P
			case dto.ClaudeClientLocalAgent:
				return dto.ClaudeClientLocalAgent
			case dto.ClaudeClientVSCode:
				return dto.ClaudeClientVSCode
			default:
				if entrypoint == "" {
					entrypoint = token
				}
			}
		}
		if entrypoint != "" {
			return entrypoint
		}
		return "claude-cli-unknown"
	}
	if claudeElectronUAPattern.MatchString(trimmed) {
		return dto.ClaudeClientDesktopElectron
	}

	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "go-http-client"):
		return "go-http-client"
	case strings.HasPrefix(lower, "omp/"):
		return "omp"
	case strings.Contains(lower, "deepseek-harness"):
		return "deepseek-harness"
	case strings.HasPrefix(lower, "openai/python") || strings.HasPrefix(lower, "asyncopenai/python") ||
		strings.HasPrefix(lower, "anthropic/python") || strings.HasPrefix(lower, "python-requests") ||
		strings.HasPrefix(lower, "python-urllib") || strings.HasPrefix(lower, "python-httpx"):
		return "python"
	case strings.HasPrefix(lower, "openai/js"):
		return "openai-js"
	case strings.HasPrefix(lower, "curl/"):
		return "curl"
	case lower == "node" || strings.HasPrefix(lower, "node/"):
		return "node"
	default:
		return "other"
	}
}

func getClaudeRequestInspection(c *gin.Context) *claudeRequestInspection {
	if c == nil || c.Request == nil {
		return &claudeRequestInspection{clientType: "empty"}
	}
	if existing, ok := c.Get(claudeClientCacheCtxKey); ok {
		if cached, ok := existing.(*claudeRequestInspection); ok && cached != nil {
			return cached
		}
	}
	ins := &claudeRequestInspection{
		clientType: ClassifyClaudeUserAgent(c.GetHeader("User-Agent")),
		hasVersion: strings.TrimSpace(c.GetHeader("anthropic-version")) != "",
	}
	c.Set(claudeClientCacheCtxKey, ins)
	return ins
}

func ensureClaudeBodyInspection(c *gin.Context, ins *claudeRequestInspection) claudeBodyInspection {
	if ins.body.checked {
		return ins.body
	}
	ins.body.checked = true
	if c == nil || c.Request == nil {
		return ins.body
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return ins.body
	}
	ins.body.bodySize = storage.Size()
	if ins.body.bodySize <= 0 || ins.body.bodySize > claudeClientBodyScanMax {
		return ins.body
	}
	raw, err := storage.Bytes()
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr == nil {
		c.Request.Body = io.NopCloser(storage)
	}
	if err != nil || !gjson.ValidBytes(raw) {
		return ins.body
	}
	ins.body = inspectClaudeRequestBody(raw)
	ins.body.checked = true
	ins.body.bodySize = int64(len(raw))
	return ins.body
}

func inspectClaudeRequestBody(body []byte) claudeBodyInspection {
	out := claudeBodyInspection{checked: true, bodySize: int64(len(body))}
	if !gjson.ValidBytes(body) {
		return out
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return out
	}
	out.validJSON = true
	if tools := root.Get("tools"); tools.IsArray() && len(tools.Array()) > 0 {
		out.hasTools = true
	}
	if msgs := root.Get("messages"); msgs.IsArray() {
		out.messageCount = len(msgs.Array())
	}
	if mt := root.Get("max_tokens"); mt.Type == gjson.Number {
		out.maxTokens = mt.Int()
	}
	if uid := root.Get("metadata.user_id"); uid.Type == gjson.String {
		out.hasOfficialMetadata = isOfficialClaudeMetadataUserID(uid.String())
	}
	if sys := root.Get("system"); sys.Exists() && sys.Type != gjson.Null {
		checkSystemText := func(text string) {
			trimmed := strings.TrimSpace(text)
			if trimmed == "" {
				return
			}
			if strings.HasPrefix(trimmed, "x-anthropic-billing-header:") ||
				strings.Contains(trimmed, "x-anthropic-billing-header:") {
				out.hasBillingHeader = true
			}
			for _, prefix := range claudeOfficialSystemPrefixes {
				if strings.HasPrefix(trimmed, prefix) {
					out.hasOfficialSystem = true
					break
				}
			}
		}
		if sys.Type == gjson.String {
			checkSystemText(sys.String())
		} else if sys.IsArray() {
			for _, item := range sys.Array() {
				if item.Get("type").String() == "text" {
					checkSystemText(item.Get("text").String())
				}
			}
		}
	}
	return out
}

func isOfficialClaudeMetadataUserID(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if claudeLegacyUserIDPattern.MatchString(s) {
		return true
	}
	if strings.HasPrefix(s, "{") && gjson.Valid(s) {
		obj := gjson.Parse(s)
		if obj.IsObject() {
			if strings.TrimSpace(obj.Get("device_id").String()) != "" ||
				strings.TrimSpace(obj.Get("session_id").String()) != "" {
				return true
			}
		}
	}
	return false
}

func isMessagesCountTokensPath(requestPath string) bool {
	path := strings.SplitN(strings.TrimSpace(requestPath), "?", 2)[0]
	path = strings.TrimSuffix(path, "/")
	return strings.HasSuffix(path, "/messages/count_tokens")
}

// EvaluateClaudeClientLimit checks whether the incoming request passes the
// channel's configured Claude client whitelist policy.
func EvaluateClaudeClientLimit(c *gin.Context, channel *model.Channel) ClaudeClientLimitResult {
	if channel == nil || channel.Type != constant.ChannelTypeAnthropic {
		return ClaudeClientLimitResult{Allowed: true}
	}
	other := channel.GetOtherSettings()
	return EvaluateClaudeClientLimitPolicy(c, other.EffectiveClaudeClientLimitMode(), other.EffectiveClaudeAllowedClients())
}

// EvaluateClaudeClientLimitPolicy evaluates an incoming request against a
// Claude client whitelist mode and allowed-client list. Used by both channel-
// level ingress checks and Anthropic account-pool routing rules.
func EvaluateClaudeClientLimitPolicy(c *gin.Context, mode string, allowedClients []string) ClaudeClientLimitResult {
	mode = dto.NormalizeClaudeClientLimitMode(mode)
	if mode == dto.ClaudeClientLimitModeOff {
		return ClaudeClientLimitResult{Allowed: true, Mode: mode}
	}

	ins := getClaudeRequestInspection(c)
	result := ClaudeClientLimitResult{
		Enabled:    true,
		ClientType: ins.clientType,
		Mode:       mode,
	}
	if c == nil || c.Request == nil || c.Request.URL == nil {
		result.Reason = "missing_request"
		return result
	}
	requestPath := c.Request.URL.Path
	if !dto.IsClaudeNativeRequestPath(requestPath) {
		result.Reason = "non_native_path"
		return result
	}

	normalizedAllowed := dto.NormalizeClaudeAllowedClients(allowedClients)
	if len(normalizedAllowed) == 0 {
		normalizedAllowed = dto.DefaultClaudeAllowedClients()
	}
	if !slices.Contains(normalizedAllowed, ins.clientType) {
		result.Reason = "client_not_allowed"
		return result
	}

	// Official Electron desktop gateway probes do not carry CLI headers; guard
	// against spoofed full chats by permitting only small tool-free probes.
	if ins.clientType == dto.ClaudeClientDesktopElectron {
		if isMessagesCountTokensPath(requestPath) {
			result.Allowed = true
			return result
		}
		body := ensureClaudeBodyInspection(c, ins)
		if !body.validJSON || body.bodySize > claudeElectronMaxBodyBytes || body.hasTools ||
			(body.maxTokens > claudeElectronMaxTokens && body.messageCount > 1) {
			result.Reason = "electron_non_probe"
			return result
		}
		result.Allowed = true
		return result
	}

	// Official claude-cli/* clients always send anthropic-version.
	if !ins.hasVersion {
		result.Reason = "missing_anthropic_version"
		return result
	}

	if mode == dto.ClaudeClientLimitModeHeaderOnly {
		result.Allowed = true
		return result
	}

	// header_and_body: keep all official auxiliary & probe requests zero-false-positive.
	if isMessagesCountTokensPath(requestPath) {
		result.Allowed = true
		return result
	}
	body := ensureClaudeBodyInspection(c, ins)
	if !body.validJSON {
		// Bodies larger than claudeClientBodyScanMax (4 MiB) are not scanned;
		// trust Layer 1 for oversized legitimate contexts rather than rejecting.
		if body.bodySize > claudeClientBodyScanMax {
			result.Allowed = true
			return result
		}
		result.Reason = "invalid_body"
		return result
	}
	// Exempt small probes and one-shot tool-free auxiliary calls (title, web_fetch_apply, etc.).
	if (body.maxTokens > 0 && body.maxTokens <= claudeAuxProbeMaxTokens) ||
		(!body.hasTools && body.messageCount <= 1) {
		result.Allowed = true
		return result
	}
	if body.hasOfficialMetadata || body.hasBillingHeader || body.hasOfficialSystem {
		result.Allowed = true
		return result
	}
	result.Reason = "body_signature_mismatch"
	return result
}

// ChannelServesModel reports whether channel lists modelName (or its normalized match).
func ChannelServesModel(channel *model.Channel, modelName string) bool {
	if channel == nil {
		return false
	}
	models := channel.GetModels()
	if slices.Contains(models, modelName) {
		return true
	}
	matchName := ratio_setting.FormatMatchingModelName(modelName)
	return matchName != modelName && slices.Contains(models, matchName)
}

// ResolveClaudeClientRedirectTarget returns the shared redirect channel
// (probe_redirect_channel_id) for a non-whitelisted Claude request when it is
// enabled, supports the request path and model, and itself allows the request.
func ResolveClaudeClientRedirectTarget(c *gin.Context, source *model.Channel, requestPath string, modelName string) *model.Channel {
	if source == nil {
		return nil
	}
	targetID := source.GetOtherSettings().ProbeRedirectChannelId
	if targetID <= 0 || targetID == source.Id {
		return nil
	}
	target, err := model.CacheGetChannel(targetID)
	if err != nil || target == nil || target.Status != common.ChannelStatusEnabled {
		return nil
	}
	if !ChannelSupportsRequestPath(target, requestPath, modelName) {
		return nil
	}
	if !ChannelServesModel(target, modelName) {
		return nil
	}
	if !EvaluateClaudeClientLimit(c, target).Allowed {
		return nil
	}
	return target
}

// ChannelAllowsClaudeClientOrCanRedirect reports whether channel can accept the
// request directly under its Claude client whitelist, or hand it off to its
// configured redirect target on initial selection.
func ChannelAllowsClaudeClientOrCanRedirect(c *gin.Context, channel *model.Channel, requestPath string, modelName string) bool {
	res := EvaluateClaudeClientLimit(c, channel)
	if !res.Enabled || res.Allowed {
		return true
	}
	// Never re-select a client-restricted channel on retries after a redirect.
	if c != nil && common.GetContextKeyBool(c, constant.ContextKeyClaudeClientRedirected) {
		return false
	}
	// A token pinned to a specific channel must not silently redirect.
	if c != nil {
		if _, pinned := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId); pinned {
			return false
		}
	}
	return ResolveClaudeClientRedirectTarget(c, channel, requestPath, modelName) != nil
}

// IsBlockedByClaudeClientLimit reports whether channel selection found no
// eligible channel because all enabled channel(s) for the requested group and
// model rejected the client under Claude client whitelist settings.
func IsBlockedByClaudeClientLimit(c *gin.Context, tokenGroup string, modelName string, requestPath string) (bool, string) {
	if c == nil || c.Request == nil {
		return false, ""
	}
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return false, ""
	}
	requiredChannelID := common.GetContextKeyInt(c, constant.ContextKeyDoubaoVideo2MaterialChannelId)
	ins := getClaudeRequestInspection(c)
	match := func(ch *model.Channel) bool {
		if ch == nil {
			return false
		}
		if requiredChannelID > 0 && ch.Id != requiredChannelID {
			return false
		}
		if !ChannelSupportsRequestPath(ch, requestPath, modelName) {
			return false
		}
		res := EvaluateClaudeClientLimit(c, ch)
		return res.Enabled && !res.Allowed
	}
	candidateModels := []string{modelName}
	if ratio_setting.IsCompactVirtualModel(modelName) {
		baseModel := ratio_setting.BaseModelFromCompactVirtualModel(modelName)
		if baseModel != "" && baseModel != modelName {
			candidateModels = append(candidateModels, baseModel)
		}
	}
	groupMatches := func(group string) bool {
		for _, candidateModel := range candidateModels {
			if model.HasEnabledChannelMatching(group, candidateModel, match) {
				return true
			}
		}
		return false
	}
	if tokenGroup == "auto" {
		if len(setting.GetAutoGroups()) == 0 {
			return false, ""
		}
		userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		for _, g := range GetUserAutoGroup(userGroup) {
			if groupMatches(g) {
				return true, ins.clientType
			}
		}
		return false, ""
	}
	if groupMatches(tokenGroup) {
		return true, ins.clientType
	}
	return false, ""
}

const (
	availabilityProbeMaxTokensLimit = 64
	availabilityProbeMaxTextRunes   = 200
	availabilityProbeMaxBodyBytes   = 16 << 10
)

func isAvailabilityProbePath(requestPath string) bool {
	path := strings.SplitN(strings.TrimSpace(requestPath), "?", 2)[0]
	path = strings.TrimSuffix(path, "/")
	return path == "/v1/messages" || path == "/v1/chat/completions"
}

// IsAvailabilityProbeRequest reports whether the HTTP request looks like an
// availability monitor probe (non-streaming, tiny max_tokens, no tools,
// single short text user message).
func IsAvailabilityProbeRequest(c *gin.Context) bool {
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
	if err != nil || storage.Size() <= 0 || storage.Size() > availabilityProbeMaxBodyBytes {
		return false
	}
	body, err := storage.Bytes()
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr == nil {
		c.Request.Body = io.NopCloser(storage)
	}
	if err != nil {
		return false
	}
	return IsAvailabilityProbeBody(body)
}

// IsAvailabilityProbeBody reports whether a Claude Messages or OpenAI Chat
// Completions JSON body matches the shape of an availability probe.
func IsAvailabilityProbeBody(body []byte) bool {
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
	if limit := maxTokens.Int(); limit <= 0 || limit > availabilityProbeMaxTokensLimit {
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
		runes, ok := availabilityProbeTextRunes(system)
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
		runes, ok := availabilityProbeTextRunes(message.Get("content"))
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
		userRunes > 0 && userRunes <= availabilityProbeMaxTextRunes &&
		systemRunes <= availabilityProbeMaxTextRunes
}

func availabilityProbeTextRunes(value gjson.Result) (int, bool) {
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
