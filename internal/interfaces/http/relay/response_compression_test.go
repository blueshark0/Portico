package relay

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	observabilitydomain "portico/internal/observability/domain"
	observabilityinfra "portico/internal/observability/infrastructure"
	"portico/internal/shared/kernel"
)

type flushEncoder interface {
	io.WriteCloser
	Flush() error
}

func responseEncoder(t *testing.T, encoding string, dst io.Writer) flushEncoder {
	t.Helper()
	if encoding == "gzip" {
		return gzip.NewWriter(dst)
	}
	enc, err := zstd.NewWriter(dst, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func encodedBody(t *testing.T, encoding, payload string) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := responseEncoder(t, encoding, &buf)
	if _, err := io.WriteString(enc, payload); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func compressedResponse(encoding, contentType string, body io.Reader) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {contentType}, "Content-Encoding": {encoding}},
		Body:       io.NopCloser(body),
	}
}

func TestRelayCompressedUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name, encoding, contentType, payload string
		platform                             kernel.Platform
		input, output, cached, reasoning     int
		failed                               bool
	}{
		{"Codex SSE", "zstd", "text/event-stream; charset=utf-8",
			"event: response.completed\r\ndata: " + `{"type":"response.completed","response":{"status":"completed","model":"actual","usage":{"input_tokens":313,"output_tokens":5,"input_tokens_details":{"cached_tokens":100},"output_tokens_details":{"reasoning_tokens":2}}}}` + "\r\n\r\n",
			kernel.PlatformCodex, 213, 5, 100, 2, false},
		{"Claude SSE", "gzip", "text/event-stream",
			"data: " + `{"type":"message_start","message":{"model":"actual","usage":{"input_tokens":17,"cache_read_input_tokens":3}}}` + "\n\ndata: " + `{"type":"message_delta","usage":{"output_tokens":7}}`,
			kernel.PlatformClaude, 17, 7, 3, 0, false},
		{"Codex JSON", "gzip", "application/json", `{"model":"actual","usage":{"input_tokens":6,"output_tokens":4}}`, kernel.PlatformCodex, 6, 4, 0, 0, false},
		{"Codex incomplete", "zstd", "text/event-stream",
			"data: " + `{"type":"response.incomplete","response":{"model":"actual","usage":{"input_tokens":2,"output_tokens":1}}}` + "\n\n",
			kernel.PlatformCodex, 2, 1, 0, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := encodedBody(t, tc.encoding, tc.payload)
			resp := compressedResponse(tc.encoding, tc.contentType, bytes.NewReader(body))
			out := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(out)
			server := Server{tokenParserFor: func(p kernel.Platform) TokenUsageParser { return observabilityinfra.GetTokenParser(p) }}
			log := &observabilitydomain.RequestLog{}
			ok, err := server.relaySuccessResponse(&ForwardContext{GinCtx: ctx, Platform: tc.platform}, resp, time.Now(), log)
			if ok == tc.failed || (err != nil) != tc.failed {
				t.Fatalf("ok=%v err=%v", ok, err)
			}
			if out.Header().Get("Content-Encoding") != tc.encoding || out.Header().Get("Content-Type") != tc.contentType ||
				!bytes.Equal(out.Body.Bytes(), body) {
				t.Fatal("compressed response changed")
			}
			if log.ResponseModel != "actual" || log.InputTokens != tc.input || log.OutputTokens != tc.output ||
				log.CacheReadTokens != tc.cached || log.ReasoningTokens != tc.reasoning || log.TTFTSec <= 0 {
				t.Fatalf("wrong usage: %+v", log)
			}
		})
	}
}

