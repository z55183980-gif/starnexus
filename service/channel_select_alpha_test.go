package service

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/require"
)

func TestChannelSupportsRequestPathAlphaSearch(t *testing.T) {
	const modelName = "gpt-5.6-sol"
	require.True(t, ChannelSupportsRequestPath(&model.Channel{Type: constant.ChannelTypeCodex}, "/v1/alpha/search", modelName))
	require.True(t, ChannelSupportsRequestPath(&model.Channel{Type: constant.ChannelTypeSub2API}, "/v1/alpha/search", modelName))
	require.True(t, ChannelSupportsRequestPath(&model.Channel{Type: constant.ChannelTypeNewAPI}, "/v1/alpha/search", modelName))
	require.False(t, ChannelSupportsRequestPath(&model.Channel{Type: constant.ChannelTypeOpenAI}, "/v1/alpha/search", modelName))
	openAI := &model.Channel{Type: constant.ChannelTypeOpenAI}
	openAI.SetOtherSettings(dto.ChannelOtherSettings{AlphaSearchEnabled: true})
	require.True(t, ChannelSupportsRequestPath(openAI, "/v1/alpha/search", modelName))
	require.True(t, ChannelSupportsRequestPath(&model.Channel{Type: constant.ChannelTypeOpenAI}, "/v1/responses", modelName))
	require.False(t, ChannelSupportsRequestPath(nil, "/v1/alpha/search", modelName))
	require.NotNil(t, ChannelFilterForRequestPath("/v1/alpha/search", modelName))

	advanced := &model.Channel{Type: constant.ChannelTypeAdvancedCustom}
	advanced.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
		IncomingPath: "/v1/alpha/search",
		UpstreamPath: "/v1/alpha/search",
		Models:       []string{modelName},
	}}}})
	require.True(t, ChannelSupportsRequestPath(advanced, "/v1/alpha/search", modelName))
	require.False(t, ChannelSupportsRequestPath(advanced, "/v1/alpha/search", "gpt-other"))
	require.False(t, ChannelSupportsRequestPath(advanced, "/v1/responses", modelName))
}

func TestChannelSupportsRequestPathClaudeMessagesOnly(t *testing.T) {
	const modelName = "claude-sonnet-5-5"

	defaultClaude := &model.Channel{Type: constant.ChannelTypeAnthropic}
	require.True(t, ChannelSupportsRequestPath(defaultClaude, "/v1/messages", modelName))
	require.True(t, ChannelSupportsRequestPath(defaultClaude, "/v1/chat/completions", modelName))
	require.True(t, ChannelSupportsRequestPath(defaultClaude, "/v1/responses", modelName))

	nativeOnly := &model.Channel{Type: constant.ChannelTypeAnthropic}
	nativeOnly.SetOtherSettings(dto.ChannelOtherSettings{ClaudeMessagesOnly: true})
	require.True(t, ChannelSupportsRequestPath(nativeOnly, "/v1/messages", modelName))
	require.True(t, ChannelSupportsRequestPath(nativeOnly, "/v1/messages/", modelName))
	require.True(t, ChannelSupportsRequestPath(nativeOnly, "/v1/messages/count_tokens", modelName))
	require.False(t, ChannelSupportsRequestPath(nativeOnly, "/v1/chat/completions", modelName))
	require.False(t, ChannelSupportsRequestPath(nativeOnly, "/pg/chat/completions", modelName))
	require.False(t, ChannelSupportsRequestPath(nativeOnly, "/v1/completions", modelName))
	require.False(t, ChannelSupportsRequestPath(nativeOnly, "/v1/responses", modelName))
	require.False(t, ChannelSupportsRequestPath(nativeOnly, "/v1/responses/compact", modelName))
	require.False(t, ChannelSupportsRequestPath(nativeOnly, "/v1beta/models/claude-sonnet-5-5:generateContent", modelName))
}
