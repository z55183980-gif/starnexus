package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func runDistributeWithHeaders(t *testing.T, method, path, body, usingGroup, userGroup, specificChannelID string, headers map[string]string) (*httptest.ResponseRecorder, int, *gin.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())

	selectedChannelID := 0
	var capturedCtx *gin.Context
	recorder := httptest.NewRecorder()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, usingGroup)
		common.SetContextKey(c, constant.ContextKeyUserGroup, userGroup)
		if specificChannelID != "" {
			common.SetContextKey(c, constant.ContextKeyTokenSpecificChannelId, specificChannelID)
		}
		c.Next()
	})
	router.Use(Distribute())
	router.Any("/*any", func(c *gin.Context) {
		selectedChannelID = common.GetContextKeyInt(c, constant.ContextKeyChannelId)
		capturedCtx = c
		c.JSON(http.StatusOK, gin.H{"channel_id": selectedChannelID})
	})

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	router.ServeHTTP(recorder, req)
	return recorder, selectedChannelID, capturedCtx
}

func TestDistributeClaudeClientLimitMergedRedirectWithProbe(t *testing.T) {
	prio92 := int64(100)
	ch92 := model.Channel{
		Id:               92,
		Name:             "Claude测试-V3.0",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-92",
		Status:           common.ChannelStatusEnabled,
		Group:            "满血CLAUDE优惠,ZS专用CLAUDE",
		Models:           "claude-opus-5-5,claude-sonnet-5-5,claude-fable-5-2",
		Priority:         &prio92,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}
	ch92.SetOtherSettings(dto.ChannelOtherSettings{
		ClaudeMessagesOnly:     true,
		ClaudeClientLimitMode:  dto.ClaudeClientLimitModeHeaderOnly,
		ProbeRedirectChannelId: 15,
	})

	prio15 := int64(0)
	ch15 := model.Channel{
		Id:               15,
		Name:             "AIR CLAUDE满缓存",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-15",
		Status:           common.ChannelStatusEnabled,
		Group:            "claud 满缓存",
		Models:           "claude-opus-5-5,claude-sonnet-5-5",
		Priority:         &prio15,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}

	setupClaudeMessagesOnlyTestDB(t, []model.Channel{ch92, ch15})

	ordinaryOpus := `{"model":"claude-opus-5-5","max_tokens":4096,"messages":[{"role":"user","content":"hello"}]}`
	probeSonnet := `{"model":"claude-sonnet-5-5","max_tokens":1,"messages":[{"role":"user","content":"."}]}`
	ordinaryFable := `{"model":"claude-fable-5-2","max_tokens":4096,"messages":[{"role":"user","content":"hello"}]}`

	// 1. Official CLI ordinary request stays on Channel 92.
	rec, selectedID, ctx := runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", ordinaryOpus, "满血CLAUDE优惠", "满血CLAUDE优惠", "", map[string]string{
		"User-Agent":        "claude-cli/2.1.335 (external, cli)",
		"anthropic-version": "2023-06-01",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 92, selectedID)
	require.False(t, common.GetContextKeyBool(ctx, constant.ContextKeyClaudeClientRedirected))

	// 2. Official Desktop Code availability probe redirects to Channel 15 WITH one-shot fallback to 92.
	rec, selectedID, ctx = runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", probeSonnet, "满血CLAUDE优惠", "满血CLAUDE优惠", "", map[string]string{
		"User-Agent":        "claude-cli/2.1.345 (external, claude-desktop-3p, agent-sdk/0.3.345)",
		"anthropic-version": "2023-06-01",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 15, selectedID)
	require.True(t, ArmProbeRedirectFallback(ctx, false, types.NewErrorWithStatusCode(errors.New("502"), types.ErrorCodeBadResponse, http.StatusBadGateway)))

	// 3. Non-whitelisted clients (Go-http-client, orca, omp) redirect to Channel 15 WITHOUT fallback to 92,
	//    and subsequent retry filter strictly excludes Channel 92.
	for _, ua := range []string{
		"Go-http-client/2.0",
		"claude-cli/2.1.337 (external, orca, agent-sdk/0.3.330)",
		"omp/19.4.9",
		"deepseek-harness/0.2.2-rc.5",
	} {
		rec, selectedID, ctx = runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", ordinaryOpus, "满血CLAUDE优惠", "满血CLAUDE优惠", "", map[string]string{
			"User-Agent":        ua,
			"anthropic-version": "2023-06-01",
		})
		require.Equal(t, http.StatusOK, rec.Code, "ua=%s", ua)
		require.Equal(t, 15, selectedID, "ua=%s", ua)
		require.True(t, common.GetContextKeyBool(ctx, constant.ContextKeyClaudeClientRedirected), "ua=%s", ua)
		require.False(t, ArmProbeRedirectFallback(ctx, false, types.NewErrorWithStatusCode(errors.New("502"), types.ErrorCodeBadResponse, http.StatusBadGateway)), "ua=%s must not fall back to source channel", ua)
		// Retry filter must reject Channel 92 so retry never leaks back onto it.
		retryFilter := service.ChannelFilterForContext(ctx, "/v1/messages", "claude-opus-5-5")
		cached92, err := model.CacheGetChannel(92)
		require.NoError(t, err)
		require.False(t, retryFilter(cached92), "retry filter must exclude channel 92 for redirected ua=%s", ua)
	}

	// 4. Non-whitelisted client requesting a model not served by Channel 15 returns 403 (never leaks to 92).
	rec, selectedID, _ = runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", ordinaryFable, "满血CLAUDE优惠", "满血CLAUDE优惠", "", map[string]string{
		"User-Agent":        "Go-http-client/2.0",
		"anthropic-version": "2023-06-01",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, 0, selectedID)

	// 5. Pinned specific channel 92 rejects non-whitelisted client with 403.
	rec, selectedID, _ = runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", ordinaryOpus, "满血CLAUDE优惠", "满血CLAUDE优惠", "92", map[string]string{
		"User-Agent":        "Go-http-client/2.0",
		"anthropic-version": "2023-06-01",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, 0, selectedID)
}