func TestCompressedSSEBeforeEOF(t *testing.T) {
	for _, encoding := range []string{"gzip", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			pr, pw := io.Pipe()
			defer pr.Close()
			defer pw.Close()
			var wire bytes.Buffer
			enc := responseEncoder(t, encoding, &wire)
			out := newFlushCaptureWriter()
			observed := make(chan struct{}, 1)
			line := "data: " + strings.Repeat("x", 90<<10)
			done := make(chan error, 1)
			go func() {
				_, err := writeUpstreamResponse(out, compressedResponse(encoding, "text/event-stream", pr), func(data []byte) (bool, []byte) {
					if string(data) == line {
						observed <- struct{}{}
					}
					return true, data
				})
				done <- err
			}()
			sent := 0
			send := func() {
				t.Helper()
				if _, err := pw.Write(wire.Bytes()[sent:]); err != nil {
					t.Fatal(err)
				}
				sent = wire.Len()
			}
			for _, part := range []string{line[:12], line[12:] + "\n\n"} {
				if _, err := io.WriteString(enc, part); err != nil {
					t.Fatal(err)
				}
				if err := enc.Flush(); err != nil {
					t.Fatal(err)
				}
				send()
			}
			waitSignal(t, observed, "decoded event before EOF")
			if got, flushes := out.snapshot(); got != wire.String() || flushes == 0 {
				t.Fatal("compressed event not flushed before EOF")
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			send()
			pw.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if got, _ := out.snapshot(); got != wire.String() {
				t.Fatal("compressed trailer changed")
			}
		})
	}
}

func TestCompressedPassthroughOnDecodeFailure(t *testing.T) {
	for _, encoding := range []string{"br", "gzip", "zstd", "gzip, zstd"} {
		t.Run(encoding, func(t *testing.T) {
			wire := bytes.Repeat([]byte("not encoded\ndata: {}\n\n"), 5000)
			resp := compressedResponse(encoding, "text/event-stream", bytes.NewReader(wire))
			out := httptest.NewRecorder()
			n, err := writeUpstreamResponse(out, resp, func(data []byte) (bool, []byte) {
				t.Fatal("unexpected observation of raw bytes")
				return false, nil
			})
			if err != nil || n != int64(len(wire)) || !bytes.Equal(out.Body.Bytes(), wire) || !out.Flushed || out.Header().Get("Content-Encoding") != encoding {
				t.Fatalf("passthrough failed: n=%d err=%v", n, err)
			}
		})
	}
}

type compressedWriteFailure struct{ *httptest.ResponseRecorder }

func (w compressedWriteFailure) Write(p []byte) (int, error) {
	return 1, io.ErrClosedPipe
}

func TestCompressedTransportErrors(t *testing.T) {
	body := encodedBody(t, "gzip", "data: {}\n\n")
	hook := func(data []byte) (bool, []byte) { return true, data }
	src := io.MultiReader(bytes.NewReader(body), &errReader{err: context.Canceled})
	out := httptest.NewRecorder()
	n, err := writeUpstreamResponse(out, compressedResponse("gzip", "text/event-stream", src), hook)
	if !errors.Is(err, context.Canceled) || n != int64(len(body)) || !bytes.Equal(out.Body.Bytes(), body) {
		t.Fatalf("upstream cancellation: n=%d err=%v", n, err)
	}
	resp := compressedResponse("gzip", "text/event-stream", bytes.NewReader(body))
	n, err = writeUpstreamResponse(compressedWriteFailure{httptest.NewRecorder()}, resp, hook)
	if !errors.Is(err, io.ErrClosedPipe) || n != 1 {
		t.Fatalf("downstream write failure: n=%d err=%v", n, err)
	}
}

func TestCompressedErrorResponse(t *testing.T) {
	const message = "{\"error\":\"quota\"}"
	wire := encodedBody(t, "zstd", message)
	resp := compressedResponse("Zstd", "text/event-stream", bytes.NewReader(wire))
	resp.StatusCode = http.StatusTooManyRequests
	out := httptest.NewRecorder()
	var collector upstreamErrorCollector
	n, err := writeUpstreamResponse(out, resp, collector.hook)
	if err != nil || out.Code != resp.StatusCode || !bytes.Equal(out.Body.Bytes(), wire) || n != int64(len(wire)) || collector.buf.String() != message {
		t.Fatalf("compressed error: status=%d n=%d err=%v observed=%q", out.Code, n, err, collector.buf.String())
	}
}
