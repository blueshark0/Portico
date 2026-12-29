package relay

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"

	"github.com/klauspost/compress/zstd"
)

// 解压观察只保留一行 SSE 或一个 JSON，限制单次解压膨胀，不限制转发总量。
const maxDecodedPayload = 32 << 20

// 解码器按需读取时先将原始字节写给客户端。独立保存传输错误，防止解码器吞掉或改写它。
type compressedRelayReader struct {
	src     io.Reader
	dst     http.ResponseWriter
	stream  bool
	written int64
	err     error
}

func (r *compressedRelayReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.src.Read(p)
	if n > 0 {
		written, writeErr := writeResponseBytes(r.dst, p[:n], nil, false)
		r.written += written
		if writeErr != nil {
			r.err = writeErr
			return 0, writeErr
		}
		if r.stream {
			flushUpstreamResponse(r.dst)
		}
	}
	r.err = err
	return n, err
}

func writeCompressedResponse(w http.ResponseWriter, resp *http.Response, encoding string, stream bool, hook relayResponseHook) (int64, error) {
	writeUpstreamResponseHeaders(w, resp)
	wire := &compressedRelayReader{src: resp.Body, dst: w, stream: stream}
	if hook != nil {
		// 缓冲解码器的小块读取，避免每次读取帧头都产生一次网络写入。
		src := bufio.NewReaderSize(wire, bufferedCopyChunkSize)
		if err := observeCompressedResponse(src, encoding, stream, hook); err != nil && (wire.err == nil || wire.err == io.EOF) {
			relayDebugf("无法解析压缩响应: %v", err)
		}
	}
	// 未支持的编码、损坏的压缩流和观察上限均不应截断客户端响应。
	_, err := io.Copy(io.Discard, wire)
	return wire.written, err
}

func observeCompressedResponse(src io.Reader, encoding string, stream bool, hook relayResponseHook) error {
	var decoded io.Reader
	switch encoding {
	case "gzip", "x-gzip":
		reader, err := gzip.NewReader(src)
		if err != nil {
			return err
		}
		defer reader.Close()
		decoded = reader
	case "zstd":
		// 单线程模式避免预读，所有 ResponseWriter 操作均留在请求协程。
		reader, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxDecodedPayload))
		if err != nil {
			return err
		}
		defer reader.Close()
		decoded = reader
	default:
		return nil
	}
	if stream {
		scanner := bufio.NewScanner(decoded)
		scanner.Buffer(make([]byte, bufferedCopyChunkSize), maxDecodedPayload)
		for scanner.Scan() {
			if line := scanner.Bytes(); len(line) > 0 {
				hook(line)
			}
		}
		return scanner.Err()
	}
	body, err := io.ReadAll(io.LimitReader(decoded, maxDecodedPayload+1))
	if err != nil {
		return err
	}
	if len(body) > maxDecodedPayload {
		return fmt.Errorf("decoded response exceeds %d bytes", maxDecodedPayload)
	}
	hook(body)
	return nil
}
