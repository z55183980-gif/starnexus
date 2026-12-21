package openaicompat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/samber/lo"
)

func normalizeChatAudioMIMEType(format string) string {
	normalized := strings.ToLower(strings.TrimSpace(format))
	normalized = strings.TrimPrefix(normalized, ".")
	if normalized == "" {
		return "audio/mpeg"
	}
	if strings.HasPrefix(normalized, "audio/") {
		switch normalized {
		case "audio/mp3":
			return "audio/mpeg"
		case "audio/x-wav", "audio/wave":
			return "audio/wav"
		case "audio/m4a", "audio/x-m4a":
			return "audio/mp4"
		default:
			return normalized
		}
	}
	switch normalized {
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "wav", "wave":
		return "audio/wav"
	case "m4a", "mp4":
		return "audio/mp4"
	case "ogg", "oga", "opus":
		return "audio/ogg"
	case "webm":
		return "audio/webm"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	case "pcm", "pcm16":
		return "audio/pcm"
	default:
		return "audio/" + normalized
	}
}

func normalizeAudioDataURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		return trimmed
	}
	commaIdx := strings.IndexByte(trimmed, ',')
	if commaIdx <= len("data:") {
		return trimmed
	}
	meta := trimmed[len("data:"):commaIdx]
	rest := trimmed[commaIdx:]
	semiIdx := strings.IndexByte(meta, ';')
	mimePart := meta
	params := ""
	if semiIdx >= 0 {
		mimePart = meta[:semiIdx]
		params = meta[semiIdx:]
	}
	canonicalMIME := normalizeChatAudioMIMEType(mimePart)
	return "data:" + canonicalMIME + params + rest
}

func convertChatInputAudioToResponsesPart(raw any) map[string]any {
	var data, format, audioURL, fileID string
	switch v := raw.(type) {
	case string:
		audioURL = strings.TrimSpace(v)
	case *dto.MessageInputAudio:
		if v != nil {
			data = strings.TrimSpace(v.Data)
			format = strings.TrimSpace(v.Format)
			audioURL = strings.TrimSpace(v.AudioUrl)
			fileID = strings.TrimSpace(v.FileId)
		}
	case dto.MessageInputAudio:
		data = strings.TrimSpace(v.Data)
		format = strings.TrimSpace(v.Format)
		audioURL = strings.TrimSpace(v.AudioUrl)
		fileID = strings.TrimSpace(v.FileId)
	case map[string]any:
		data = strings.TrimSpace(common.Interface2String(v["data"]))
		format = strings.TrimSpace(common.Interface2String(v["format"]))
		audioURL = strings.TrimSpace(common.Interface2String(v["audio_url"]))
		if audioURL == "" {
			audioURL = strings.TrimSpace(common.Interface2String(v["url"]))
		}
		fileID = strings.TrimSpace(common.Interface2String(v["file_id"]))
	}

	if audioURL != "" {
		return map[string]any{
			"type":      "input_audio",
			"audio_url": normalizeAudioDataURL(audioURL),
		}
	}
	if data != "" {
		lowerData := strings.ToLower(data)
		if strings.HasPrefix(lowerData, "data:") || strings.HasPrefix(lowerData, "http://") || strings.HasPrefix(lowerData, "https://") {
			return map[string]any{
				"type":      "input_audio",
				"audio_url": normalizeAudioDataURL(data),
			}
		}
		mimeType := normalizeChatAudioMIMEType(format)
		return map[string]any{
			"type":      "input_audio",
			"audio_url": fmt.Sprintf("data:%s;base64,%s", mimeType, data),
		}
	}
	if fileID != "" {
		return map[string]any{
			"type":    "input_audio",
			"file_id": fileID,
		}
	}
	return map[string]any{
		"type":        "input_audio",
		"input_audio": raw,
	}
}

