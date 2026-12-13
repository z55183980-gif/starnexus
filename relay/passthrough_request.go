package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/codex"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func shouldUsePassthroughRequestBody(info *relaycommon.RelayInfo) bool {
	return model_setting.GetGlobalSettings().PassThroughRequestEnabled ||
		(info != nil && info.ChannelSetting.ShouldPassThroughBody())
}

// preparePassthroughRequestBody preserves the selected account's wire format
// while still enforcing channel policy for account-owned passthrough. Explicit
// global or channel passthrough keeps its historical full-bypass semantics.
func preparePassthroughRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, io.Closer, *types.NewAPIError) {
	return preparePassthroughRequestBodyWithAdaptor(nil, c, info)
}

func preparePassthroughRequestBodyWithAdaptor(adaptor channel.Adaptor, c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, io.Closer, *types.NewAPIError) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if info == nil {
		return common.ReaderOnly(storage), nil, nil
	}

	accountPassthrough := info.ChannelSetting.AccountPassThroughBodyEnabled
	accountMappedModel := strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyUpstreamAccountMappedModel))
	needsAccountModelMapping := accountMappedModel != "" &&
		(accountPassthrough || info.RelayMode == relayconstant.RelayModeResponsesCompact)
	needsResponsesLiteNormalization := info.RelayMode == relayconstant.RelayModeResponses && selectedResponsesLiteHTTP(c, info)
	needsCodexStream := info.ChannelType == constant.ChannelTypeCodex && info.RelayMode == relayconstant.RelayModeResponses
	needsCodexInputRepair := accountPassthrough && !info.ChannelSetting.PassThroughBodyEnabled &&
		!model_setting.GetGlobalSettings().PassThroughRequestEnabled && needsCodexStream
	_, needsFinalization := adaptor.(channel.OutboundJSONBodyFinalizer)
	needsClaudeSessionMetadata := claude.SessionMetadataEnabled(info)
	if !accountPassthrough && !needsAccountModelMapping && !needsResponsesLiteNormalization && !needsCodexStream && !needsCodexInputRepair && !needsFinalization && !needsClaudeSessionMetadata {
		return common.ReaderOnly(storage), nil, nil
	}

	rawBody, err := storage.Bytes()
	if err != nil {
		return nil, nil, types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
	}
	if !gjson.ValidBytes(rawBody) {
		return common.ReaderOnly(storage), nil, nil
	}

	jsonData := rawBody
	if needsCodexInputRepair {
		input := gjson.GetBytes(jsonData, "input")
		previousResponseID := strings.TrimSpace(gjson.GetBytes(jsonData, "previous_response_id").String())
		if input.Exists() || previousResponseID != "" {
			continuationRequest := &dto.OpenAIResponsesRequest{
				Model:              gjson.GetBytes(jsonData, "model").String(),
				PreviousResponseID: previousResponseID,
				Input:              json.RawMessage(input.Raw),
			}
			if apiErr := service.ApplyResponsesHTTPContinuationForCodex(c, continuationRequest); apiErr != nil {
				return nil, nil, apiErr
			}
			if len(continuationRequest.Input) > 0 && string(continuationRequest.Input) != input.Raw {
				jsonData, err = sjson.SetRawBytes(jsonData, "input", continuationRequest.Input)
				if err != nil {
					return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
				}
			}
			if previousResponseID != "" {
				jsonData, err = sjson.DeleteBytes(jsonData, "previous_response_id")
				if err != nil {
					return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
				}
			}
		}
		jsonData, err = codex.RepairAccountPassthroughResponsesBody(c, jsonData)
		if err != nil {
			return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
	}
	if needsAccountModelMapping {
		if modelField := gjson.GetBytes(jsonData, "model"); modelField.Exists() && modelField.String() != accountMappedModel {
			jsonData, err = sjson.SetBytes(jsonData, "model", accountMappedModel)
			if err != nil {
				return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}
		}
	}
	if accountPassthrough {
		if info.RelayMode == relayconstant.RelayModeChatCompletions || info.RelayMode == relayconstant.RelayModeResponses {
			jsonData, err = openai.NormalizeAstraAccountBody(jsonData, info.RelayMode == relayconstant.RelayModeResponses)
			if err != nil {
				return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}
		}
		jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings, false)
		if err != nil {
			return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		if len(info.ParamOverride) > 0 {
			jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
			if err != nil {
				return nil, nil, newAPIErrorFromParamOverride(err)
			}
		}
	}
	if needsResponsesLiteNormalization {
		jsonData, _, err = normalizeSelectedResponsesLitePayload(c, info, jsonData, false)
		if err != nil {
			return nil, nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
	}
	if needsCodexStream {
		jsonData, err = sjson.SetBytes(jsonData, "stream", true)
		if err != nil {
			return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		// The ChatGPT Codex Responses backend does not allow storing the
		// response. Converted requests already set this in the adaptor; keep
		// account/channel passthrough on the same wire contract.
		jsonData, err = sjson.SetBytes(jsonData, "store", false)
		if err != nil {
			return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
	}
	if needsFinalization {
		jsonData, err = channel.FinalizeOutboundJSONBody(adaptor, c, info, jsonData)
		if err != nil {
			return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
	}
	if needsClaudeSessionMetadata {
		jsonData, err = claude.ApplySessionMetadata(info, jsonData)
		if err != nil {
			return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
	}
	if bytes.Equal(jsonData, rawBody) {
		return common.ReaderOnly(storage), nil, nil
	}

	body, size, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
	if err != nil {
		return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	info.UpstreamRequestBodySize = size
	return body, closer, nil
}
