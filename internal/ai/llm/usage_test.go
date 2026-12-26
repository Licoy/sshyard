package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				io.WriteString(w, strings.ReplaceAll(tc.body, "\n", "\r\n"))
			}))
			defer srv.Close()
			c := &Client{BaseURL: srv.URL, Format: tc.format, Model: "fake-model"}
			var got *Usage
			_, err := c.Stream(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}}, func(ev Event) {
				if ev.Usage != nil {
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