func convertChatFileToResponsesPart(raw any) map[string]any {
	part := map[string]any{
		"type": "input_file",
	}
	switch v := raw.(type) {
	case *dto.MessageFile:
		if v != nil {
			if strings.TrimSpace(v.FileId) != "" {
				part["file_id"] = strings.TrimSpace(v.FileId)
			}
			if strings.TrimSpace(v.FileName) != "" {
				part["filename"] = strings.TrimSpace(v.FileName)
			}
			if strings.TrimSpace(v.FileData) != "" {
				part["file_data"] = strings.TrimSpace(v.FileData)
			}
		}
	case dto.MessageFile:
		if strings.TrimSpace(v.FileId) != "" {
			part["file_id"] = strings.TrimSpace(v.FileId)
		}
		if strings.TrimSpace(v.FileName) != "" {
			part["filename"] = strings.TrimSpace(v.FileName)
		}
		if strings.TrimSpace(v.FileData) != "" {
			part["file_data"] = strings.TrimSpace(v.FileData)
		}
	case map[string]any:
		for _, key := range []string{"file_id", "filename", "file_data", "file_url"} {
			if val := strings.TrimSpace(common.Interface2String(v[key])); val != "" {
				part[key] = val
			}
		}
		if _, ok := part["filename"]; !ok {
			if val := strings.TrimSpace(common.Interface2String(v["file_name"])); val != "" {
				part["filename"] = val
			}
		}
	}
	if len(part) == 1 && raw != nil {
		part["file"] = raw
	}
	return part
}

func normalizeChatImageURLToString(v any) any {
	switch vv := v.(type) {
	case string:
		return vv
	case map[string]any:
		if url := common.Interface2String(vv["url"]); url != "" {
			return url
		}
		return v
	case dto.MessageImageUrl:
		if vv.Url != "" {
			return vv.Url
		}
		return v
	case *dto.MessageImageUrl:
		if vv != nil && vv.Url != "" {
			return vv.Url
		}
		return v
	default:
		return v
	}
}

func convertChatResponseFormatToResponsesText(reqFormat *dto.ResponseFormat) json.RawMessage {
	if reqFormat == nil || strings.TrimSpace(reqFormat.Type) == "" {
		return nil
	}

	format := map[string]any{
		"type": reqFormat.Type,
	}

	if reqFormat.Type == "json_schema" && len(reqFormat.JsonSchema) > 0 {
		var chatSchema map[string]any
		if err := common.Unmarshal(reqFormat.JsonSchema, &chatSchema); err == nil {
			for key, value := range chatSchema {
				if key == "type" {
					continue
				}
				format[key] = value
			}

			if nested, ok := format["json_schema"].(map[string]any); ok {
				for key, value := range nested {
					if _, exists := format[key]; !exists {
						format[key] = value
					}
				}
				delete(format, "json_schema")
			}
		} else {
			format["json_schema"] = reqFormat.JsonSchema
		}
	}

	textRaw, _ := common.Marshal(map[string]any{
		"format": format,
	})
	return textRaw
}

