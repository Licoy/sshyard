package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStreamUsage(t *testing.T) {
	for _, tc := range []struct {
		name, format, contentType, body string
		want                            Usage
	}{
		{
			name: "chat SSE", format: FormatChat, contentType: "text/event-stream",
			body: "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1024,\"completion_tokens\":12,\"total_tokens\":1036}}\n\n" +
				"data: [DONE]\n\n",
			want: Usage{Input: 1024, Output: 12, Total: 1036},
		},
		{
			name: "chat JSON", format: FormatChat, contentType: "application/json",
			body: `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2048,"completion_tokens":13,"total_tokens":2061}}`,
			want: Usage{Input: 2048, Output: 13, Total: 2061},
		},
		{
			name: "chat total only", format: FormatChat, contentType: "text/event-stream",
			body: `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":null}

data: {"choices":[],"usage":{"total_tokens":81}}

data: [DONE]`,
			want: Usage{Total: 81},
		},
		{
			name: "responses SSE", format: FormatResponses, contentType: "text/event-stream",
			body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":3000,\"output_tokens\":10}}}\n\n",
			want: Usage{Input: 3000, Output: 10, Total: 3010},
		},
		{
			name: "responses JSON", format: FormatResponses, contentType: "application/json",
			body: `{"status":"completed","output":[],"usage":{"input_tokens":3100,"output_tokens":11}}`,
			want: Usage{Input: 3100, Output: 11, Total: 3111},
		},
		{
			name: "responses partial breakdown with total", format: FormatResponses, contentType: "application/json",
			body: `{"status":"completed","output":[],"usage":{"input_tokens":20,"total_tokens":24}}`,
			want: Usage{Input: 20, Total: 24},
		},
		{
			name: "anthropic SSE", format: FormatAnthropic, contentType: "text/event-stream",
			body: "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":4000,\"output_tokens\":1}}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n" +
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":20}}\n\n" +
				"data: {\"type\":\"message_stop\"}\n\n",
			want: Usage{Input: 4000, Output: 20, Total: 4020},
		},
		{
			name: "anthropic JSON", format: FormatAnthropic, contentType: "application/json",
			body: `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":5000,"output_tokens":8}}`,
			want: Usage{Input: 5000, Output: 8, Total: 5008},
		},
		{
			name: "anthropic cached JSON", format: FormatAnthropic, contentType: "application/json",
			body: `{"stop_reason":"end_turn","usage":{"input_tokens":0,"cache_read_input_tokens":21,"cache_creation_input_tokens":8,"output_tokens":5}}`,
			want: Usage{Input: 29, Output: 5, Total: 34},
		},
		{
			name: "anthropic cumulative deltas", format: FormatAnthropic, contentType: "text/event-stream",
			body: `data: {"type":"message_start","message":{"usage":{"input_tokens":4,"cache_read_input_tokens":20,"output_tokens":1}}}

data: {"type":"message_delta","usage":{"cache_creation_input_tokens":8,"output_tokens":6}}

data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":5,"cache_read_input_tokens":20,"output_tokens":11}}

data: {"type":"message_stop"}`,
			want: Usage{Input: 33, Output: 11, Total: 44},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Options *struct {
						Usage bool `json:"include_usage"`
					} `json:"stream_options"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if (request.Options != nil) != (tc.format == FormatChat) || request.Options != nil && !request.Options.Usage {
					t.Errorf("stream_options = %+v for %s", request.Options, tc.format)
				}
				w.Header().Set("Content-Type", tc.contentType)
				io.WriteString(w, strings.ReplaceAll(tc.body, "\n", "\r\n"))
			}))
			defer srv.Close()
			c := &Client{BaseURL: srv.URL, Format: tc.format, Model: "fake-model"}
			var got *Usage
			_, err := c.Stream(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}}, func(ev Event) {
				if ev.Usage != nil {
					if got != nil {
						t.Error("duplicate usage event")
					}
					got = ev.Usage
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || *got != tc.want {
				t.Fatalf("usage = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestChatStreamUsageCompatibility(t *testing.T) {
	srv, _, payload := serve(t, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	c := &Client{BaseURL: srv.URL, Model: "m"}
	if err := c.Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := decode(t, *payload)["stream_options"]; ok {
		t.Fatal("probe requested unused usage")
	}

	var calls atomic.Int32
	reject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unsupported stream_options", http.StatusBadRequest)
	}))
	defer reject.Close()
	c.BaseURL = reject.URL
	_, err := c.Stream(t.Context(), Request{}, func(Event) { t.Error("unexpected event") })
	var api *APIError
	if !errors.As(err, &api) || api.Status != http.StatusBadRequest || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestStreamUsageRequiresSuccessfulCompletion(t *testing.T) {
	const overLimit = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"total_tokens\":5}}\n\ndata: [DONE]\n\n"
	for _, tc := range []struct {
		format, body string
		limit        int
		want         error
	}{
		{FormatChat, `data: {"choices":[{"delta":{},"finish_reason":"length"}],"usage":{"total_tokens":12}}`, 0, ErrTokenLimit},
		{FormatChat, overLimit + "x", len(overLimit), ErrTooBig},
		{FormatResponses, `data: {"type":"response.incomplete","response":{"status":"incomplete","usage":{"input_tokens":1,"output_tokens":2}}}`, 0, ErrIncompleteResponse},
		{FormatAnthropic, `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":1,"output_tokens":2}}

data: {"type":"message_stop"}`, 0, ErrProtocol},
	} {
		srv, _, _ := serve(t, tc.body)
		c := &Client{Format: tc.format, BaseURL: srv.URL, Model: "m", MaxBytes: tc.limit}
		_, err := c.Stream(t.Context(), Request{}, func(ev Event) {
			if ev.Usage != nil {
				t.Errorf("%s: reported usage for failed request: %+v", tc.format, ev.Usage)
			}
		})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err=%v, want %v", tc.format, err, tc.want)
		}
	}
}

func TestStreamUsageInvalidCounts(t *testing.T) {
	for _, usage := range []string{
		`{}`, `{"input_tokens":5}`, `{"output_tokens":5}`,
		`{"input_tokens":0,"output_tokens":0}`, `{"input_tokens":-1,"output_tokens":10}`,
		`{"input_tokens":3,"output_tokens":5,"total_tokens":2}`,
		`{"input_tokens":3,"output_tokens":5,"total_tokens":20}`,
		`{"input_tokens":2,"cache_creation_input_tokens":-1,"output_tokens":5}`,
		fmt.Sprintf(`{"input_tokens":%d,"output_tokens":1}`, math.MaxInt),
		fmt.Sprintf(`{"cache_read_input_tokens":%d,"input_tokens":4,"output_tokens":1}`, math.MaxInt),
	} {
		srv, _, _ := serve(t, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":`+usage+`}`)
		c := &Client{Format: FormatAnthropic, BaseURL: srv.URL, Model: "m"}
		msg, err := c.Stream(t.Context(), Request{}, func(ev Event) {
			if ev.Usage != nil {
				t.Errorf("reported invalid usage %s as %+v", usage, ev.Usage)
			}
		})
		if err != nil || msg.Content != "ok" {
			t.Fatalf("reply lost: %+v, err=%v", msg, err)
		}
	}
}
