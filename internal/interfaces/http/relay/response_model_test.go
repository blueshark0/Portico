package relay

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	observabilitydomain "portico/internal/observability/domain"
	observabilityinfra "portico/internal/observability/infrastructure"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

type responseModelLogSink struct {
	entry *observabilitydomain.RequestLog
}

func (s *responseModelLogSink) Process(batch []*observabilitydomain.RequestLog) error {
	if len(batch) > 0 {
		return s.ProcessSingle(batch[len(batch)-1])
	}
	return nil
}

func (s *responseModelLogSink) ProcessSingle(item *observabilitydomain.RequestLog) error {
	copied := *item
	s.entry = &copied
	return nil
}

func TestForwardRequestCapturesClaudeAndCodexResponseModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name          string
		platform      kernel.Platform
		targetModel   string
		contentType   string
		payload       string
		responseModel string
	}{
		{
			name:          "Claude SSE",
			platform:      kernel.PlatformClaude,
			targetModel:   "claude-sonnet-4-5",
			contentType:   "text/event-stream",
			payload:       "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-3-5-haiku-20241022\"}}\n\n",
			responseModel: "claude-3-5-haiku-20241022",
		},
		{
			name:          "Codex JSON",
			platform:      kernel.PlatformCodex,
			targetModel:   "gpt-5",
			contentType:   "application/json",
			payload:       `{"id":"resp_1","model":"gpt-5-2025-08-07","usage":{"input_tokens":3,"output_tokens":1}}`,
			responseModel: "gpt-5-2025-08-07",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sink := &responseModelLogSink{}
			server := &Server{
				tokenParserFor: func(platform kernel.Platform) TokenUsageParser {
					return observabilityinfra.GetTokenParser(platform)
				},
				requestLogSink: sink,
				upstreamClients: map[upstreamClientOptions]*http.Client{
					{}: {Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Status:     "200 OK",
							Header:     http.Header{"Content-Type": []string{tt.contentType}},
							Body:       io.NopCloser(bytes.NewBufferString(tt.payload)),
							Request:    req,
						}, nil
					})},
				},
			}
			recorder := httptest.NewRecorder()
			ginCtx, _ := gin.CreateTestContext(recorder)
			ginCtx.Request = httptest.NewRequest(http.MethodPost, "/", nil)

			ok, err := server.forwardRequest(&ForwardContext{
				GinCtx:    ginCtx,
				Platform:  tt.platform,
				Provider:  &routingdomain.Provider{Name: "p", APIURL: "https://provider.example"},
				Endpoint:  "/v1/test",
				Model:     tt.targetModel,
				BodyBytes: []byte(`{"model":"requested"}`),
			})
			if err != nil || !ok {
				t.Fatalf("forwardRequest: ok=%v err=%v", ok, err)
			}
			if got := recorder.Body.String(); got != tt.payload {
				t.Fatalf("response must remain byte-identical:\n got: %q\nwant: %q", got, tt.payload)
			}
			if sink.entry == nil {
				t.Fatal("expected request log to be captured")
			}
			if sink.entry.Model != tt.targetModel || sink.entry.ResponseModel != tt.responseModel {
				t.Fatalf("logged models = target %q, upstream %q", sink.entry.Model, sink.entry.ResponseModel)
			}
		})
	}
}
