// Package http 的本测试文件验证自定义 transport 仍保留 gokit 流式响应契约。
//
// 职责：
//   - 固化自定义 dial 与重定向校验确实由底层请求使用
//   - 固化最终 URL、Content-Length 与 RawBodyStream 可同时读取
//
// 边界：
//   - 仅连接 httptest，不访问公网或代理
//   - 不验证业务侧 SSRF 策略
package http

import (
	"context"
	"io"
	"net"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewClientWithTransportPreservesStreamingAndRedirectMetadata(t *testing.T) {
	server := httptest.NewServer(stdhttp.HandlerFunc(func(writer stdhttp.ResponseWriter, request *stdhttp.Request) {
		if request.URL.Path == "/start" {
			stdhttp.Redirect(writer, request, "/final", stdhttp.StatusFound)
			return
		}
		writer.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(writer, "ok")
	}))
	defer server.Close()
	serverAddress := strings.TrimPrefix(server.URL, "http://")

	redirects := 0
	client := NewClientWithTransport(&Options{Timeout: time.Second}, ClientTransportOptions{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, serverAddress)
		},
		RedirectValidator: func(_ context.Context, rawURL string, redirectCount int) error {
			redirects = redirectCount
			if !strings.HasSuffix(rawURL, "/final") {
				t.Fatalf("redirect URL = %q", rawURL)
			}
			return nil
		},
	})
	response := client.Get("http://safe.example/start").SetDoNotParseResponse(true).Do()
	if response.Err() != nil {
		t.Fatalf("streaming request: %v", response.Err())
	}
	defer response.RawBodyStream().Close()
	body, err := io.ReadAll(response.RawBodyStream())
	if err != nil || string(body) != "ok" {
		t.Fatalf("stream body = %q, err=%v", body, err)
	}
	if redirects != 1 || response.ContentLength() != 2 || !strings.HasSuffix(response.FinalURL(), "/final") {
		t.Fatalf("response metadata redirects=%d length=%d final=%q", redirects, response.ContentLength(), response.FinalURL())
	}
}
