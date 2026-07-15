// trace_test.go 验证 Fiber 追踪中间件对入站 trace 的继承与安全回退。
//
// 职责：
//   - 覆盖公共与内部中间件对兼容 trace header 的复用
//   - 覆盖缺失、无效 trace 以及未配置 Tracer 时的新 trace 生成
//
// 边界：
//   - 不验证出站 HTTP trace 透传
//   - 不验证外部 tracing 系统上报
package fiber_handle

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/xsxdot/gokit/consts"
	"github.com/xsxdot/gokit/tracer"
)

func newTraceTestApp(t *testing.T, middleware fiber.Handler) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Use(middleware)
	app.Get("/ping", func(c *fiber.Ctx) error {
		traceID, _ := c.UserContext().Value(consts.TraceKey).(string)
		localTraceID, _ := c.Locals(consts.TraceKey).(string)
		if localTraceID != traceID {
			t.Fatalf("locals trace = %q, context trace = %q", localTraceID, traceID)
		}
		return c.SendString(traceID)
	})
	return app
}

func executeTraceRequest(t *testing.T, app *fiber.App, headerName string, headerValue string) string {
	t.Helper()
	req := httptest.NewRequest("GET", "/ping", nil)
	if headerName != "" {
		req.Header.Set(headerName, headerValue)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test error: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read trace response: %v", err)
	}
	return string(body)
}

func TestNewApiTracer_ReusesTraceHead(t *testing.T) {
	app := newTraceTestApp(t, NewApiTracer(TracerConfig{Tracer: tracer.NewSimpleTracer(), AppName: "trace-test"}))
	if got := executeTraceRequest(t, app, consts.TraceHeaderName, "upstream-trace-1"); got != "upstream-trace-1" {
		t.Fatalf("trace id = %q, want upstream trace", got)
	}
}

func TestNewApiTracer_ReusesCompatibleTraceHeaders(t *testing.T) {
	for _, headerName := range []string{consts.TraceHeaderXTraceID, consts.TraceHeaderXRequestID} {
		t.Run(headerName, func(t *testing.T) {
			app := newTraceTestApp(t, NewApiTracer(TracerConfig{Tracer: tracer.NewSimpleTracer(), AppName: "trace-test"}))
			if got := executeTraceRequest(t, app, headerName, "compatible-trace-1"); got != "compatible-trace-1" {
				t.Fatalf("trace id = %q, want compatible trace", got)
			}
		})
	}
}

func TestNewInternalTracer_StoresInheritedTraceInContext(t *testing.T) {
	app := newTraceTestApp(t, NewInternalTracer(TracerConfig{Tracer: tracer.NewSimpleTracer(), AppName: "trace-test"}))
	if got := executeTraceRequest(t, app, consts.TraceHeaderName, "internal-trace-1"); got != "internal-trace-1" {
		t.Fatalf("trace id = %q, want internal trace", got)
	}
}

func TestNewApiTracer_GeneratesTraceWhenMissing(t *testing.T) {
	app := newTraceTestApp(t, NewApiTracer(TracerConfig{Tracer: tracer.NewSimpleTracer(), AppName: "trace-test"}))
	if got := executeTraceRequest(t, app, "", ""); got == "" {
		t.Fatal("trace id is empty")
	}
}

func TestNewApiTracer_DefaultsTracerWhenUnset(t *testing.T) {
	app := newTraceTestApp(t, NewApiTracer(TracerConfig{AppName: "trace-test"}))
	if got := executeTraceRequest(t, app, "", ""); got == "" {
		t.Fatal("trace id is empty")
	}
}

type rejectingParentTracer struct{}

func (rejectingParentTracer) StartTrace(ctx context.Context, _ string) (context.Context, string, func()) {
	const traceID = "fallback-trace"
	return context.WithValue(ctx, consts.TraceKey, traceID), traceID, func() {}
}

func (rejectingParentTracer) StartTraceWithParent(ctx context.Context, _ string, _ string) (context.Context, string, func(), error) {
	return ctx, "", func() {}, errors.New("invalid parent trace")
}

func TestNewApiTracer_FallsBackWhenParentIsRejected(t *testing.T) {
	app := newTraceTestApp(t, NewApiTracer(TracerConfig{Tracer: rejectingParentTracer{}, AppName: "trace-test"}))
	if got := executeTraceRequest(t, app, consts.TraceHeaderName, "invalid-parent"); got != "fallback-trace" {
		t.Fatalf("trace id = %q, want fallback trace", got)
	}
}
