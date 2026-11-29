package claude

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func ClaudeResponsesStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer helper.StartCancelledUsage(c, info, resp)()
	trackCancel := helper.TracksCancelledUsage(c)
	var inputReported, cacheReported, outputReported bool

	responseID := helper.GetResponseID(c)
	created := common.GetTimestamp()
	state, err := relayconvert.NewResponseStreamState(types.RelayFormatClaude, types.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 responseID,
		Model:              info.UpstreamModelName,
		Created:            created,
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	hostedBridge := relayconvert.NewClaudeHostedStreamBridge()

	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   responseID,
		Created:      created,
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	var streamErr *types.NewAPIError
	// streamFailed means a Responses-native terminal error was sent successfully.
	// In that case the scanner stops without a transport error and the partial
	// upstream usage remains billable.
	streamFailed := false

	sendResponsesEvent := func(eventType string, payload dto.ResponsesStreamResponse) bool {
		if helper.StreamClientGone(c) {
			return true
		}
		payload.Type = eventType
		data, err := common.Marshal(payload)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
			return false
		}
		if err := helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: eventType}, string(data)); err != nil {
			if helper.StreamClientGone(c) {
				return true
			}
			if c.Request.Context().Err() != nil {
				info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
				return false
			}
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		if slices.Contains([]string{"response.completed", "response.done", "response.incomplete", "response.failed"}, eventType) {
			helper.MarkStreamTerminalDelivered(c)
		}
		return true
	}
	sendResult := func(result relayconvert.ResponseResult) bool {
		event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
		if !ok {
			streamErr = types.NewOpenAIError(
				fmt.Errorf("expected OpenAI Responses stream event, got %T", result.Value),
				types.ErrorCodeBadResponse,
				http.StatusInternalServerError,
			)
			return false
		}
		return sendResponsesEvent(event.Type, event.Payload)
	}
	failResponsesStream := func(err error) bool {
		failureResults, handled := state.FailResponsesStream("server_error", err.Error(), "")
		if !handled {
			return false
		}
		for _, result := range failureResults {
			if !sendResult(result) {
				return true
			}
		}
		streamFailed = true
		return true
	}

	stopStream := func(sr *helper.StreamResult, err *types.NewAPIError) {
		if err == nil {
			sr.Stop(nil)
			return
		}
		sr.Stop(err)
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var event ojson.Result
		var eventType string
		if trackCancel {
			event = ojson.Parse(data)
			eventType = event.Get("type").Str
			if eventType == "message_start" {
				inputReported = inputReported || helper.ReportedTokenCount(event.Get("message.usage.input_tokens"))
				cacheReported = cacheReported || helper.ReportedTokenCount(event.Get("message.usage.cache_read_input_tokens"))
				if inputReported && cacheReported {
					helper.MarkStreamCancelEarlyStop(c)
				}
			}
		}
		var claudeResponse dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(data, &claudeResponse); err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal Claude stream event: %s", err.Error()))
			if failResponsesStream(err) {
				// A nil streamErr here is intentional: the protocol-level failure
				// event was delivered, so only the scanner needs to stop.
				stopStream(sr, streamErr)
				return
			}
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			stopStream(sr, streamErr)
			return
		}
		if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
			if failResponsesStream(fmt.Errorf("%s", claudeError.Message)) {
				stopStream(sr, streamErr)
				return
			}
			streamErr = types.WithClaudeError(*claudeError, http.StatusInternalServerError)
			stopStream(sr, streamErr)
			return
		}

		if claudeResponse.StopReason != "" {
			maybeMarkClaudeRefusal(c, info, claudeResponse.StopReason)
		}
		if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
			maybeMarkClaudeRefusal(c, info, *claudeResponse.Delta.StopReason)
		}
		if claudeResponse.Type == "message_stop" {
			info.StreamStatus.MarkCompleted()
		}
		if claudeResponse.Type == "message_start" && claudeResponse.Message != nil {
			info.ObserveResponseModel(claudeResponse.Message.Model)
			info.UpstreamModelName = claudeResponse.Message.Model
		}
		FormatClaudeResponseInfo(&claudeResponse, nil, claudeInfo)
		countClaudeStreamBillableTools(info, &claudeResponse)
		if trackCancel {
			switch eventType {
			case "message_start":
				if inputReported && cacheReported && helper.StreamClientGone(c) {
					helper.StopCancelledStream(c, info, sr)
					return
				}
			case "message_delta":
				inputReported = inputReported || helper.ReportedTokenCount(event.Get("usage.input_tokens"))
				cacheReported = cacheReported || helper.ReportedTokenCount(event.Get("usage.cache_read_input_tokens"))
				outputReported = outputReported || helper.ReportedTokenCount(event.Get("usage.output_tokens"))
			case "message_stop":
				if helper.StreamClientGone(c) {
					sr.Done()
					return
				}
			default:
				if inputReported && cacheReported && helper.StreamClientGone(c) {
					helper.StopCancelledStream(c, info, sr)
					return
				}
			}
		}
		if helper.StreamClientGone(c) {
			return
		}
		hostedEvents, consumed, err := hostedBridge.Convert(&claudeResponse, state)
		if err != nil {
			if failResponsesStream(err) {
				stopStream(sr, streamErr)
				return
			}
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			stopStream(sr, streamErr)
			return
		}
		for _, event := range hostedEvents {
			if !sendResponsesEvent(event.Type, event.Payload) {
				stopStream(sr, streamErr)
				return
			}
		}
		if consumed {
			return
		}

		results, err := service.ConvertStreamResponseChunk(c, info, state, &claudeResponse)
		if err != nil {
			if failResponsesStream(err) {
				stopStream(sr, streamErr)
				return
			}
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			stopStream(sr, streamErr)
			return
		}
		for _, result := range results {
			if !sendResult(result) {
				stopStream(sr, streamErr)
				return
			}
		}
	})
	info.StreamStatus.RequireTerminal()
	if (trackCancel || helper.IsTextStreamCancelCandidate(info, c.Request.URL.Path)) && helper.CancelledBeforeFirstFrame(c, info) {
		return nil, helper.NewClientCancelledError(c)
	}
	if streamErr != nil && !helper.StreamClientGone(c) {
		return nil, streamErr
	}

	inputMissing := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage).PromptTokens == 0
	if streamFailed && inputMissing && claudeInfo.ResponseText.Len() == 0 && claudeInfo.ToolUseCount == 0 && claudeInfo.Usage.CompletionTokens == 0 {
		return claudeInfo.Usage, nil
	}
	HandleStreamFinalResponse(c, info, claudeInfo)
	if trackCancel {
		info.StreamStatus.UsageEstimated = inputMissing || !outputReported
		info.StreamStatus.CacheUsageKnown = cacheReported || claudeInfo.Usage.PromptTokensDetails.CachedTokens > 0
	}
	if streamFailed || helper.StreamClientGone(c) || info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
		return claudeInfo.Usage, nil
	}
	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
	state.SetUsage(&openAIUsage)
	finalResults, err := service.FinalizeStreamResponse(c, info, state)
	if err != nil {
		if failResponsesStream(err) {
			return claudeInfo.Usage, streamErr
		}
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		if !sendResult(result) {
			if streamErr != nil {
				return nil, streamErr
			}
			return claudeInfo.Usage, nil
		}
	}
	return claudeInfo.Usage, nil
}
