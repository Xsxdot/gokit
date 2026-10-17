// 本文件验证附件下载预签名地址的公开契约。
//
// 职责：
//   - 锁定 Content-Disposition 按 RFC 5987 编码非 ASCII 文件名并带 ASCII 兜底名
//   - 锁定 GetPublicDownloadUrl 不受内网下载配置影响，GetDownloadUrl 保留内部语义
//
// 边界：
//   - 不访问真实 OSS 网络
//   - 只从 URL 主机名和 response-content-disposition 参数观察行为
package oss

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/xsxdot/gokit/config"
)

func newDownloadTestService(t *testing.T, cfg config.OssConfig) *AliyunService {
	t.Helper()
	cfg.AccessKeyID = "test-access-key"
	cfg.AccessKeySecret = "test-access-secret"
	cfg.Bucket = "media-bucket"
	cfg.Region = "cn-hangzhou"
	service, err := NewAliyunService(&cfg)
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}
	return service
}

func parseSignedURL(t *testing.T, rawURL string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	return parsed
}

func TestAttachmentDisposition(t *testing.T) {
	cases := map[string]string{
		"采购单 2026.pdf":   `attachment; filename="___ 2026.pdf"; filename*=UTF-8''%E9%87%87%E8%B4%AD%E5%8D%95%202026.pdf`,
		"report.xlsx":    `attachment; filename="report.xlsx"; filename*=UTF-8''report.xlsx`,
		"a\"b;c\r\n.txt": `attachment; filename="a_b;c__.txt"; filename*=UTF-8''a%22b%3Bc%0D%0A.txt`,
	}
	for name, want := range cases {
		if got := attachmentDisposition(name); got != want {
			t.Errorf("attachmentDisposition(%q)\n got  %s\n want %s", name, got, want)
		}
	}
}

func TestGetDownloadUrlEncodesChineseFilename(t *testing.T) {
	service := newDownloadTestService(t, config.OssConfig{})

	for _, get := range []func(context.Context, string, string, int64, time.Duration) (string, error){
		service.GetDownloadUrl, service.GetPublicDownloadUrl,
	} {
		signedURL, err := get(context.Background(), "files/purchase.pdf", "采购单 2026.pdf", 0, time.Minute)
		if err != nil {
			t.Fatalf("download url error = %v", err)
		}
		got := parseSignedURL(t, signedURL).Query().Get("response-content-disposition")
		want := `attachment; filename="___ 2026.pdf"; filename*=UTF-8''%E9%87%87%E8%B4%AD%E5%8D%95%202026.pdf`
		if got != want {
			t.Fatalf("response-content-disposition = %q, want %q", got, want)
		}
	}
}

func TestGetDownloadUrlOmitsDispositionWithoutName(t *testing.T) {
	service := newDownloadTestService(t, config.OssConfig{})
	signedURL, err := service.GetPublicDownloadUrl(context.Background(), "files/a.pdf", "", 0, time.Minute)
	if err != nil {
		t.Fatalf("GetPublicDownloadUrl() error = %v", err)
	}
	if parseSignedURL(t, signedURL).Query().Has("response-content-disposition") {
		t.Fatal("response-content-disposition must be absent when name is empty")
	}
}

func TestDownloadUrlEndpointSelection(t *testing.T) {
	cases := []struct {
		name      string
		cfg       config.OssConfig
		objectKey string
		public    bool
		wantHost  string
	}{
		{"public ignores internal download", config.OssConfig{UseInternalDownload: true}, "files/a.pdf", true, "media-bucket.oss-cn-hangzhou.aliyuncs.com"},
		{"configured keeps internal download", config.OssConfig{UseInternalDownload: true}, "files/a.pdf", false, "media-bucket.oss-cn-hangzhou-internal.aliyuncs.com"},
		{"configured uses public without internal", config.OssConfig{}, "files/a.pdf", false, "media-bucket.oss-cn-hangzhou.aliyuncs.com"},
		{"public uses custom domain for files", config.OssConfig{Domain: "https://cdn.example.com", UseInternalDownload: true}, "files/a.pdf", true, "cdn.example.com"},
		{"public video bypasses custom domain", config.OssConfig{Domain: "https://cdn.example.com", UseInternalDownload: true}, "files/a.mp4", true, "media-bucket.oss-cn-hangzhou.aliyuncs.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := newDownloadTestService(t, tc.cfg)
			get := service.GetDownloadUrl
			if tc.public {
				get = service.GetPublicDownloadUrl
			}
			signedURL, err := get(context.Background(), tc.objectKey, "a.pdf", 0, time.Minute)
			if err != nil {
				t.Fatalf("download url error = %v", err)
			}
			if host := parseSignedURL(t, signedURL).Hostname(); host != tc.wantHost {
				t.Fatalf("hostname = %q, want %q", host, tc.wantHost)
			}
		})
	}
}
