package service

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCountTextTokenFastEstimateThreshold(t *testing.T) {
	InitTokenEncoders()
	prevThreshold := constant.TokenizerFastEstimateBytes
	t.Cleanup(func() { constant.TokenizerFastEstimateBytes = prevThreshold })

	shortText := "Hello, this is a short OpenAI prompt for exact tiktoken counting."
	exactShort := getTokenNum(getTokenEncoder("gpt-6.3-astra"), shortText)
	constant.TokenizerFastEstimateBytes = 1024
	require.Equal(t, exactShort, CountTextToken(shortText, "gpt-6.3-astra"))

	// Above threshold: prose/JSON uses fast linear estimation within reasonable range of tiktoken.
	largeProse := strings.Repeat(`{"role":"user","content":"please inspect latency metrics and streaming buffer"}`+"\n", 30)
	require.Greater(t, len(largeProse), 1024)
	fastProse := CountTextToken(largeProse, "gpt-6.3-astra")
	require.Greater(t, fastProse, 200)
	require.Equal(t, fastEstimateLargeOpenAITextTokens("gpt-6.3-astra", largeProse), fastProse)

	// Long contiguous non-whitespace payload (e.g. base64/minified data) must respect the byte floor.
	contiguous := strings.Repeat("ABCD1234", 512) // 4096 bytes, no spaces
	fastContiguous := CountTextToken(contiguous, "gpt-6.3-astra")
	require.GreaterOrEqual(t, fastContiguous, (len(contiguous)+3)/4)

	// Disabling fast threshold (<= 0) falls back to exact tiktoken even for larger text.
	constant.TokenizerFastEstimateBytes = 0
	exactLarge := getTokenNum(getTokenEncoder("gpt-6.3-astra"), largeProse)
	require.Equal(t, exactLarge, CountTextToken(largeProse, "gpt-6.3-astra"))
}

func TestEstimateRequestTokenSkipsRemoteAudioURLFetch(t *testing.T) {
	InitTokenEncoders()
	prevCountToken := constant.CountToken
	prevGetMediaToken := constant.GetMediaToken
	prevGetMediaTokenNotStream := constant.GetMediaTokenNotStream
	t.Cleanup(func() {
		constant.CountToken = prevCountToken
		constant.GetMediaToken = prevGetMediaToken
		constant.GetMediaTokenNotStream = prevGetMediaTokenNotStream
	})

	constant.CountToken = true
	constant.GetMediaToken = true
	constant.GetMediaTokenNotStream = true

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-6.3-astra")

	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    true,
	}
	meta := &types.TokenCountMeta{
		CombineText: "describe this audio",
		Files: []*types.FileMeta{
			{
				FileType: types.FileTypeAudio,
				Source:   types.NewFileSourceFromData("http://127.0.0.1:1/unreachable.mp3", ""),
			},
		},
	}

	tokens, err := EstimateRequestToken(c, meta, info)
	require.NoError(t, err)
	require.GreaterOrEqual(t, tokens, 256)
}
