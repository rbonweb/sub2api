//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const claudeResponseFormatTestSchema = `{
  "type": "object",
  "properties": {
    "title": {"type": "string"},
    "tags": {"type": "array", "items": {"type": "string"}}
  },
  "required": ["title", "tags"]
}`

const claudeResponseFormatCompactSchema = `{"type":"object","properties":{"title":{"type":"string"},"tags":{"type":"array","items":{"type":"string"}}},"required":["title","tags"]}`

const claudeJSONObjectInstructionText = "Respond with ONLY a single valid JSON object."
const claudeJSONObjectFullInstruction = claudeJSONObjectInstructionText + " Do not include any explanation, prose, or markdown code fences; output the raw JSON object and nothing else."
const claudeJSONSchemaInstructionText = "Respond with ONLY a single JSON object"

// anthropicTextSSE builds a minimal Anthropic SSE stream whose single text
// block carries text (streamed as a text_delta, as real upstreams do).
func anthropicTextSSE(text string) string {
	escaped, _ := json.Marshal(text)
	return strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":{"id":"msg_rf","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-5","stop_reason":"","usage":{"input_tokens":10}}}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"",
		"event: content_block_delta",
		fmt.Sprintf(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%s}}`, escaped),
		"",
		"event: content_block_stop",
		`data: {"type":"content_block_stop","index":0}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		"",
		"event: message_stop",
		`data: {"type":"message_stop"}`,
		"",
	}, "\n")
}

func runClaudeCCForward(t *testing.T, account *Account, body []byte, reply string) ([]byte, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(reply)),
	}}}
	svc := &GatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
	require.NoError(t, err)
	require.Len(t, upstream.requestBodies, 1)
	return upstream.requestBodies[0], rec
}

func claudeResponseFormatTestAccount() *Account {
	return &Account{
		ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test"},
	}
}

func claudeJSONSchemaResponseFormat(name string) string {
	if name == "" {
		return `{"type":"json_schema","json_schema":{"schema":` + claudeResponseFormatTestSchema + `}}`
	}
	return fmt.Sprintf(`{"type":"json_schema","json_schema":{"name":%q,"schema":%s,"strict":true}}`, name, claudeResponseFormatTestSchema)
}

func TestClaudeChatCompletionsJSONSchemaInlinedIntoSystem(t *testing.T) {
	baseBody := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"system","content":"You are a precise research assistant."},{"role":"user","content":"Come up with a title and tags."}]}`)
	formatBody := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"system","content":"You are a precise research assistant."},{"role":"user","content":"Come up with a title and tags."}],"response_format":` + claudeJSONSchemaResponseFormat("title_tags") + `}`)

	baseSent, _ := runClaudeCCForward(t, claudeResponseFormatTestAccount(), baseBody, anthropicTextSSE("ok"))
	sent, _ := runClaudeCCForward(t, claudeResponseFormatTestAccount(), formatBody, anthropicTextSSE("ok"))

	system := gjson.GetBytes(sent, "system").String()
	require.True(t, strings.HasPrefix(system, "You are a precise research assistant.\n\n"), system)
	require.Contains(t, system, claudeJSONSchemaInstructionText)
	require.Contains(t, system, "JSON schema name: title_tags")
	require.Contains(t, system, claudeResponseFormatCompactSchema)

	// The client's messages are untouched; only the system prompt gained the instruction.
	require.Equal(t, gjson.GetBytes(baseSent, "messages").Raw, gjson.GetBytes(sent, "messages").Raw)
	require.Equal(t, "Come up with a title and tags.", gjson.GetBytes(sent, "messages.0.content").String())

	// No native anthropic structured-output fields are used.
	require.False(t, gjson.GetBytes(sent, "output_format").Exists(), string(sent))
	require.False(t, gjson.GetBytes(sent, "output_config.format").Exists(), string(sent))
}

func TestClaudeChatCompletionsJSONObjectInlinedIntoSystem(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],"response_format":{"type":"json_object"}}`)
	sent, _ := runClaudeCCForward(t, claudeResponseFormatTestAccount(), body, anthropicTextSSE("ok"))

	system := gjson.GetBytes(sent, "system").String()
	require.Equal(t, claudeJSONObjectFullInstruction, system)
	require.False(t, gjson.GetBytes(sent, "output_format").Exists(), string(sent))
	require.False(t, gjson.GetBytes(sent, "output_config.format").Exists(), string(sent))
}

