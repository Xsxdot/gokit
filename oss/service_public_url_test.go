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
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"
	"github.com/sirupsen/logrus"
	"github.com/xsxdot/gokit/config"
	"github.com/xsxdot/gokit/logger"
)

type publicPresignLogHook struct {
	mu      sync.Mutex
	entries []string
}

// Levels 返回测试需要捕获的全部日志级别。
func (h *publicPresignLogHook) Levels() []logrus.Level {
	return logrus.AllLevels
}

// Fire 保存日志消息和结构化字段，供敏感信息断言使用。
func (h *publicPresignLogHook) Fire(entry *logrus.Entry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, fmt.Sprintf("%s %v", entry.Message, entry.Data))
	return nil
}

func (h *publicPresignLogHook) joinedEntries() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.entries, "\n")
}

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

func TestAliyunServiceOriginDataClientBypassesCustomDomain(t *testing.T) {
	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID: "test-access-key", AccessKeySecret: "test-access-secret",
		Bucket: "media-bucket", Region: "cn-hangzhou", Domain: "https://cdn.example.com",
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}
	if got := service.originDataClient(); got != service.downloadClient || got == service.client {
		t.Fatal("originDataClient() must use the public OSS origin instead of the custom-domain client")
	}

	service.config.UseInternalDownload = true
	if got := service.originDataClient(); got != service.internalClient {
		t.Fatal("originDataClient() must use the internal OSS origin when internal download is enabled")
	}
}

func TestAliyunServiceGetPublicPreviewUrlRedactsPresignFailure(t *testing.T) {
	hook := &publicPresignLogHook{}
	logger.GetLogger().AddHook(hook)
	const sensitiveCause = "credential failure token=plain-token apiKey=plain-api-key"

	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID:     "test-access-key",
		AccessKeySecret: "test-access-secret",
		Bucket:          "media-bucket",
		Region:          "cn-hangzhou",
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}
	failingClient := oss.NewClient(oss.LoadDefaultConfig().
		WithRegion("cn-hangzhou").
		WithCredentialsProvider(credentials.CredentialsProviderFunc(func(context.Context) (credentials.Credentials, error) {
			return credentials.Credentials{}, errors.New(sensitiveCause)
		})))

	_, err = service.getPreviewURL(context.Background(), "outputs/example.png", nil, time.Hour, failingClient, "public")
	if err == nil {
		t.Fatal("getPreviewURL() error = nil, want presign failure")
	}
	if strings.Contains(err.Error(), "plain-token") || strings.Contains(err.Error(), "plain-api-key") {
		t.Fatalf("returned error leaked credentials: %v", err)
	}
	logs := hook.joinedEntries()
	if strings.Contains(logs, "plain-token") || strings.Contains(logs, "plain-api-key") {
		t.Fatalf("logs leaked credentials:\n%s", logs)
	}
}

func TestAliyunServicePublicPresignIsQuietAtInfoLevel(t *testing.T) {
	log := logger.GetLogger().Logger
	oldLevel, oldHooks := log.GetLevel(), log.ReplaceHooks(make(logrus.LevelHooks))
	hook := &publicPresignLogHook{}
	log.AddHook(hook)
	log.SetLevel(logrus.InfoLevel)
	t.Cleanup(func() { log.SetLevel(oldLevel); log.ReplaceHooks(oldHooks) })

	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID:     "test-access-key",
		AccessKeySecret: "test-access-secret",
		Bucket:          "media-bucket",
		Region:          "cn-hangzhou",
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}
	if _, err := service.GetPublicPreviewUrl(context.Background(), "outputs/example.png", nil, time.Hour); err != nil {
		t.Fatalf("GetPublicPreviewUrl() error = %v", err)
	}
	if logs := hook.joinedEntries(); logs != "" {
		t.Fatalf("successful presign must not log at info level:\n%s", logs)
	}

	failingClient := oss.NewClient(oss.LoadDefaultConfig().
		WithRegion("cn-hangzhou").
		WithCredentialsProvider(credentials.CredentialsProviderFunc(func(context.Context) (credentials.Credentials, error) {
			return credentials.Credentials{}, errors.New("credential failure")
		})))
	if _, err := service.getPreviewURL(context.Background(), "outputs/example.png", nil, time.Hour, failingClient, "public"); err == nil {
		t.Fatal("getPreviewURL() error = nil, want presign failure")
	}
	if logs := hook.joinedEntries(); !strings.Contains(logs, "reason=presign_failed") {
		t.Fatalf("failed presign must still be logged, got:\n%s", logs)
	}
}
