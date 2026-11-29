package xai

import (
	"io"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func streamResponseXAI2OpenAI(xAIResp *dto.ChatCompletionsStreamResponse, usage *dto.Usage) *dto.ChatCompletionsStreamResponse {
	if xAIResp == nil {
		return nil
	}
	if xAIResp.Usage != nil {
		xAIResp.Usage.CompletionTokens = usage.CompletionTokens
	}
	openAIResp := &dto.ChatCompletionsStreamResponse{
		Id:      xAIResp.Id,
		Object:  xAIResp.Object,
		Created: xAIResp.Created,
		Model:   xAIResp.Model,
		Choices: xAIResp.Choices,
		Usage:   xAIResp.Usage,
	}

	return openAIResp
}

func xAIStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)
	defer helper.StartCancelledUsage(c, info, resp)()

	usage := &dto.Usage{}
	var observedUsage *dto.Usage
	var responseTextBuilder strings.Builder
	var toolCount int
	var containStreamUsage bool
	var inputReported, outputReported, cacheReported bool
	trackCancel := helper.TracksCancelledUsage(c)

	helper.SetEventStreamHeaders(c)

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var xAIResp *dto.ChatCompletionsStreamResponse
		if err := common.UnmarshalJsonStr(data, &xAIResp); err != nil {
			common.SysLog(common.LogText("error unmarshalling stream response: %s", err.Error()))
			sr.Error(err)
			return
		}
		if xAIResp == nil {
			return
		}

		for _, choice := range xAIResp.Choices {
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				info.StreamStatus.MarkCompleted()
			}
		}

		// 把 xAI 的usage转换为 OpenAI 的usage，避免 TotalTokens 缺失或小于 PromptTokens 导致负数
		if xAIResp.Usage != nil {
			containStreamUsage = true
			current := &dto.Usage{
				PromptTokens:           max(xAIResp.Usage.PromptTokens, 0),
				CompletionTokens:       max(xAIResp.Usage.CompletionTokens, 0),
				TotalTokens:            max(xAIResp.Usage.TotalTokens, 0),
				PromptTokensDetails:    xAIResp.Usage.PromptTokensDetails,
				CompletionTokenDetails: xAIResp.Usage.CompletionTokenDetails,
			}
			if current.TotalTokens > 0 && current.TotalTokens >= current.PromptTokens {
				current.CompletionTokens = max(current.TotalTokens-current.PromptTokens, current.CompletionTokens)
			} else if current.TotalTokens == 0 {
				current.TotalTokens = current.PromptTokens + current.CompletionTokens
			}
			observedUsage = dto.MergeUsageNonZero(observedUsage, current)
			usage = observedUsage
			if trackCancel {
				wireUsage := ojson.Get(data, "usage")
				if helper.ReportedTokenCount(wireUsage.Get("prompt_tokens")) {
					inputReported = true
					observedUsage.PromptTokens = current.PromptTokens
				}
				if helper.ReportedTokenCount(wireUsage.Get("completion_tokens")) ||
					(helper.ReportedTokenCount(wireUsage.Get("total_tokens")) && current.TotalTokens >= current.PromptTokens) {
					outputReported = true
					observedUsage.CompletionTokens = current.CompletionTokens
				}
				if count := wireUsage.Get("prompt_tokens_details.cached_tokens"); helper.ReportedTokenCount(count) {
					cacheReported = true
					observedUsage.PromptTokensDetails.CachedTokens = int(count.Int())
				} else if observedUsage.PromptTokensDetails.CachedTokens > 0 {
					cacheReported = true
				}
			}
		}

		openaiResponse := streamResponseXAI2OpenAI(xAIResp, usage)
		_ = openai.ProcessStreamResponse(*openaiResponse, &responseTextBuilder, &toolCount)
		if !helper.StreamClientGone(c) {
			if err := helper.ObjectData(c, openaiResponse); err != nil && !helper.StreamClientGone(c) {
				common.SysLog(err.Error())
				sr.Error(err)
			}
		}
	})

	info.StreamStatus.RequireTerminal()
	if trackCancel && helper.CancelledBeforeFirstFrame(c, info) {
		return nil, helper.NewClientCancelledError(c)
	}

	if helper.StreamClientGone(c) {
		if observedUsage != nil {
			usage = observedUsage
		}
		if !inputReported {
			usage.PromptTokens = info.GetEstimatePromptTokens()
		}
		if !outputReported {
			estimate := service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, usage.PromptTokens)
			usage.CompletionTokens = estimate.CompletionTokens + toolCount*7
		}
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	} else if !containStreamUsage {
		usage = service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		usage.CompletionTokens += toolCount * 7
	}
	if trackCancel {
		info.StreamStatus.UsageEstimated = !inputReported || !outputReported
		info.StreamStatus.CacheUsageKnown = cacheReported || usage.PromptTokensDetails.CachedTokens > 0
	}

	if !helper.StreamClientGone(c) {
		if err := helper.StringData(c, "[DONE]"); err == nil && info.StreamStatus != nil &&
			(info.StreamStatus.IsNormalEnd() || info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted)) {
			helper.MarkStreamTerminalDelivered(c)
		}
	}
	return usage, nil
}

func xAIHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	var xaiResponse ChatCompletionResponse
	err = common.Unmarshal(responseBody, &xaiResponse)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if xaiResponse.Usage != nil {
		xaiResponse.Usage.CompletionTokens = xaiResponse.Usage.TotalTokens - xaiResponse.Usage.PromptTokens
		xaiResponse.Usage.CompletionTokenDetails.TextTokens = xaiResponse.Usage.CompletionTokens - xaiResponse.Usage.CompletionTokenDetails.ReasoningTokens
	}

	// new body
	encodeJson, err := common.Marshal(xaiResponse)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}

	service.IOCopyBytesGracefully(c, resp, encodeJson)

	return xaiResponse.Usage, nil
}
