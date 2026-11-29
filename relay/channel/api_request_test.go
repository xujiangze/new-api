package channel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTaskAPIRequestInheritsClientCancellation(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	requestContext, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(requestContext)

	upstream, err := newTaskAPIRequest(c, "https://provider.example/tasks", nil)
	require.NoError(t, err)
	cancel()

	require.ErrorIs(t, upstream.Context().Err(), context.Canceled)
}

func TestProcessHeaderOverride_ChannelTestSkipsPassthroughRules(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Empty(t, headers)
}

func TestProcessHeaderOverride_ChannelTestSkipsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	_, ok := headers["x-upstream-trace"]
	require.False(t, ok)
}

func TestProcessHeaderOverride_NonTestKeepsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-upstream-trace"])
}

func TestProcessHeaderOverride_RuntimeOverrideIsFinalHeaderMap(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		IsChannelTest:             false,
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]any{
			"x-static":  "runtime-value",
			"x-runtime": "runtime-only",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
				"X-Legacy": "legacy-only",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "runtime-value", headers["x-static"])
	require.Equal(t, "runtime-only", headers["x-runtime"])
	_, exists := headers["x-legacy"]
	require.False(t, exists)
}

func TestProcessHeaderOverride_PassthroughSkipsAcceptEncoding(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")
	ctx.Request.Header.Set("Accept-Encoding", "gzip")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-trace-id"])

	_, hasAcceptEncoding := headers["accept-encoding"]
	require.False(t, hasAcceptEncoding)
}

func TestProcessHeaderOverride_PassHeadersTemplateSetsRuntimeHeaders(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Originator", "Codex CLI")
	ctx.Request.Header.Set("Session_id", "sess-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		RequestHeaders: map[string]string{
			"Originator": "Codex CLI",
			"Session_id": "sess-123",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{
						"mode":  "pass_headers",
						"value": []any{"Originator", "Session_id", "X-Codex-Beta-Features"},
					},
				},
			},
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-4.1"}`), info)
	require.NoError(t, err)
	require.True(t, info.UseRuntimeHeadersOverride)
	require.Equal(t, "Codex CLI", info.RuntimeHeadersOverride["originator"])
	require.Equal(t, "sess-123", info.RuntimeHeadersOverride["session_id"])
	_, exists := info.RuntimeHeadersOverride["x-codex-beta-features"]
	require.False(t, exists)
	require.Equal(t, "legacy-value", info.RuntimeHeadersOverride["x-static"])

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "Codex CLI", headers["originator"])
	require.Equal(t, "sess-123", headers["session_id"])
	_, exists = headers["x-codex-beta-features"]
	require.False(t, exists)

	upstreamReq := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil)
	applyHeaderOverrideToRequest(upstreamReq, headers)
	require.Equal(t, "Codex CLI", upstreamReq.Header.Get("Originator"))
	require.Equal(t, "sess-123", upstreamReq.Header.Get("Session_id"))
	require.Empty(t, upstreamReq.Header.Get("X-Codex-Beta-Features"))
}

func TestToWebSocketURL(t *testing.T) {
	for input, want := range map[string]string{
		"https://api.openai.com/v1/responses":             "wss://api.openai.com/v1/responses",
		"http://127.0.0.1:3000/v1/responses":              "ws://127.0.0.1:3000/v1/responses",
		"wss://chatgpt.com/backend-api/codex/responses":   "wss://chatgpt.com/backend-api/codex/responses",
		"ws://127.0.0.1:3000/backend-api/codex/responses": "ws://127.0.0.1:3000/backend-api/codex/responses",
	} {
		assert.Equal(t, want, toWebSocketURL(input), input)
	}
}

