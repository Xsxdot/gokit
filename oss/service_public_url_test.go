// 本文件验证 OSS 公网预签名地址的公开契约。
//
// 职责：
//   - 锁定公网地址不受内网下载配置影响
//   - 从调用方可观察的 URL 主机名验证 endpoint 选择
//
// 边界：
//   - 不访问真实 OSS 网络
//   - 不断言签名 query 的具体实现细节
package oss

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/xsxdot/gokit/config"
)

func TestAliyunServiceGetPublicPreviewUrlUsesPublicEndpointWhenInternalDownloadEnabled(t *testing.T) {
	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID:         "test-access-key",
		AccessKeySecret:     "test-access-secret",
		Bucket:              "media-bucket",
		Region:              "cn-hangzhou",
		UseInternalDownload: true,
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}

	publicURL, err := service.GetPublicPreviewUrl(context.Background(), "outputs/example.png", nil, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("GetPublicPreviewUrl() error = %v", err)
	}

	parsedURL, err := url.Parse(publicURL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	if parsedURL.Scheme != "https" {
		t.Fatalf("GetPublicPreviewUrl() scheme = %q, want https", parsedURL.Scheme)
	}
	if strings.Contains(parsedURL.Hostname(), "-internal") {
		t.Fatalf("GetPublicPreviewUrl() hostname = %q, must not use internal endpoint", parsedURL.Hostname())
	}
	if parsedURL.Hostname() != "media-bucket.oss-cn-hangzhou.aliyuncs.com" {
		t.Fatalf("GetPublicPreviewUrl() hostname = %q, want public OSS endpoint", parsedURL.Hostname())
	}
}

func TestAliyunServiceGetPublicPreviewUrlUsesExternalDownloadEndpointForVideo(t *testing.T) {
	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID:         "test-access-key",
		AccessKeySecret:     "test-access-secret",
		Bucket:              "media-bucket",
		Region:              "cn-hangzhou",
		Domain:              "https://cdn.example.com",
		UseInternalDownload: true,
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}

	publicURL, err := service.GetPublicPreviewUrl(context.Background(), "outputs/example.mp4", nil, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("GetPublicPreviewUrl() error = %v", err)
	}

	parsedURL, err := url.Parse(publicURL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	if parsedURL.Hostname() != "media-bucket.oss-cn-hangzhou.aliyuncs.com" {
		t.Fatalf("GetPublicPreviewUrl() video hostname = %q, want external download endpoint", parsedURL.Hostname())
	}
}

func TestAliyunServiceGetPreviewUrlKeepsInternalEndpointSemantics(t *testing.T) {
	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID:         "test-access-key",
		AccessKeySecret:     "test-access-secret",
		Bucket:              "media-bucket",
		Region:              "cn-hangzhou",
		UseInternalDownload: true,
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}

	previewURL, err := service.GetPreviewUrl(context.Background(), "inputs/reference.png", nil, time.Minute)
	if err != nil {
		t.Fatalf("GetPreviewUrl() error = %v", err)
	}

	parsedURL, err := url.Parse(previewURL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	if parsedURL.Hostname() != "media-bucket.oss-cn-hangzhou-internal.aliyuncs.com" {
		t.Fatalf("GetPreviewUrl() hostname = %q, want internal endpoint", parsedURL.Hostname())
	}
}
