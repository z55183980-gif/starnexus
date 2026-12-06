package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIsAvailabilityProbeBody(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{
			name: "check-cx arithmetic challenge",
			body: `{"model":"claude-sonnet-5-5","max_tokens":50,"messages":[{"role":"user","content":"Calculate and respond with ONLY the number, nothing else.\n\nQ: 3 + 5 = ?\nA: 8\n\nQ: 12 - 7 = ?\nA: 5\n\nQ: 9 + 4 = ?\nA:"}]}`,
			want: true,
		},
		{
			name: "single dot ping with max_tokens 1",
			body: `{"model":"claude-sonnet-5-5","max_tokens":1,"messages":[{"role":"user","content":"."}]}`,
			want: true,
		},
		{
			name: "text block array and short system",
			body: `{"model":"claude-sonnet-5-5","max_tokens":10,"system":[{"type":"text","text":"Be brief."}],"messages":[{"role":"user","content":[{"type":"text","text":"ping"}]}]}`,
			want: true,
		},
		{
			name: "openai chat completions probe",
			body: `{"model":"claude-sonnet-5-5","max_completion_tokens":5,"stream":false,"messages":[{"role":"system","content":"x"},{"role":"user","content":"hi"}]}`,
			want: true,
		},
		{
			name: "empty tools array is still a probe",
			body: `{"model":"claude-sonnet-5-5","max_tokens":1,"tools":[],"messages":[{"role":"user","content":"."}]}`,
			want: true,
		},
		{
			name: "streaming",
			body: `{"model":"claude-sonnet-5-5","max_tokens":1,"stream":true,"messages":[{"role":"user","content":"."}]}`,
		},
		{
			name: "max_tokens above limit",
			body: `{"model":"claude-sonnet-5-5","max_tokens":65,"messages":[{"role":"user","content":"."}]}`,
		},
		{
			name: "max_tokens missing",
			body: `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"."}]}`,
		},
		{
			name: "max_tokens not a number",
			body: `{"model":"claude-sonnet-5-5","max_tokens":"1","messages":[{"role":"user","content":"."}]}`,
		},
		{
			name: "has tools",
			body: `{"model":"claude-sonnet-5-5","max_tokens":1,"tools":[{"name":"t","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"."}]}`,
		},
		{
			name: "multi turn",
			body: `{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`,
		},
		{
			name: "two user messages",
			body: `{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[{"role":"user","content":"a"},{"role":"user","content":"c"}]}`,
		},
		{
			name: "image block",
			body: `{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}},{"type":"text","text":"?"}]}]}`,
		},
		{
			name: "empty user text",
			body: `{"model":"claude-sonnet-5-5","max_tokens":1,"messages":[{"role":"user","content":""}]}`,
		},
		{
			name: "long user text",
			body: `{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[{"role":"user","content":"` + strings.Repeat("a", probeMaxTextRunes+1) + `"}]}`,
		},
		{
			name: "long system prompt",
			body: `{"model":"claude-sonnet-5-5","max_tokens":10,"system":"` + strings.Repeat("s", probeMaxTextRunes+1) + `","messages":[{"role":"user","content":"."}]}`,
		},
		{
			name: "invalid json",
			body: `{"model":`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isAvailabilityProbeBody([]byte(tc.body)))
		})
	}
}

const (
	probeTestGroup        = "满血CLAUDE"
	probeTestSourceID     = 92
	probeTestTargetID     = 300
	probeTestPlainID      = 93
	probeTestProbeBody    = `{"model":"claude-sonnet-5-5","max_tokens":1,"messages":[{"role":"user","content":"."}]}`
	probeTestOrdinaryBody = `{"model":"claude-sonnet-5-5","max_tokens":4096,"messages":[{"role":"user","content":"hello"}]}`
)

func probeTestChannel(id int, group string, models string, prio int64, redirectID int) model.Channel {
	ch := model.Channel{
		Id:               id,
		Name:             "probe-test",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-test",
		Status:           common.ChannelStatusEnabled,
		Group:            group,
		Models:           models,
		Priority:         &prio,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}
	if redirectID > 0 {
		ch.SetOtherSettings(dto.ChannelOtherSettings{ProbeRedirectChannelId: redirectID})
	}
	return ch
}

func TestDistributeRedirectsProbeFromConfiguredChannel(t *testing.T) {
	setupClaudeMessagesOnlyTestDB(t, []model.Channel{
		probeTestChannel(probeTestSourceID, probeTestGroup, "claude-sonnet-5-5", 100, probeTestTargetID),
		// The redirect channel is outside the user's group so it never takes
		// ordinary traffic.
		probeTestChannel(probeTestTargetID, "probe-internal", "claude-sonnet-5-5", 0, 0),
	})

	rec, selectedID := runDistributeRequest(t, http.MethodPost, "/v1/messages", probeTestProbeBody, probeTestGroup, probeTestGroup, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, probeTestTargetID, selectedID)

	rec, selectedID = runDistributeRequest(t, http.MethodPost, "/v1/chat/completions", `{"model":"claude-sonnet-5-5","max_tokens":1,"messages":[{"role":"user","content":"."}]}`, probeTestGroup, probeTestGroup, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, probeTestTargetID, selectedID)

	rec, selectedID = runDistributeRequest(t, http.MethodPost, "/v1/messages", probeTestOrdinaryBody, probeTestGroup, probeTestGroup, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, probeTestSourceID, selectedID)

	// count_tokens is not a probe path.
	rec, selectedID = runDistributeRequest(t, http.MethodPost, "/v1/messages/count_tokens", probeTestProbeBody, probeTestGroup, probeTestGroup, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, probeTestSourceID, selectedID)

	// A token pinned to a specific channel is never redirected.
	rec, selectedID = runDistributeRequest(t, http.MethodPost, "/v1/messages", probeTestProbeBody, probeTestGroup, probeTestGroup, "92")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, probeTestSourceID, selectedID)
}

