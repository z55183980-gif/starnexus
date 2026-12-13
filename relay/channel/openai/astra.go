package openai

import (
	"github.com/QuantumNous/new-api/dto"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// GPT-6.3 Astra requires at least low effort for fixed-effort reasoning.
func normalizeAstraEffort(effort string) string {
	if effort == "none" || effort == "minimal" {
		return "low"
	}
	return effort
}

func NormalizeAstraReasoning(request *dto.OpenAIResponsesRequest) {
	if request.Model != "gpt-6.3-astra" || request.Reasoning == nil {
		return
	}
	reasoning := *request.Reasoning
	if gjson.GetBytes(reasoning.Experimental, "persistent").IsObject() {
		reasoning.Effort = ""
	} else {
		reasoning.Effort = normalizeAstraEffort(reasoning.Effort)
	}
	request.Reasoning = &reasoning
}

// Patch only the effort field when account passthrough preserves the original JSON.
func NormalizeAstraAccountBody(body []byte, responses bool) ([]byte, error) {
	if gjson.GetBytes(body, "model").String() != "gpt-6.3-astra" {
		return body, nil
	}
	path := "reasoning_effort"
	if responses {
		path = "reasoning.effort"
		if gjson.GetBytes(body, "reasoning.experimental.persistent").IsObject() {
			return sjson.DeleteBytes(body, path)
		}
	}
	effort := gjson.GetBytes(body, path).String()
	if normalized := normalizeAstraEffort(effort); normalized != effort {
		return sjson.SetBytes(body, path, normalized)
	}
	return body, nil
}
