package relay

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// hook 必须保留原始字节，重新序列化可能丢失未知字段。
// 只有未压缩的 SSE 转发路径使用 hook 的返回值，返回 false 会跳过当前片段。
type relayResponseHook func(data []byte) (bool, []byte)

const bufferedCopyChunkSize = 32 * 1024

func copyUpstreamResponseHeaders(dst, src http.Header) {
	for key, values := range src {
		copied := make([]string, len(values))
		copy(copied, values)
		dst[key] = copied
	}
}

func writeUpstreamResponseHeaders(w http.ResponseWriter, resp *http.Response) {
	copyUpstreamResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
}

// 只有成功的 SSE 响应按行处理，标为 SSE 的错误响应仍按普通响应处理。
func writeUpstreamResponse(w http.ResponseWriter, resp *http.Response, hook relayResponseHook) (int64, error) {
	if resp.Body == nil {
		writeUpstreamResponseHeaders(w, resp)
		return 0, nil
	}
	stream := resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices &&
		strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream")
	encoding := strings.ToLower(strings.TrimSpace(strings.Join(resp.Header.Values("Content-Encoding"), ",")))
	if encoding != "" && encoding != "identity" {
		return writeCompressedResponse(w, resp, encoding, stream, hook)
	}
	if stream {
		return writeSSEUpstreamResponse(w, resp, hook)
	}
	return writeBufferedUpstreamResponse(w, resp, hook)
}

// 边读边转发以降低首字节延迟。JSON 解析需要完整响应，故在结束时一次性交给 hook。
// 读写中断时，hook 仍能拿到已读部分。
func writeBufferedUpstreamResponse(w http.ResponseWriter, resp *http.Response, hook relayResponseHook) (int64, error) {
	writeUpstreamResponseHeaders(w, resp)
	if resp.Body == nil {
		return 0, nil
	}
	var observed []byte
	if hook != nil {
		observed = make([]byte, 0, bufferedCopyChunkSize)
	}
	buf := make([]byte, bufferedCopyChunkSize)
	var total int64
	var readErr error
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if hook != nil {
				observed = append(observed, chunk...)
			}
			written, writeErr := writeResponseBytes(w, chunk, nil, false)
			total += written
			if writeErr != nil {
				observeBufferedResponse(hook, observed)
				return total, writeErr
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}
	observeBufferedResponse(hook, observed)
	if readErr != nil {
		return total, fmt.Errorf("read upstream response: %w", readErr)
	}
	return total, nil
}

func observeBufferedResponse(hook relayResponseHook, body []byte) {
	if hook == nil {
		return
	}
	if body == nil {
		body = []byte{}
	}
	hook(body)
}

// 读到首行换行符即可转发，等待缓冲区填满会阻塞短事件。
func writeSSEUpstreamResponse(w http.ResponseWriter, resp *http.Response, hook relayResponseHook) (int64, error) {
	reader := bufio.NewReaderSize(resp.Body, 1024)
	firstLine, readErr := reader.ReadSlice('\n')
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, bufio.ErrBufferFull) {
		return 0, fmt.Errorf("read upstream SSE response: %w", readErr)
	}
	if errors.Is(readErr, io.EOF) && len(firstLine) < 1024 && !bytes.Contains(firstLine, []byte("\n")) {
		// 某些中转站把单行 JSON 标成 SSE，仅在短响应无换行结束时修正类型。
		resp.Header.Set("Content-Type", "application/json")
		writeUpstreamResponseHeaders(w, resp)
		return writeResponseBytes(w, firstLine, hook, true)
	}

	writeUpstreamResponseHeaders(w, resp)
	if errors.Is(readErr, bufio.ErrBufferFull) {
		// 继续读取会覆盖 ReadSlice 返回的缓冲区，先复制前缀再拼成完整事件行。
		prefix := append([]byte(nil), firstLine...)
		remainder, err := reader.ReadBytes('\n')
		firstLine = append(prefix, remainder...)
		readErr = err
	}
	var total int64
	line, lineErr := firstLine, readErr
	for {
		if len(line) > 0 {
			written, err := writeSSELine(w, line, hook)
			total += written
			if err != nil {
				return total, err
			}
			if isSSEBlankLine(line) {
				flushUpstreamResponse(w)
			}
		}
		if lineErr != nil {
			// 流可能在事件分隔空行之前结束或中断，仍需刷出已写的片段。
			flushUpstreamResponse(w)
			if errors.Is(lineErr, io.EOF) {
				return total, nil
			}
			return total, fmt.Errorf("read upstream SSE response: %w", lineErr)
		}
		line, lineErr = reader.ReadBytes('\n')
	}
}

func writeSSELine(w http.ResponseWriter, line []byte, hook relayResponseHook) (int64, error) {
	trimmedLine := bytes.TrimRight(line, "\n")
	if len(trimmedLine) == 0 {
		// 纯换行是事件分隔符，必须原样写出。
		return writeResponseBytes(w, line, nil, false)
	}

	processed := trimmedLine
	flush := true
	if hook != nil {
		flush, processed = hook(trimmedLine)
	}
	if !flush {
		return 0, nil
	}
	if bytes.HasSuffix(line, []byte("\n")) {
		processed = append(processed, '\n')
	}
	return writeResponseBytes(w, processed, nil, false)
}

func isSSEBlankLine(line []byte) bool {
	return len(bytes.TrimRight(line, "\r\n")) == 0
}

func writeResponseBytes(w http.ResponseWriter, data []byte, hook relayResponseHook, honorFlush bool) (int64, error) {
	processed := data
	flush := true
	if hook != nil {
		flush, processed = hook(data)
	}
	if honorFlush && !flush {
		return 0, nil
	}
	if len(processed) == 0 {
		return 0, nil
	}
	n, err := w.Write(processed)
	if err != nil {
		return int64(n), fmt.Errorf("write upstream response: %w", err)
	}
	if n != len(processed) {
		return int64(n), io.ErrShortWrite
	}
	return int64(n), nil
}

func flushUpstreamResponse(w http.ResponseWriter) {
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}