func TestClaudeChatCompletionsResponseFormatTextAndAbsentUnchanged(t *testing.T) {
	base := []byte(`{"model":"claude-sonnet-4-5","stream":true,"messages":[{"role":"system","content":"Be terse."},{"role":"user","content":"hi"}]}`)
	baseSent, _ := runClaudeCCForward(t, claudeResponseFormatTestAccount(), base, anthropicTextSSE("ok"))

	for name, format := range map[string]string{
		"text":         `{"type":"text"}`,
		"null":         `null`,
		"non-object":   `"json_object"`,
		"unknown type": `{"type":"json"}`,
		"empty object": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := []byte(`{"model":"claude-sonnet-4-5","stream":true,"messages":[{"role":"system","content":"Be terse."},{"role":"user","content":"hi"}],"response_format":` + format + `}`)
			sent, _ := runClaudeCCForward(t, claudeResponseFormatTestAccount(), body, anthropicTextSSE("ok"))
			require.Equal(t, string(baseSent), string(sent), "response_format %s must not change the upstream body", format)
		})
	}
}

func TestApplyClaudeChatResponseFormatSystemShapes(t *testing.T) {
	schemaFormat := json.RawMessage(claudeJSONSchemaResponseFormat("title_tags"))

	t.Run("no system", func(t *testing.T) {
		req := &apicompat.AnthropicRequest{}
		require.True(t, applyClaudeChatResponseFormat(req, schemaFormat))
		require.Equal(t, gjson.String, gjson.ParseBytes(req.System).Type)
		require.Contains(t, gjson.ParseBytes(req.System).String(), "JSON schema name: title_tags")
	})

	t.Run("string system preserved", func(t *testing.T) {
		req := &apicompat.AnthropicRequest{System: json.RawMessage(`"You are helpful."`)}
		require.True(t, applyClaudeChatResponseFormat(req, schemaFormat))
		system := gjson.ParseBytes(req.System).String()
		require.True(t, strings.HasPrefix(system, "You are helpful.\n\n"), system)
		require.Contains(t, system, claudeResponseFormatCompactSchema)
	})

	t.Run("array system preserved", func(t *testing.T) {
		req := &apicompat.AnthropicRequest{System: json.RawMessage(`[{"type":"text","text":"You are helpful."}]`)}
		require.True(t, applyClaudeChatResponseFormat(req, schemaFormat))
		var blocks []apicompat.AnthropicContentBlock
		require.NoError(t, json.Unmarshal(req.System, &blocks))
		require.Len(t, blocks, 2)
		require.Equal(t, "You are helpful.", blocks[0].Text)
		require.Equal(t, "text", blocks[1].Type)
		require.Contains(t, blocks[1].Text, claudeJSONSchemaInstructionText)
	})

	t.Run("json schema without schema falls back to json object", func(t *testing.T) {
		req := &apicompat.AnthropicRequest{}
		require.True(t, applyClaudeChatResponseFormat(req, json.RawMessage(`{"type":"json_schema","json_schema":{"name":"x"}}`)))
		require.Equal(t, claudeJSONObjectFullInstruction, gjson.ParseBytes(req.System).String())
	})

	t.Run("text leaves request untouched", func(t *testing.T) {
		req := &apicompat.AnthropicRequest{System: json.RawMessage(`"You are helpful."`)}
		require.False(t, applyClaudeChatResponseFormat(req, json.RawMessage(`{"type":"text"}`)))
		require.Equal(t, `"You are helpful."`, string(req.System))
	})
}

func TestUnwrapFencedJSONContent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		want    string
		ok      bool
	}{
		{name: "json fence", content: "```json\n{\"title\":\"t\",\"tags\":[\"a\"]}\n```", want: `{"title":"t","tags":["a"]}`, ok: true},
		{name: "plain fence", content: "```\n{\"a\":1}\n```", want: `{"a":1}`, ok: true},
		{name: "uppercase json fence", content: "```JSON\n{\"a\":1}\n```", want: `{"a":1}`, ok: true},
		{name: "json array fence", content: "```json\n[1,2,3]\n```", want: `[1,2,3]`, ok: true},
		{name: "surrounding whitespace", content: "\n```json\n{\"a\":1}\n```\n", want: `{"a":1}`, ok: true},
		{name: "prose before fence", content: "Here you go:\n```json\n{\"a\":1}\n```", ok: false},
		{name: "prose after fence", content: "```json\n{\"a\":1}\n```\nHope this helps!", ok: false},
		{name: "fenced non-json", content: "```json\nnot json\n```", ok: false},
		{name: "other language fence", content: "```python\nprint(1)\n```", ok: false},
		{name: "raw json", content: `{"a":1}`, ok: false},
		{name: "plain text", content: "hello", ok: false},
		{name: "unterminated fence", content: "```json\n{\"a\":1}", ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := unwrapFencedJSONContent(tc.content)
			require.Equal(t, tc.ok, ok)
			if tc.ok {
				require.Equal(t, tc.want, got)
			} else {
				require.Equal(t, "", got)
			}
		})
	}
}

