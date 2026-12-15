package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestClassifyClaudeUserAgent(t *testing.T) {
	cases := []struct {
		ua   string
		want string
	}{
		{"claude-cli/2.1.335 (external, cli)", dto.ClaudeClientCLI},
		{"claude-cli/2.1.345 (external, claude-desktop-3p, agent-sdk/0.3.345)", dto.ClaudeClientDesktop3P},
		{"claude-cli/2.1.335 (external, local-agent, agent-sdk/0.3.335)", dto.ClaudeClientLocalAgent},
		{"claude-cli/2.1.336 (external, claude-vscode, agent-sdk/0.3.336)", dto.ClaudeClientVSCode},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Claude/18.19841.1 Chrome/156.0.8078.100 Electron/45.4.1 Safari/537.36", dto.ClaudeClientDesktopElectron},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Claude/18.35363.2 Chrome/156.0.8078.129 Electron/45.6.1 Safari/537.36 MSIX", dto.ClaudeClientDesktopElectron},
		{"claude-cli/2.1.337 (external, orca, agent-sdk/0.3.330)", "orca"},
		{"claude-cli/2.1.325 (external, t3-code, agent-sdk/0.3.321)", "t3-code"},
		{"claude-cli/2.1.206 (external, sdk-cli)", "sdk-cli"},
		{"claude-cli/2.1.314 (external, sdk-ts, agent-sdk/0.3.280)", "sdk-ts"},
		{"Go-http-client/2.0", "go-http-client"},
		{"omp/19.4.9", "omp"},
		{"deepseek-harness/0.2.2-rc.5 (+https://github.com/deepseek-ai/deepseek-harness) dsh-profile/headless", "deepseek-harness"},
		{"python-requests/2.32.5", "python"},
		{"OpenAI/Python 2.24.0", "python"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36", "other"},
		{"", "empty"},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, ClassifyClaudeUserAgent(tc.ua), "ua=%q", tc.ua)
	}
}

func makeClaudeTestContext(path, ua, anthropicVersion, body string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if anthropicVersion != "" {
		req.Header.Set("anthropic-version", anthropicVersion)
	}
	c.Request = req
	return c
}

func TestEvaluateClaudeClientLimitHeaderOnly(t *testing.T) {
	ch := &model.Channel{Id: 92, Type: constant.ChannelTypeAnthropic}
	ch.SetOtherSettings(dto.ChannelOtherSettings{
		ClaudeClientLimitMode: dto.ClaudeClientLimitModeHeaderOnly,
	})

	// Official CLI without X-App / anthropic-beta still passes.
	res := EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", "claude-cli/2.1.335 (external, cli)", "2023-06-01", `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`), ch)
	require.True(t, res.Enabled && res.Allowed)
	require.Equal(t, dto.ClaudeClientCLI, res.ClientType)

	// Official desktop-3p & local-agent & count_tokens pass.
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages/count_tokens", "claude-cli/2.1.345 (external, claude-desktop-3p, agent-sdk/0.3.345)", "2023-06-01", `{"model":"claude-opus-5-5","messages":[]}`), ch)
	require.True(t, res.Allowed)
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", "claude-cli/2.1.335 (external, local-agent, agent-sdk/0.3.335)", "2023-06-01", `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`), ch)
	require.True(t, res.Allowed)

	// Official Electron small probe passes without anthropic-version.
	electronUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Claude/18.35363.2 Chrome/156.0.8078.129 Electron/45.6.1 Safari/537.36 MSIX"
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", electronUA, "", `{"model":"claude-sonnet-5-5","max_tokens":16,"messages":[{"role":"user","content":"ping"}]}`), ch)
	require.True(t, res.Allowed)
	require.Equal(t, dto.ClaudeClientDesktopElectron, res.ClientType)

	// Spoofed Electron UA with tools is rejected.
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", electronUA, "", `{"model":"claude-sonnet-5-5","max_tokens":4096,"tools":[{"name":"bash"}],"messages":[{"role":"user","content":"run"}]}`), ch)
	require.False(t, res.Allowed)
	require.Equal(t, "electron_non_probe", res.Reason)

	// Non-whitelisted clients are rejected.
	for _, tc := range []struct {
		ua   string
		want string
	}{
		{"Go-http-client/2.0", "go-http-client"},
		{"claude-cli/2.1.337 (external, orca, agent-sdk/0.3.330)", "orca"},
		{"omp/19.4.9", "omp"},
		{"deepseek-harness/0.2.2-rc.5", "deepseek-harness"},
		{"claude-cli/2.1.336 (external, claude-vscode, agent-sdk/0.3.336)", dto.ClaudeClientVSCode},
		{"claude-cli/2.1.206 (external, sdk-cli)", "sdk-cli"},
	} {
		r := EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", tc.ua, "2023-06-01", `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`), ch)
		require.False(t, r.Allowed, "ua=%s", tc.ua)
		require.Equal(t, tc.want, r.ClientType)
		require.Equal(t, "client_not_allowed", r.Reason)
	}

	// Enabling claude-vscode explicitly permits VSCode.
	ch.SetOtherSettings(dto.ChannelOtherSettings{
		ClaudeClientLimitMode: dto.ClaudeClientLimitModeHeaderOnly,
		ClaudeAllowedClients:  []string{dto.ClaudeClientCLI, dto.ClaudeClientVSCode},
	})
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", "claude-cli/2.1.336 (external, claude-vscode, agent-sdk/0.3.336)", "2023-06-01", `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`), ch)
	require.True(t, res.Allowed)
}

