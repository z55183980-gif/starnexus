package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func TestAstraReasoning(t *testing.T) {
	adaptor := &Adaptor{}
	for _, tc := range []struct{ model, effort, want string }{
		{"gpt-6.3-astra", "none", "low"},
		{"gpt-6.3-astra", "minimal", "low"},
		{"gpt-6.3-astra", "max", "max"},
		{"gpt-6.3-astra", "", ""},
		{"gpt-6.2-astra", "none", "none"},
	} {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: tc.model,
		}}
		chat := &dto.GeneralOpenAIRequest{Model: tc.model, ReasoningEffort: tc.effort}
		_, err := adaptor.ConvertOpenAIRequest(nil, info, chat)
		require.NoError(t, err)
		require.Equal(t, tc.want, chat.ReasoningEffort)

		req := dto.OpenAIResponsesRequest{Model: tc.model, Reasoning: &dto.Reasoning{Effort: tc.effort}}
		result, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, req)
		require.NoError(t, err)
		require.Equal(t, tc.want, result.(dto.OpenAIResponsesRequest).Reasoning.Effort)
		require.Equal(t, tc.effort, req.Reasoning.Effort)
	}
}

func TestAstraMaxTokensPreservesExplicitZero(t *testing.T) {
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI}}
	zero, limit := uint(0), uint(100)
	request := &dto.GeneralOpenAIRequest{Model: "gpt-6.3-astra", MaxTokens: &limit, MaxCompletionTokens: &zero}
	_, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	require.Nil(t, request.MaxTokens)
	require.Equal(t, &zero, request.MaxCompletionTokens)
}

func TestAstraPersistentReasoning(t *testing.T) {
	raw := []byte(`{"model":"gpt-6.3-astra","reasoning":{"experimental":{"persistent":{"deadline":"24h"}},"effort":"none","summary":"auto"}}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(raw, &request))
	NormalizeAstraReasoning(&request)
	require.Empty(t, request.Reasoning.Effort)
	require.Equal(t, "auto", request.Reasoning.Summary)
	require.JSONEq(t, `{"persistent":{"deadline":"24h"}}`, string(request.Reasoning.Experimental))
}
