// Package http 的本文件补充流式调用需要的原始响应元数据投影。
//
// 职责：
//   - 暴露最终重定向地址与协议解析后的 Content-Length
//   - 避免调用方接触 resty 或标准库 Response
//
// 边界：
//   - 不读取或关闭响应体
//   - 无原始响应时返回安全零值
package http

// FinalURL 返回跟随重定向后的最终请求地址。
//
// 返回：没有可用原始请求时返回空字符串。
func (r *Response) FinalURL() string {
	if r == nil || r.raw == nil || r.raw.RawResponse == nil || r.raw.RawResponse.Request == nil || r.raw.RawResponse.Request.URL == nil {
		return ""
	}
	return r.raw.RawResponse.Request.URL.String()
}

// ContentLength 返回协议层解析后的响应体长度。
//
// 返回：分块或未知长度为 -1；没有原始响应时也返回 -1。
func (r *Response) ContentLength() int64 {
	if r == nil || r.raw == nil || r.raw.RawResponse == nil {
		return -1
	}
	return r.raw.RawResponse.ContentLength
}
