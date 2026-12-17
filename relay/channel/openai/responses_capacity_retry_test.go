package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesStreamStagesCapacityPreludeForAccountRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_capacity\"}}\n\n" +
				"data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"type\":\"server_error\",\"code\":\"server_error\",\"message\":\"Selected model is at capacity.\"}}}\n\n",
		)),
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, usage)
	require.NotNil(t, apiErr)
	require.Equal(t, 529, apiErr.StatusCode)
	require.Empty(t, recorder.Body.String())
	require.Zero(t, info.SendResponseCount)
}

func TestResponsesStreamFlushesStagedPreludeBeforeOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_ok\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_ok\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n",
		)),
	}

	_, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "event: response.created")
	require.Contains(t, recorder.Body.String(), "event: response.output_text.delta")
	require.GreaterOrEqual(t, info.SendResponseCount, 2)
}

func TestResponsesStreamHidesMetadataPreludeAndCapacityErrorFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_capacity\"}}\n\n" +
				"data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"resp_capacity\"}}\n\n" +
				"data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"reasoning\",\"summary\":[]}}\n\n" +
				"data: {\"type\":\"response.reasoning_summary_part.added\",\"part\":{\"type\":\"summary_text\",\"text\":\"\"}}\n\n" +
				"data: {\"type\":\"error\",\"error\":{\"type\":\"service_unavailable_error\",\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\"}}\n\n" +
				"data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\"}}}\n\n",
		)),
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, usage)
	require.NotNil(t, apiErr)
	require.Equal(t, 529, apiErr.StatusCode)
	require.Empty(t, recorder.Body.String())
	require.Zero(t, info.SendResponseCount)
}

func TestResponsesStreamDoesNotHideNonCapacityFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_invalid\"}}\n\n" +
				"data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"type\":\"invalid_request_error\",\"code\":\"invalid_request\",\"message\":\"invalid input\"}}}\n\n",
		)),
	}

	_, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "response.created")
	require.Contains(t, recorder.Body.String(), "invalid_request")
	require.NotZero(t, info.SendResponseCount)
}

func TestResponsesStreamCapacityAfterOutputRewritesFatalCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{
		StartTime:    time.Now(),
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5"},
	}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_partial\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" +
				"data: {\"type\":\"error\",\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\"}}\n\n" +
				"data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\"},\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n",
		)),
	}

	_, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "partial")
	require.Contains(t, recorder.Body.String(), `"code":"server_error"`)
	require.NotContains(t, recorder.Body.String(), "server_is_overloaded")
}

func TestResponsesStreamDoesNotRetryCapacityAfterUsageWasReported(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_usage\"}}\n\n" +
				"data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\"},\"usage\":{\"input_tokens\":0,\"output_tokens\":0,\"total_tokens\":0}}}\n\n",
		)),
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.Contains(t, recorder.Body.String(), "response.created")
	require.Contains(t, recorder.Body.String(), "server_is_overloaded")
	require.NotZero(t, info.SendResponseCount)
}

func TestResponsesStreamReturnsIncompleteEOFBeforeClientOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_eof\"}}\n\n",
		)),
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, usage)
	require.NotNil(t, apiErr)
	require.Equal(t, types.ErrorCodeUpstreamStreamIncomplete, apiErr.GetErrorCode())
	require.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	require.Empty(t, recorder.Body.String())
	require.Zero(t, info.SendResponseCount)
}

func TestResponsesStreamKeepsEOFBehaviorAfterClientOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	info := &relaycommon.RelayInfo{
		StartTime:    time.Now(),
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5"},
	}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_partial_eof\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" +
				"data: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n",
		)),
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.Contains(t, recorder.Body.String(), "partial")
	require.NotZero(t, info.SendResponseCount)
}

func TestResponsesStreamKeepsEOFBehaviorOutsideAccountPool(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{StartTime: time.Now(), StreamStatus: relaycommon.NewStreamStatus()}
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_direct_eof\"}}\n\n",
		)),
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, response)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.Contains(t, recorder.Body.String(), "resp_direct_eof")
}

func TestResponsesStreamDataStartsClientOutput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data string
		want bool
	}{
		{name: "created", data: `{"type":"response.created","response":{"id":"resp_1"}}`, want: false},
		{name: "in progress", data: `{"type":"response.in_progress","response":{"id":"resp_1"}}`, want: false},
		{name: "empty reasoning item", data: `{"type":"response.output_item.added","item":{"type":"reasoning","summary":[]}}`, want: false},
		{name: "empty reasoning item done", data: `{"type":"response.output_item.done","item":{"type":"reasoning","summary":[]}}`, want: false},
		{name: "encrypted reasoning item", data: `{"type":"response.output_item.added","item":{"type":"reasoning","encrypted_content":"cipher"}}`, want: false},
		{name: "encrypted reasoning item done", data: `{"type":"response.output_item.done","item":{"type":"reasoning","encrypted_content":"cipher"}}`, want: false},
		{name: "encrypted reasoning with visible summary", data: `{"type":"response.output_item.added","item":{"type":"reasoning","encrypted_content":"cipher","summary":[{"type":"summary_text","text":"thinking"}]}}`, want: true},
		{name: "function call starts output before arguments", data: `{"type":"response.output_item.added","item":{"type":"function_call","name":"lookup","arguments":""}}`, want: true},
		{name: "custom tool call starts output before input", data: `{"type":"response.output_item.added","item":{"type":"custom_tool_call","name":"exec","input":""}}`, want: true},
		{name: "empty reasoning part", data: `{"type":"response.reasoning_summary_part.added","part":{"type":"summary_text","text":""}}`, want: false},
		{name: "empty reasoning part done", data: `{"type":"response.reasoning_summary_part.done","part":{"type":"summary_text","text":""}}`, want: false},
		{name: "reasoning part", data: `{"type":"response.reasoning_summary_part.added","part":{"type":"summary_text","text":"thinking"}}`, want: true},
		{name: "empty content part", data: `{"type":"response.content_part.added","part":{"type":"output_text","text":""}}`, want: false},
		{name: "empty content part done", data: `{"type":"response.content_part.done","part":{"type":"output_text","text":""}}`, want: false},
		{name: "empty text delta", data: `{"type":"response.output_text.delta","delta":""}`, want: false},
		{name: "text delta", data: `{"type":"response.output_text.delta","delta":"hello"}`, want: true},
		{name: "capacity error", data: `{"type":"error","error":{"code":"server_is_overloaded","message":"overloaded"}}`, want: false},
		{name: "slow down error", data: `{"type":"error","error":{"code":"slow_down","message":"slow down"}}`, want: false},
		{name: "invalid request error", data: `{"type":"error","error":{"code":"invalid_request","message":"invalid"}}`, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var event dto.ResponsesStreamResponse
			require.NoError(t, common.UnmarshalJsonStr(tt.data, &event))
			require.Equal(t, tt.want, ResponsesStreamDataStartsClientOutput(tt.data, &event))
		})
	}
}

