package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/tools"
)

func TestStreamPartFrameSerializesAllPartTypes(t *testing.T) {
	call := core.ToolCall{ID: "c1", Name: "calculator", Arguments: json.RawMessage(`{"x":1}`)}
	usage := core.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 7}
	cases := []struct {
		part ai.StreamPart
		want []string
	}{
		{ai.StreamPart{Type: ai.StreamPartToolCall, ToolCall: &call}, []string{`"type":"tool-call"`, `"tool_call":{"id":"c1","name":"calculator","arguments":{"x":1}`}},
		{ai.StreamPart{Type: ai.StreamPartToolResult, ToolName: "calculator", ToolResult: &tools.ToolResult{ToolCallID: "c1", Content: "2"}}, []string{`"type":"tool-result"`, `"tool_result":{"tool_call_id":"c1","content":"2"}`, `"tool_name":"calculator"`}},
		{ai.StreamPart{Type: ai.StreamPartToolApprovalRequest, Approval: &ai.PendingApproval{ToolCall: call, Reason: "needs ok"}}, []string{`"type":"tool-approval-request"`, `"approval":{"tool_call":{"id":"c1"`, `"reason":"needs ok"`}},
		{ai.StreamPart{Type: ai.StreamPartStepFinish, Step: &ai.StepResult{StepNumber: 1, Usage: usage}}, []string{`"type":"step-finish"`, `"step":{"step_number":1`}},
		{ai.StreamPart{Type: ai.StreamPartFinish, FinishReason: "stop", StoppedBy: "completed", Usage: &usage}, []string{`"type":"finish"`, `"finish_reason":"stop"`, `"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}`}},
		{ai.StreamPart{Type: ai.StreamPartError, Error: errors.New("boom")}, []string{`"type":"error"`, `"error":"boom"`}},
	}
	for _, c := range cases {
		frame := streamPartFrame{StreamPart: c.part}
		if c.part.Error != nil {
			frame.ErrorMessage = c.part.Error.Error()
		}
		b, err := json.Marshal(frame)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(string(b), w) {
				t.Fatalf("%s: missing %s in %s", c.part.Type, w, b)
			}
		}
	}
}

func TestTopicMatches(t *testing.T) {
	for _, c := range []struct {
		sub, topic string
		want       bool
	}{
		{"*", "agent:a", true},
		{"agent:a", "agent:a", true},
		{"agent:a", "agent:b", false},
		{"agent:*", "agent:b", true},
		{"agent:*", "agents", false},
		{"channel:orders:*", "channel:orders:created", true},
		{"jobs", "job:1", false},
	} {
		if got := topicMatches(c.sub, c.topic); got != c.want {
			t.Errorf("topicMatches(%q,%q)=%v", c.sub, c.topic, got)
		}
	}
}
