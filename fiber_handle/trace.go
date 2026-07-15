package fiber_handle

import (
	"context"
	"strings"

	consts "github.com/xsxdot/gokit/consts"
	logger "github.com/xsxdot/gokit/logger"
	tracer "github.com/xsxdot/gokit/tracer"

	"github.com/gofiber/fiber/v2"
)

// TracerConfig 定义 Fiber trace 中间件使用的追踪实现和应用标识。
//
// 参数：
//   - Tracer: 追踪实现；为空时使用 SimpleTracer
//   - AppName: 调用方应用标识，保留给具体追踪实现和诊断使用
type TracerConfig struct {
	Tracer  tracer.Tracer
	AppName string
}

// NewApiTracer 创建公共 API trace 中间件。
//
// 返回：
//   - Fiber 中间件；优先继承受支持的入站 trace header，否则生成新 trace
//
// 注意：
//   - traceID 同时写入 UserContext 和 Locals，供日志、错误链和业务代码复用
//   - 无效父 trace 会安全回退为新 trace，不中断请求
func NewApiTracer(config TracerConfig) fiber.Handler {
	return func(c *fiber.Ctx) error {
		url := strings.SplitN(c.OriginalURL(), "?", 2)[0]
		ctx := c.UserContext()

		ctx, traceID, finish := startTraceWithIncomingParent(ctx, config, strings.TrimPrefix(url, "/"), incomingTraceID(c))
		defer finish()

		ctx = context.WithValue(ctx, consts.TraceKey, traceID)
		c.SetUserContext(ctx)
		c.Locals(consts.TraceKey, traceID)
		return c.Next()
	}
}

// NewInternalTracer 创建内部服务 trace 中间件。
//
// 返回：
//   - Fiber 中间件；继承逻辑、上下文写入和错误回退与 NewApiTracer 保持一致
//
// 注意：
//   - 保留独立入口以兼容现有内部服务装配，不在此处处理鉴权
func NewInternalTracer(config TracerConfig) fiber.Handler {
	return func(c *fiber.Ctx) error {
		url := strings.SplitN(c.OriginalURL(), "?", 2)[0]
		ctx := c.UserContext()

		ctx, traceID, finish := startTraceWithIncomingParent(ctx, config, strings.TrimPrefix(url, "/"), incomingTraceID(c))
		defer finish()

		ctx = context.WithValue(ctx, consts.TraceKey, traceID)
		c.SetUserContext(ctx)
		c.Locals(consts.TraceKey, traceID)
		return c.Next()
	}
}

// incomingTraceID 按明确优先级读取兼容的入站 trace header。
func incomingTraceID(c *fiber.Ctx) string {
	for _, headerName := range []string{consts.TraceHeaderName, consts.TraceHeaderXTraceID, consts.TraceHeaderXRequestID} {
		if traceID := strings.TrimSpace(c.Get(headerName)); traceID != "" {
			return traceID
		}
	}
	return ""
}

// startTraceWithIncomingParent 统一公共与内部中间件的父 trace 继承和回退语义。
func startTraceWithIncomingParent(ctx context.Context, config TracerConfig, name string, parentTraceID string) (context.Context, string, func()) {
	traceProvider := config.Tracer
	if traceProvider == nil {
		traceProvider = tracer.NewSimpleTracer()
	}
	if parentTraceID == "" {
		return traceProvider.StartTrace(ctx, name)
	}

	nextCtx, traceID, finish, err := traceProvider.StartTraceWithParent(ctx, name, parentTraceID)
	if err == nil && strings.TrimSpace(traceID) != "" {
		return nextCtx, traceID, finish
	}
	if finish != nil {
		finish()
	}

	// 成功请求由后续 API logger 携带 traceID 统一记录；这里只记录异常回退，避免热路径重复日志。
	log := logger.GetLogger().WithEntryName("FiberTracer").WithField("trace_name", name)
	if err != nil {
		log = log.WithErr(err)
	}
	log.Warn("继承上游 trace 失败，已生成新 trace")
	return traceProvider.StartTrace(ctx, name)
}