func TestHandleCCBufferedFromAnthropicStripsOnlyFencedJSONWhenRequested(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name   string
		text   string
		unwrap bool
		want   string
	}{
		{name: "fenced json stripped", text: "```json\n{\"title\":\"t\",\"tags\":[\"a\"]}\n```", unwrap: true, want: `{"title":"t","tags":["a"]}`},
		{name: "fenced json kept when not requested", text: "```json\n{\"a\":1}\n```", unwrap: false, want: "```json\n{\"a\":1}\n```"},
		{name: "prose around fence kept", text: "Here you go:\n```json\n{\"a\":1}\n```", unwrap: true, want: "Here you go:\n```json\n{\"a\":1}\n```"},
		{name: "plain text kept", text: "hello", unwrap: true, want: "hello"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			resp := &http.Response{
				Header: http.Header{"x-request-id": []string{"rid_rf_buffered"}},
				Body:   io.NopCloser(strings.NewReader(anthropicTextSSE(tc.text))),
			}
			_, err := (&GatewayService{}).handleCCBufferedFromAnthropic(resp, c, "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), tc.unwrap)
			require.NoError(t, err)
			require.Equal(t, tc.want, gjson.Get(rec.Body.String(), "choices.0.message.content").String())
		})
	}
}

func TestHandleCCStreamingFromAnthropicKeepsFence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	resp := &http.Response{
		Header: http.Header{"x-request-id": []string{"rid_rf_stream"}},
		Body:   io.NopCloser(strings.NewReader(anthropicTextSSE("```json\n{\"a\":1}\n```"))),
	}
	_, err := (&GatewayService{}).handleCCStreamingFromAnthropic(resp, c, "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now())
	require.NoError(t, err)
	// Streaming writes text deltas as-is; the fence is not rewritten mid-stream.
	require.Contains(t, rec.Body.String(), "```json")
	require.Contains(t, rec.Body.String(), "[DONE]")
}

func TestNativeAnthropicChatCompletionsJSONSchemaHonored(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			fenced := "```json\n{\"title\":\"t\",\"tags\":[\"a\"]}\n```"
			upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(anthropicTextSSE(fenced))),
			}}}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			body := []byte(`{"model":"claude-sonnet-4-5","stream":` + fmt.Sprintf("%t", stream) + `,"messages":[{"role":"user","content":"hi"}],"response_format":` + claudeJSONSchemaResponseFormat("title_tags") + `}`)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))

			_, err := svc.forwardChatCompletionsViaNativeAnthropic(context.Background(), c, nativeAnthropicTestAccount(), body, "")
			require.NoError(t, err)
			require.Len(t, upstream.requestBodies, 1)
			sent := upstream.requestBodies[0]
			require.Contains(t, gjson.GetBytes(sent, "system").String(), claudeJSONSchemaInstructionText)
			require.Contains(t, gjson.GetBytes(sent, "system").String(), claudeResponseFormatCompactSchema)
			require.False(t, gjson.GetBytes(sent, "output_format").Exists(), string(sent))

			if stream {
				require.Contains(t, rec.Body.String(), "```json")
			} else {
				// Non-streaming responses unwrap a pure fenced JSON reply.
				require.Equal(t, `{"title":"t","tags":["a"]}`, gjson.Get(rec.Body.String(), "choices.0.message.content").String())
			}
		})
	}
}

func TestClaudeChatCompletionsOAuthMimicryKeepsInstruction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(anthropicTextSSE("ok"))),
	}}}
	svc := &GatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := &Account{
		ID: 2, Platform: PlatformAnthropic, Type: AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "test-token"},
	}
	body := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"system","content":"You are a precise research assistant."},{"role":"user","content":"hi"}],"response_format":{"type":"json_object"}}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))

	_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
	require.NoError(t, err)
	require.Len(t, upstream.requestBodies, 1)
	sent := string(upstream.requestBodies[0])
	// The OAuth mimicry rewrites the system field, but the client system prompt
	// and the appended JSON instruction must both survive in the request.
	require.Contains(t, sent, claudeJSONObjectInstructionText)
	require.Contains(t, sent, "You are a precise research assistant.")
}
