// Package http 的本文件提供可注入底层连接策略的 gokit HTTP 客户端装配能力。
//
// 职责：
//   - 保留 gokit Request/Response、trace 和流式响应契约
//   - 允许基础设施 adapter 注入受限 dial、TLS dial 与重定向校验
//
// 边界：
//   - 不实现业务侧 SSRF 规则或代理协议
//   - 不暴露 resty 实例，调用方仍通过 gokit Client 发起请求
package http

import (
	"context"
	"crypto/tls"
	"net"
	stdhttp "net/http"
	"time"

	"github.com/go-resty/resty/v2"
)

// RedirectValidator 校验一次即将跟随的重定向。
//
// 参数：
//   - ctx: 当前重定向请求上下文
//   - rawURL: 即将访问的完整目标地址
//   - redirectCount: 已经历的请求数量；首次跳转为 1
//
// 返回：返回错误会立即停止重定向。
type RedirectValidator func(ctx context.Context, rawURL string, redirectCount int) error

// ClientTransportOptions 配置 gokit Client 使用的底层传输策略。
//
// 零值沿用 net/http Transport 的安全默认行为；调用方只应设置确有需要的字段。
type ClientTransportOptions struct {
	DialContext           func(ctx context.Context, network, address string) (net.Conn, error)
	DialTLSContext        func(ctx context.Context, network, address string) (net.Conn, error)
	TLSClientConfig       *tls.Config
	TLSHandshakeTimeout   time.Duration
	ResponseHeaderTimeout time.Duration
	IdleConnTimeout       time.Duration
	MaxIdleConns          int
	MaxIdleConnsPerHost   int
	ForceAttemptHTTP2     bool
	RedirectValidator     RedirectValidator
}

// NewClientWithTransport 创建保留 gokit 契约且使用自定义底层传输的客户端。
//
// 参数：
//   - opts: gokit 超时、默认 header/cookie、TLS 与代理配置
//   - transportOptions: 自定义 dial、连接池和重定向校验
//
// 返回：调用方仍通过 Client.Get/Post 等 gokit 方法发起请求。
//
// 注意：
//   - transportOptions 的 TLSClientConfig 会先克隆，避免调用方后续修改引发数据竞争
//   - opts 中显式 TLS/Proxy 配置仍由 gokit 既有逻辑应用在该 Transport 上
func NewClientWithTransport(opts *Options, transportOptions ClientTransportOptions) *Client {
	if opts == nil {
		opts = NewOptions()
	}
	clonedOptions := opts.Clone()
	transport := &stdhttp.Transport{
		DialContext:           transportOptions.DialContext,
		DialTLSContext:        transportOptions.DialTLSContext,
		TLSHandshakeTimeout:   transportOptions.TLSHandshakeTimeout,
		ResponseHeaderTimeout: transportOptions.ResponseHeaderTimeout,
		IdleConnTimeout:       transportOptions.IdleConnTimeout,
		MaxIdleConns:          transportOptions.MaxIdleConns,
		MaxIdleConnsPerHost:   transportOptions.MaxIdleConnsPerHost,
		ForceAttemptHTTP2:     transportOptions.ForceAttemptHTTP2,
	}
	if transportOptions.TLSClientConfig != nil {
		transport.TLSClientConfig = transportOptions.TLSClientConfig.Clone()
	}
	standardClient := &stdhttp.Client{Transport: transport, Timeout: clonedOptions.Timeout}
	if transportOptions.RedirectValidator != nil {
		standardClient.CheckRedirect = func(request *stdhttp.Request, via []*stdhttp.Request) error {
			return transportOptions.RedirectValidator(request.Context(), request.URL.String(), len(via))
		}
	}
	restyClient := resty.NewWithClient(standardClient)
	applyOptionsToRestyClient(restyClient, clonedOptions)
	return &Client{resty: restyClient, options: clonedOptions}
}