func TestDistributeLeavesChannelsWithoutRedirectSettingAlone(t *testing.T) {
	setupClaudeMessagesOnlyTestDB(t, []model.Channel{
		probeTestChannel(probeTestPlainID, probeTestGroup, "claude-sonnet-5-5", 100, 0),
		probeTestChannel(probeTestTargetID, "probe-internal", "claude-sonnet-5-5", 0, 0),
	})

	rec, selectedID := runDistributeRequest(t, http.MethodPost, "/v1/messages", probeTestProbeBody, probeTestGroup, probeTestGroup, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, probeTestPlainID, selectedID)
}

func TestDistributeSkipsUnusableRedirectChannel(t *testing.T) {
	disabled := probeTestChannel(probeTestTargetID, "probe-internal", "claude-sonnet-5-5", 0, 0)
	disabled.Status = common.ChannelStatusManuallyDisabled
	cases := []struct {
		name   string
		target model.Channel
	}{
		{name: "disabled", target: disabled},
		{name: "model not listed", target: probeTestChannel(probeTestTargetID, "probe-internal", "claude-opus-5-5", 0, 0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupClaudeMessagesOnlyTestDB(t, []model.Channel{
				probeTestChannel(probeTestSourceID, probeTestGroup, "claude-sonnet-5-5", 100, probeTestTargetID),
				tc.target,
			})
			rec, selectedID := runDistributeRequest(t, http.MethodPost, "/v1/messages", probeTestProbeBody, probeTestGroup, probeTestGroup, "")
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, probeTestSourceID, selectedID)
		})
	}

	t.Run("missing", func(t *testing.T) {
		setupClaudeMessagesOnlyTestDB(t, []model.Channel{
			probeTestChannel(probeTestSourceID, probeTestGroup, "claude-sonnet-5-5", 100, probeTestTargetID),
		})
		rec, selectedID := runDistributeRequest(t, http.MethodPost, "/v1/messages", probeTestProbeBody, probeTestGroup, probeTestGroup, "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, probeTestSourceID, selectedID)
	})
}

func TestProbeRedirectFallbackIsOneShot(t *testing.T) {
	setupClaudeMessagesOnlyTestDB(t, []model.Channel{
		probeTestChannel(probeTestSourceID, probeTestGroup, "claude-sonnet-5-5", 100, probeTestTargetID),
		probeTestChannel(probeTestTargetID, "probe-internal", "claude-sonnet-5-5", 0, 0),
	})
	gin.SetMode(gin.TestMode)
	upstreamErr := types.NewErrorWithStatusCode(errors.New("upstream failed"), types.ErrorCodeBadResponse, http.StatusBadGateway)

	newContext := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		return c
	}

	// Not redirected: nothing to arm.
	c := newContext()
	require.False(t, ArmProbeRedirectFallback(c, false, upstreamErr))
	require.Nil(t, TakeProbeRedirectFallbackChannel(c, nil))

	// Response bytes already sent: no fallback.
	c = newContext()
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, probeTestSourceID)
	require.False(t, ArmProbeRedirectFallback(c, true, upstreamErr))

	// Partial managed response: no fallback.
	c = newContext()
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, probeTestSourceID)
	partial := types.NewErrorWithStatusCode(errors.New("partial"), types.ErrorCode("managed_partial_response"), http.StatusBadGateway)
	require.False(t, ArmProbeRedirectFallback(c, false, partial))

	// Client already gone: no fallback.
	c = newContext()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, probeTestSourceID)
	require.False(t, ArmProbeRedirectFallback(c, false, upstreamErr))

	// Armed exactly once; the source channel is handed out exactly once.
	c = newContext()
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, probeTestSourceID)
	require.True(t, ArmProbeRedirectFallback(c, false, upstreamErr))
	require.False(t, ArmProbeRedirectFallback(c, false, upstreamErr))
	fallback := TakeProbeRedirectFallbackChannel(c, nil)
	require.NotNil(t, fallback)
	require.Equal(t, probeTestSourceID, fallback.Id)
	require.Nil(t, TakeProbeRedirectFallbackChannel(c, nil))

	// A filter that rejects the source consumes the fallback without using it.
	c = newContext()
	common.SetContextKey(c, constant.ContextKeyProbeRedirectSourceChannelId, probeTestSourceID)
	require.True(t, ArmProbeRedirectFallback(c, false, upstreamErr))
	require.Nil(t, TakeProbeRedirectFallbackChannel(c, func(*model.Channel) bool { return false }))
	require.Nil(t, TakeProbeRedirectFallbackChannel(c, nil))
}
