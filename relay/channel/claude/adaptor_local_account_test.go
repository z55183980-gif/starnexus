package claude

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestApplyClaudeCodeHeadersAddsOAuthProtocolHeaders(t *testing.T) {
	header := http.Header{}
	header.Set("anthropic-beta", "existing-beta")
	applyClaudeCodeHeaders(&header)

	require.Equal(t, "claude-cli/2.1.220 (external, cli)", header.Get("User-Agent"))
	require.Equal(t, "cli", header.Get("X-App"))
	require.Contains(t, strings.Split(header.Get("anthropic-beta"), ","), "existing-beta")
	require.Contains(t, strings.Split(header.Get("anthropic-beta"), ","), "oauth-2025-04-20")
	require.Contains(t, strings.Split(header.Get("anthropic-beta"), ","), "claude-code-20250219")
}

func TestSetupRequestHeaderForwardsClientUserAgentForAnthropicAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Request.Header.Set("User-Agent", "claude-cli/2.1.301 (external, claude-desktop-3p, agent-sdk/0.2.90)")
	c.Request.Header.Set("anthropic-version", "2023-06-01")
	c.Request.Header.Set("anthropic-beta", "prompt-caching-2024-07-31")
	common.SetContextKey(c, constant.ContextKeyUpstreamAccountPlatform, constant.UpstreamPlatformAnthropic)
	common.SetContextKey(c, constant.ContextKeyUpstreamAccountType, constant.UpstreamAccountTypeAPIKey)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "sk-site-router"},
		IsStream:    true,
	}
	reqHeaders := http.Header{}
	require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, &reqHeaders, info))

	require.Equal(t, "sk-site-router", reqHeaders.Get("x-api-key"))
	require.Empty(t, reqHeaders.Get("Authorization"))
	require.Equal(t, "claude-cli/2.1.301 (external, claude-desktop-3p, agent-sdk/0.2.90)", reqHeaders.Get("User-Agent"))
	require.Equal(t, "generation-v1", reqHeaders.Get("X-Gateway-Timing"))
	require.Equal(t, "prompt-caching-2024-07-31", reqHeaders.Get("anthropic-beta"))
}

func TestSetupRequestHeaderDoesNotLeakClientUserAgentToLegacyChannelKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Request.Header.Set("User-Agent", "custom-client/1.0")

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "sk-legacy"},
	}
	reqHeaders := http.Header{}
	require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, &reqHeaders, info))

	require.Equal(t, "sk-legacy", reqHeaders.Get("x-api-key"))
	require.Empty(t, reqHeaders.Get("User-Agent"))
}