func TestDistributeClaudeClientLimitWithoutRedirectFallsBackOrRejects403(t *testing.T) {
	prio92 := int64(100)
	ch92 := model.Channel{
		Id:               92,
		Name:             "Claude测试-V3.0",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-92",
		Status:           common.ChannelStatusEnabled,
		Group:            "满血CLAUDE优惠",
		Models:           "claude-opus-5-5",
		Priority:         &prio92,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}
	ch92.SetOtherSettings(dto.ChannelOtherSettings{
		ClaudeClientLimitMode: dto.ClaudeClientLimitModeHeaderOnly,
	})

	ordinaryOpus := `{"model":"claude-opus-5-5","max_tokens":4096,"messages":[{"role":"user","content":"hello"}]}`

	// Without any backup channel, returns 403.
	setupClaudeMessagesOnlyTestDB(t, []model.Channel{ch92})
	rec, selectedID, _ := runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", ordinaryOpus, "满血CLAUDE优惠", "满血CLAUDE优惠", "", map[string]string{
		"User-Agent":        "omp/19.4.9",
		"anthropic-version": "2023-06-01",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, 0, selectedID)

	// With an unrestricted lower-priority channel in the same group, automatically selects it.
	prio20 := int64(10)
	ch20 := model.Channel{
		Id:               20,
		Name:             "Backup",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-20",
		Status:           common.ChannelStatusEnabled,
		Group:            "满血CLAUDE优惠",
		Models:           "claude-opus-5-5",
		Priority:         &prio20,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}
	setupClaudeMessagesOnlyTestDB(t, []model.Channel{ch92, ch20})
	rec, selectedID, _ = runDistributeWithHeaders(t, http.MethodPost, "/v1/messages", ordinaryOpus, "满血CLAUDE优惠", "满血CLAUDE优惠", "", map[string]string{
		"User-Agent":        "omp/19.4.9",
		"anthropic-version": "2023-06-01",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 20, selectedID)
}