func TestResponsesStreamSingleAccountPoolFlushesPreludeAndTracksDualTiming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setStreamTestTimeout(t)

	recorder := newStreamFlushRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	common.SetContextKey(c, constant.ContextKeyUpstreamAccountFailoverAvailable, false)

	start := time.Now().Add(-50 * time.Millisecond)
	info := &relaycommon.RelayInfo{
		StartTime:         start,
		LogStartTime:      start,
		FirstResponseTime: start.Add(-time.Second),
		StreamStatus:      relaycommon.NewStreamStatus(),
	}
	info.StartFirstTokenAttempt(start)

	reader, writer := io.Pipe()
	done := make(chan *types.NewAPIError, 1)
	go func() {
		_, apiErr := OaiResponsesStreamHandler(c, info, &http.Response{Body: reader})
		done <- apiErr
	}()

	_, err := io.WriteString(writer, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_single\"}}\n\n")
	require.NoError(t, err)
	select {
	case <-recorder.flushCh:
	case <-time.After(time.Second):
		t.Fatal("single-account pool must flush response.created immediately without staging prelude")
	}
	require.Eventually(t, info.HasSendResponse, time.Second, time.Millisecond)
	require.Nil(t, info.FirstContentMs, "lifecycle frame must not set FirstContentMs")
	frtMs := info.FirstResponseTime.Sub(info.GetLogStartTime()).Milliseconds()

	time.Sleep(30 * time.Millisecond)
	_, err = io.WriteString(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n")
	require.NoError(t, err)
	select {
	case <-recorder.flushCh:
	case <-time.After(time.Second):
		t.Fatal("output delta was not flushed")
	}
	require.Eventually(t, func() bool { return info.FirstContentMs != nil }, time.Second, time.Millisecond)
	require.Greater(t, *info.FirstContentMs, frtMs)

	_, err = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_single\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n")
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	select {
	case apiErr := <-done:
		require.Nil(t, apiErr)
	case <-time.After(2 * time.Second):
		t.Fatal("Responses stream handler did not finish")
	}
}

func TestResponsesStreamMultiAccountPoolRecordsFRTWhilePreludeStaged(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setStreamTestTimeout(t)

	recorder := newStreamFlushRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelCredentialSource, constant.ChannelCredentialSourceAccountPool)
	common.SetContextKey(c, constant.ContextKeyUpstreamAccountFailoverAvailable, true)

	start := time.Now().Add(-50 * time.Millisecond)
	info := &relaycommon.RelayInfo{
		StartTime:         start,
		LogStartTime:      start,
		FirstResponseTime: start.Add(-time.Second),
		StreamStatus:      relaycommon.NewStreamStatus(),
	}
	info.StartFirstTokenAttempt(start)

	reader, writer := io.Pipe()
	done := make(chan *types.NewAPIError, 1)
	go func() {
		_, apiErr := OaiResponsesStreamHandler(c, info, &http.Response{Body: reader})
		done <- apiErr
	}()

	_, err := io.WriteString(writer, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_staged\"}}\n\n")
	require.NoError(t, err)
	require.Eventually(t, info.HasSendResponse, time.Second, time.Millisecond, "FRT must be recorded on first upstream lifecycle frame even when prelude is staged")
	require.Zero(t, info.SendResponseCount, "SendResponseCount must stay 0 while prelude is staged")
	require.Empty(t, recorder.BodyString(), "prelude must remain buffered until client output starts")
	require.Nil(t, info.FirstContentMs)
	frtMs := info.FirstResponseTime.Sub(info.GetLogStartTime()).Milliseconds()

	time.Sleep(30 * time.Millisecond)
	_, err = io.WriteString(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n")
	require.NoError(t, err)
	select {
	case <-recorder.flushCh:
	case <-time.After(time.Second):
		t.Fatal("staged prelude and output delta were not flushed")
	}
	require.Eventually(t, func() bool { return info.FirstContentMs != nil }, time.Second, time.Millisecond)
	require.Greater(t, *info.FirstContentMs, frtMs)

	_, err = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_staged\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n")
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	select {
	case apiErr := <-done:
		require.Nil(t, apiErr)
	case <-time.After(2 * time.Second):
		t.Fatal("Responses stream handler did not finish")
	}
}