func ChatCompletionsRequestToResponsesRequest(req *dto.GeneralOpenAIRequest) (*dto.OpenAIResponsesRequest, error) {
	if req == nil {
		return nil, errors.New("request is nil")
	}
	if req.Model == "" {
		return nil, errors.New("model is required")
	}
	if lo.FromPtrOr(req.N, 1) > 1 {
		return nil, fmt.Errorf("n>1 is not supported in responses compatibility mode")
	}

	var instructionsParts []string
	inputItems := make([]map[string]any, 0, len(req.Messages))

	for _, msg := range req.Messages {
		role := strings.TrimSpace(msg.Role)
		if role == "" {
			continue
		}

		if role == "tool" || role == "function" {
			callID := strings.TrimSpace(msg.ToolCallId)

			var output any
			if msg.Content == nil {
				output = ""
			} else if msg.IsStringContent() {
				output = msg.StringContent()
			} else {
				if b, err := common.Marshal(msg.Content); err == nil {
					output = string(b)
				} else {
					output = fmt.Sprintf("%v", msg.Content)
				}
			}

			if callID == "" {
				inputItems = append(inputItems, map[string]any{
					"role":    "user",
					"content": fmt.Sprintf("[tool_output_missing_call_id] %v", output),
				})
				continue
			}

			inputItems = append(inputItems, map[string]any{
				"type":    "function_call_output",
				"call_id": callID,
				"output":  output,
			})
			continue
		}

		// Prefer mapping system/developer messages into `instructions`.
		if role == "system" || role == "developer" {
			if msg.Content == nil {
				continue
			}
			if msg.IsStringContent() {
				if s := strings.TrimSpace(msg.StringContent()); s != "" {
					instructionsParts = append(instructionsParts, s)
				}
				continue
			}
			parts := msg.ParseContent()
			var sb strings.Builder
			for _, part := range parts {
				if part.Type == dto.ContentTypeText && strings.TrimSpace(part.Text) != "" {
					if sb.Len() > 0 {
						sb.WriteString("\n")
					}
					sb.WriteString(part.Text)
				}
			}
			if s := strings.TrimSpace(sb.String()); s != "" {
				instructionsParts = append(instructionsParts, s)
			}
			continue
		}

		item := map[string]any{
			"role": role,
		}

		if msg.Content == nil {
			item["content"] = ""
			inputItems = append(inputItems, item)

			if role == "assistant" {
				for _, tc := range msg.ParseToolCalls() {
					if strings.TrimSpace(tc.ID) == "" {
						continue
					}
					if tc.Type != "" && tc.Type != "function" {
						continue
					}
					name := strings.TrimSpace(tc.Function.Name)
					if name == "" {
						continue
					}
					inputItems = append(inputItems, map[string]any{
						"type":      "function_call",
						"call_id":   tc.ID,
						"name":      name,
						"arguments": tc.Function.Arguments,
					})
				}
			}
			continue
		}

		if msg.IsStringContent() {
			item["content"] = msg.StringContent()
			inputItems = append(inputItems, item)

			if role == "assistant" {
				for _, tc := range msg.ParseToolCalls() {
					if strings.TrimSpace(tc.ID) == "" {
						continue
					}
					if tc.Type != "" && tc.Type != "function" {
						continue
					}
					name := strings.TrimSpace(tc.Function.Name)
					if name == "" {
						continue
					}
					inputItems = append(inputItems, map[string]any{
						"type":      "function_call",
						"call_id":   tc.ID,
						"name":      name,
						"arguments": tc.Function.Arguments,
					})
				}
			}
			continue
		}

		parts := msg.ParseContent()
		contentParts := make([]map[string]any, 0, len(parts))
		for _, part := range parts {
			switch part.Type {
			case dto.ContentTypeText:
				textType := "input_text"
				if role == "assistant" {
					textType = "output_text"
				}
				contentParts = append(contentParts, map[string]any{
					"type": textType,
					"text": part.Text,
				})
			case dto.ContentTypeImageURL:
				contentParts = append(contentParts, map[string]any{
					"type":      "input_image",
					"image_url": normalizeChatImageURLToString(part.ImageUrl),
				})
			case dto.ContentTypeInputAudio, dto.ContentTypeAudioUrl:
				contentParts = append(contentParts, convertChatInputAudioToResponsesPart(part.InputAudio))
			case dto.ContentTypeFile:
				contentParts = append(contentParts, convertChatFileToResponsesPart(part.File))
			case dto.ContentTypeVideoUrl:
				contentParts = append(contentParts, map[string]any{
					"type":      "input_video",
					"video_url": part.VideoUrl,
				})
			default:
				contentParts = append(contentParts, map[string]any{
					"type": part.Type,
				})
			}
		}
		item["content"] = contentParts
		inputItems = append(inputItems, item)

		if role == "assistant" {
			for _, tc := range msg.ParseToolCalls() {
				if strings.TrimSpace(tc.ID) == "" {
					continue
				}
				if tc.Type != "" && tc.Type != "function" {
					continue
				}
				name := strings.TrimSpace(tc.Function.Name)
				if name == "" {
					continue
				}
				inputItems = append(inputItems, map[string]any{
					"type":      "function_call",
					"call_id":   tc.ID,
					"name":      name,
					"arguments": tc.Function.Arguments,
				})
			}
		}
	}

	inputRaw, err := common.Marshal(inputItems)
	if err != nil {
		return nil, err
	}

	var instructionsRaw json.RawMessage
	if len(instructionsParts) > 0 {
		instructions := strings.Join(instructionsParts, "\n\n")
		instructionsRaw, _ = common.Marshal(instructions)
	}

	var toolsRaw json.RawMessage
	if req.Tools != nil {
		tools := make([]map[string]any, 0, len(req.Tools))
		for index, tool := range req.Tools {
			switch tool.Type {
			case "function":
				name := strings.TrimSpace(tool.Function.Name)
				description := tool.Function.Description
				parameters := tool.Function.Parameters
				strict := tool.Function.Strict
				if name == "" {
					name = strings.TrimSpace(tool.Name)
					description = tool.Description
					parameters = tool.Parameters
					strict = tool.Strict
				}
				if name == "" {
					return nil, fmt.Errorf("tools[%d] function is missing name", index)
				}
				converted := map[string]any{
					"type":        "function",
					"name":        name,
					"description": description,
					"parameters":  parameters,
				}
				if strict != nil {
					converted["strict"] = *strict
				}
				tools = append(tools, converted)
			case dto.CustomType:
				converted, err := convertChatCustomToolToResponses(tool, index)
				if err != nil {
					return nil, err
				}
				tools = append(tools, converted)
			default:
				// Best-effort: keep original tool shape for unknown types.
				var m map[string]any
				if b, err := common.Marshal(tool); err == nil {
					_ = common.Unmarshal(b, &m)
				}
				if len(m) == 0 {
					m = map[string]any{"type": tool.Type}
				}
				tools = append(tools, m)
			}
		}
		toolsRaw, _ = common.Marshal(tools)
	}

	var toolChoiceRaw json.RawMessage
	if req.ToolChoice != nil {
		switch v := req.ToolChoice.(type) {
		case string:
			toolChoiceRaw, _ = common.Marshal(v)
		default:
			var m map[string]any
			if b, err := common.Marshal(v); err == nil {
				_ = common.Unmarshal(b, &m)
			}
			if m == nil {
				toolChoiceRaw, _ = common.Marshal(v)
			} else if t, _ := m["type"].(string); t == "function" {
				// Chat: {"type":"function","function":{"name":"..."}}
				// Responses: {"type":"function","name":"..."}
				if name, ok := m["name"].(string); ok && name != "" {
					toolChoiceRaw, _ = common.Marshal(map[string]any{
						"type": "function",
						"name": name,
					})
				} else if fn, ok := m["function"].(map[string]any); ok {
					if name, ok := fn["name"].(string); ok && name != "" {
						toolChoiceRaw, _ = common.Marshal(map[string]any{
							"type": "function",
							"name": name,
						})
					} else {
						toolChoiceRaw, _ = common.Marshal(v)
					}
				} else {
					toolChoiceRaw, _ = common.Marshal(v)
				}
			} else {
				toolChoiceRaw, _ = common.Marshal(v)
			}
		}
	}

	var parallelToolCallsRaw json.RawMessage
	if req.ParallelTooCalls != nil {
		parallelToolCallsRaw, _ = common.Marshal(*req.ParallelTooCalls)
	}

	textRaw := convertChatResponseFormatToResponsesText(req.ResponseFormat)

	maxOutputTokens := lo.FromPtrOr(req.MaxTokens, uint(0))
	maxCompletionTokens := lo.FromPtrOr(req.MaxCompletionTokens, uint(0))
	if maxCompletionTokens > maxOutputTokens {
		maxOutputTokens = maxCompletionTokens
	}
	// OpenAI Responses API rejects max_output_tokens < 16 when explicitly provided.
	//if maxOutputTokens > 0 && maxOutputTokens < 16 {
	//	maxOutputTokens = 16
	//}

	var topP *float64
	if req.TopP != nil {
		topP = common.GetPointer(lo.FromPtr(req.TopP))
	}

	out := &dto.OpenAIResponsesRequest{
		Model:             req.Model,
		Input:             inputRaw,
		Instructions:      instructionsRaw,
		Stream:            req.Stream,
		Temperature:       req.Temperature,
		Text:              textRaw,
		ToolChoice:        toolChoiceRaw,
		Tools:             toolsRaw,
		TopP:              topP,
		User:              req.User,
		ParallelToolCalls: parallelToolCallsRaw,
		Store:             req.Store,
		Metadata:          req.Metadata,
	}
	if req.MaxTokens != nil || req.MaxCompletionTokens != nil {
		out.MaxOutputTokens = lo.ToPtr(maxOutputTokens)
	}

	if req.ReasoningEffort != "" {
		out.Reasoning = &dto.Reasoning{
			Effort:  req.ReasoningEffort,
			Summary: "detailed",
		}
	}

	return out, nil
}

func convertChatCustomToolToResponses(tool dto.ToolCallRequest, index int) (map[string]any, error) {
	converted := make(map[string]any)
	if len(tool.Custom) > 0 {
		_ = common.Unmarshal(tool.Custom, &converted)
	}

	name := strings.TrimSpace(tool.Name)
	if name == "" {
		name = strings.TrimSpace(common.Interface2String(converted["name"]))
	}
	if name == "" {
		return nil, fmt.Errorf("tools[%d] custom tool is missing name", index)
	}

	converted["type"] = dto.CustomType
	converted["name"] = name
	if tool.Description != "" {
		converted["description"] = tool.Description
	}
	if len(tool.Format) > 0 {
		var format any
		if err := common.Unmarshal(tool.Format, &format); err != nil {
			return nil, fmt.Errorf("tools[%d] custom tool has invalid format: %w", index, err)
		}
		converted["format"] = format
	}
	return converted, nil
}