func TestEvaluateClaudeClientLimitHeaderAndBody(t *testing.T) {
	ch := &model.Channel{Id: 92, Type: constant.ChannelTypeAnthropic}
	ch.SetOtherSettings(dto.ChannelOtherSettings{
		ClaudeClientLimitMode: dto.ClaudeClientLimitModeHeaderAndBody,
	})
	cliUA := "claude-cli/2.1.335 (external, cli)"

	// Spoofed CLI UA with multi-turn + tools and no metadata/billing/system markers fails.
	res := EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", cliUA, "2023-06-01",
		`{"model":"claude-opus-5-5","max_tokens":4096,"tools":[{"name":"read"}],"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`), ch)
	require.False(t, res.Allowed)
	require.Equal(t, "body_signature_mismatch", res.Reason)

	// Official JSON metadata.user_id passes.
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", cliUA, "2023-06-01",
		`{"model":"claude-opus-5-5","max_tokens":4096,"tools":[{"name":"read"}],"metadata":{"user_id":"{\"device_id\":\"abc\",\"session_id\":\"def\"}"},"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`), ch)
	require.True(t, res.Allowed)

	// Official legacy metadata.user_id passes.
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", cliUA, "2023-06-01",
		`{"model":"claude-opus-5-5","max_tokens":4096,"tools":[{"name":"read"}],"metadata":{"user_id":"user_0123456789abcdef0123456789abcdef_account__session_11111111-2222-3333-4444-555555555555"},"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`), ch)
	require.True(t, res.Allowed)

	// Official billing header passes even without metadata.
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", cliUA, "2023-06-01",
		`{"model":"claude-opus-5-5","max_tokens":4096,"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.335; cc_entrypoint=cli;"}],"tools":[{"name":"read"}],"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`), ch)
	require.True(t, res.Allowed)

	// One-shot tool-free auxiliary requests (session title, web_fetch_apply) pass without false positives.
	res = EvaluateClaudeClientLimit(makeClaudeTestContext("/v1/messages", cliUA, "2023-06-01",
		`{"model":"claude-haiku-5-5","max_tokens":200,"system":"Generate a short title","messages":[{"role":"user","content":"<session>hello</session>"}]}`), ch)
	require.True(t, res.Allowed)
}