func TestPermitsCancelledTextUsage(t *testing.T) {
	largePadding := strings.Repeat("a", 1200<<10) // > 1 MiB
	for _, tc := range []struct {
		name           string
		payload        string
		relayFormat    types.RelayFormat
		finalFormat    types.RelayFormat
		want           bool
		wantCandidates int
	}{
		{
			name:        "standard text chat",
			payload:     `{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: true,
		},
		{
			name:        "large body over 1 MiB stays eligible",
			payload:     `{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"` + largePadding + `"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: true,
		},
		{
			name:        "large body over 1 MiB with media field still rejected",
			payload:     `{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"` + largePadding + `"}],"audio":{"voice":"alloy"}}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: false,
		},
		{
			name:        "previous_response_id and conversation allowed",
			payload:     `{"model":"gpt-5","stream":true,"previous_response_id":"resp_1","conversation":"conv_1","input":"hi"}`,
			relayFormat: types.RelayFormatOpenAIResponses, finalFormat: types.RelayFormatOpenAIResponses,
			want: true,
		},
		{
			name:        "text-only extra_body allowed",
			payload:     `{"model":"deepseek-r1","stream":true,"extra_body":{"enable_thinking":true,"chat_template_kwargs":{"thinking":true}},"messages":[{"role":"user","content":"hi"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: true,
		},
		{
			name:        "extra_body with audio rejected",
			payload:     `{"model":"gpt-5","stream":true,"extra_body":{"audio":{"voice":"alloy"}},"messages":[{"role":"user","content":"hi"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: false,
		},
		{
			name:        "extra_body with non-text modalities rejected",
			payload:     `{"model":"gpt-5","stream":true,"extra_body":{"modalities":["text","audio"]},"messages":[{"role":"user","content":"hi"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: false,
		},
		{
			name:        "extra_body with image_generation tool rejected",
			payload:     `{"model":"gpt-5","stream":true,"extra_body":{"tools":[{"type":"image_generation"}]},"messages":[{"role":"user","content":"hi"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: false,
		},
		{
			name:        "cross-format to Gemini reads candidateCount",
			payload:     `{"generationConfig":{"candidateCount":3},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatGemini,
			want: true, wantCandidates: 3,
		},
		{
			name:        "audio model name rejected",
			payload:     `{"model":"gpt-4o-audio-preview","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: false,
		},
		{
			name:        "invalid json rejected",
			payload:     `{invalid`,
			relayFormat: types.RelayFormatOpenAI, finalFormat: types.RelayFormatOpenAI,
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage, err := common.CreateBodyStorage([]byte(tc.payload))
			require.NoError(t, err)
			defer storage.Close()
			body := common.NewReplayableBodyReader(storage)
			req, err := http.NewRequest(http.MethodPost, "https://upstream.example/v1/chat/completions", body)
			require.NoError(t, err)
			ApplyUpstreamBodyMetadata(req, body)
			info := &relaycommon.RelayInfo{
				IsStream:                true,
				RelayFormat:             tc.relayFormat,
				FinalRequestRelayFormat: tc.finalFormat,
				ChannelMeta:             &relaycommon.ChannelMeta{},
			}
			got := permitsCancelledTextUsage(req, body, info)
			assert.Equal(t, tc.want, got)
			if tc.wantCandidates > 0 {
				assert.Equal(t, tc.wantCandidates, info.GeminiTextCandidates)
			}
		})
	}

	t.Run("disk-backed ReaderAt over 1 MiB with whitespace padding", func(t *testing.T) {
		payload := strings.Repeat(" ", 300) + `{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"` + largePadding + `"}]}` + strings.Repeat("\n", 300)
		file, err := os.CreateTemp(t.TempDir(), "cancel-usage-body-*.json")
		require.NoError(t, err)
		defer file.Close()
		_, err = file.WriteString(payload)
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPost, "https://upstream.example/v1/chat/completions", nil)
		require.NoError(t, err)
		req.ContentLength = int64(len(payload))
		req.GetBody = func() (io.ReadCloser, error) {
			return os.Open(file.Name())
		}
		info := &relaycommon.RelayInfo{
			IsStream:                true,
			RelayFormat:             types.RelayFormatOpenAI,
			FinalRequestRelayFormat: types.RelayFormatOpenAI,
		}
		assert.True(t, permitsCancelledTextUsage(req, nil, info))
	})
}
