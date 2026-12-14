package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/tidwall/gjson"
)

const (
	claudeJSONReplyNoFenceClause = "Do not include any explanation, prose, or markdown code fences; output the raw JSON object and nothing else."
	claudeJSONObjectReply        = "Respond with ONLY a single valid JSON object. " + claudeJSONReplyNoFenceClause
	claudeJSONSchemaReply        = "Respond with ONLY a single JSON object that conforms to the JSON schema below. " + claudeJSONReplyNoFenceClause
)

// applyClaudeChatResponseFormat inlines the Chat Completions response_format
// into the Anthropic Messages system prompt. Anthropic has no equivalent
// request field on this path, and the OAuth/subscription upstreams may reject
// the structured-outputs beta, so the constraint travels as a prompt
// instruction instead. Returns true when JSON output was requested
// (json_object / json_schema), which enables the response-side fence unwrap.
// text, absent or unparseable formats leave the request untouched.
func applyClaudeChatResponseFormat(req *apicompat.AnthropicRequest, responseFormat json.RawMessage) bool {
	instruction, jsonOutput := claudeResponseFormatInstruction(responseFormat)
	if !jsonOutput {
		return false
	}
	appendClaudeSystemInstruction(req, instruction)
	return true
}

func claudeResponseFormatInstruction(responseFormat json.RawMessage) (string, bool) {
	if len(responseFormat) == 0 || !gjson.ValidBytes(responseFormat) {
		return "", false
	}
	format := gjson.ParseBytes(responseFormat)
	if !format.IsObject() {
		return "", false
	}
	switch format.Get("type").String() {
	case "json_object":
		return claudeJSONObjectReply, true
	case "json_schema":
		schema := format.Get("json_schema.schema")
		if !schema.IsObject() {
			schema = format.Get("schema")
		}
		if !schema.IsObject() {
			return claudeJSONObjectReply, true
		}
		instruction := claudeJSONSchemaReply
		name := format.Get("json_schema.name").String()
		if name == "" {
			name = format.Get("name").String()
		}
		if name != "" {
			instruction += "\nJSON schema name: " + name
		}
		return instruction + "\nJSON schema:\n" + compactJSONText(schema.Raw), true
	default:
		return "", false
	}
}

func compactJSONText(raw string) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(raw)); err != nil {
		return raw
	}
	return buf.String()
}

// appendClaudeSystemInstruction appends instruction to the Anthropic system
// field, preserving the client's own system prompt in both the plain-string
// and the content-block-array encodings.
func appendClaudeSystemInstruction(req *apicompat.AnthropicRequest, instruction string) {
	if req == nil {
		return
	}
	system := bytes.TrimSpace(req.System)
	switch {
	case len(system) > 0 && system[0] == '[':
		var blocks []apicompat.AnthropicContentBlock
		if err := json.Unmarshal(system, &blocks); err != nil {
			req.System, _ = json.Marshal(instruction)
			return
		}
		blocks = append(blocks, apicompat.AnthropicContentBlock{Type: "text", Text: instruction})
		req.System, _ = json.Marshal(blocks)
	case len(system) > 0 && system[0] == '"':
		var existing string
		if err := json.Unmarshal(system, &existing); err != nil {
			req.System, _ = json.Marshal(instruction)
			return
		}
		combined := instruction
		if strings.TrimSpace(existing) != "" {
			combined = existing + "\n\n" + instruction
		}
		req.System, _ = json.Marshal(combined)
	default:
		req.System, _ = json.Marshal(instruction)
	}
}

// unwrapFencedJSONContent returns the inner JSON when content is exactly one
// markdown code fence (```json or ```) around a valid JSON value, and nothing
// else. Prose, other fence languages, and non-JSON payloads are left alone.
func unwrapFencedJSONContent(content string) (string, bool) {
	trimmed := strings.TrimSpace(content)
	if len(trimmed) <= 6 || !strings.HasPrefix(trimmed, "```") || !strings.HasSuffix(trimmed, "```") {
		return "", false
	}
	inner := trimmed[3 : len(trimmed)-3]
	nl := strings.IndexByte(inner, '\n')
	if nl < 0 {
		return "", false
	}
	if info := strings.TrimSpace(inner[:nl]); info != "" && !strings.EqualFold(info, "json") {
		return "", false
	}
	body := strings.TrimSpace(inner[nl+1:])
	if body == "" || !gjson.Valid(body) {
		return "", false
	}
	return body, true
}

// stripFencedJSONChatResponse unwraps markdown-fenced JSON in buffered chat
// completion messages. Only the message content is touched, and only when it
// is nothing but a single fenced JSON block.
func stripFencedJSONChatResponse(resp *apicompat.ChatCompletionsResponse) {
	if resp == nil {
		return
	}
	for i := range resp.Choices {
		msg := &resp.Choices[i].Message
		if len(msg.Content) == 0 {
			continue
		}
		var content string
		if err := json.Unmarshal(msg.Content, &content); err != nil {
			continue
		}
		if unwrapped, ok := unwrapFencedJSONContent(content); ok {
			msg.Content, _ = json.Marshal(unwrapped)
		}
	}
}
