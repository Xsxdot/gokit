// 本文件验证 OSS 上传回调验签的安全契约。
//
// 职责：
//   - 锁定公钥地址只接受阿里云官方域名，伪造地址不发起任何网络请求
//   - 验证合法签名通过、篡改内容失败，以及公钥按地址缓存
//
// 边界：
//   - 不访问真实网络：官方公钥地址由注入的 RoundTripper 应答
package oss

import (
	"bytes"
	"context"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/xsxdot/gokit/config"
)

const (
	trustedTestPubKeyURL = "https://gosspublic.alicdn.com/callback_pub_key_v1.pem"
	testCallbackPath     = "/api/file/callback?id=42"
	testCallbackBody     = `{"mimeType":"image/png","size":1024,"key":"products/a.png","hash":"abc"}`
)

// pubKeyRoundTripper 以固定状态码和内容应答公钥下载，并统计请求次数。
type pubKeyRoundTripper struct {
	status int
	body   []byte
	calls  atomic.Int32
}

func (t *pubKeyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls.Add(1)
	return &http.Response{
		StatusCode: t.status,
		Body:       io.NopCloser(bytes.NewReader(t.body)),
		Header:     make(http.Header),
		Request:    req,
	}, nil
}

func newCallbackTestService(t *testing.T, transport http.RoundTripper) *AliyunService {
	t.Helper()
	service, err := NewAliyunService(&config.OssConfig{
		AccessKeyID:     "test-access-key",
		AccessKeySecret: "test-access-secret",
		Bucket:          "media-bucket",
		Region:          "cn-hangzhou",
	})
	if err != nil {
		t.Fatalf("NewAliyunService() error = %v", err)
	}
	if transport != nil {
		service.pubKeyClient.Transport = transport
	}
	return service
}

func newTestKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey() error = %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("x509.MarshalPKIXPublicKey() error = %v", err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// signCallback 按阿里云回调规则对 path?query + "\n" + body 的 MD5 签名。
func signCallback(t *testing.T, key *rsa.PrivateKey, pathWithQuery, body string) string {
	t.Helper()
	sum := md5.Sum([]byte(pathWithQuery + "\n" + body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.MD5, sum[:])
	if err != nil {
		t.Fatalf("rsa.SignPKCS1v15() error = %v", err)
	}
	return base64.StdEncoding.EncodeToString(sig)
}

// runCallback 把回调请求送入 fiber 路由，返回 ValidCallback 的结果。
func runCallback(t *testing.T, service *AliyunService, pubKeyURL, authorization, body string) bool {
	t.Helper()
	app := fiber.New()
	app.Post("/api/file/callback", func(c *fiber.Ctx) error {
		return c.SendString(strconv.FormatBool(service.ValidCallback(context.Background(), c)))
	})

	req := httptest.NewRequest(http.MethodPost, testCallbackPath, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-oss-pub-key-url", base64.StdEncoding.EncodeToString([]byte(pubKeyURL)))
	req.Header.Set("authorization", authorization)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return string(out) == "true"
}

func TestIsTrustedPubKeyURL(t *testing.T) {
	cases := map[string]bool{
		"https://gosspublic.alicdn.com/callback_pub_key_v1.pem":   true,
		"http://gosspublic.alicdn.com/callback_pub_key_v1.pem":    true,
		"https://gosspublic.alicdn.com.evil.com/key.pem":          false,
		"https://gosspublic.alicdn.com@evil.com/key.pem":          false,
		"https://evil.com/?u=https://gosspublic.alicdn.com/k.pem": false,
		"https://GOSSPUBLIC.alicdn.com/k.pem":                     false,
		"file:///etc/passwd":                                      false,
		"http://169.254.169.254/latest/meta-data/":                false,
		"": false,
	}
	for rawURL, want := range cases {
		if got := isTrustedPubKeyURL(rawURL); got != want {
			t.Errorf("isTrustedPubKeyURL(%q) = %v, want %v", rawURL, got, want)
		}
	}
}

func TestValidCallbackRejectsForgedPubKeyURLWithoutFetching(t *testing.T) {
	attackerKey, attackerPEM := newTestKey(t)
	var attackerHits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits.Add(1)
		_, _ = w.Write(attackerPEM)
	}))
	defer attacker.Close()

	// 不注入 transport：若来源校验失效，请求会真实打到攻击者服务器并被计数。
	service := newCallbackTestService(t, nil)
	authorization := signCallback(t, attackerKey, testCallbackPath, testCallbackBody)

	if runCallback(t, service, attacker.URL+"/key.pem", authorization, testCallbackBody) {
		t.Fatal("ValidCallback() = true for callback signed with attacker key at attacker URL")
	}
	if hits := attackerHits.Load(); hits != 0 {
		t.Fatalf("attacker pub key server received %d requests, want 0 (SSRF)", hits)
	}
}

func TestValidCallbackAcceptsOfficialKeyAndCachesIt(t *testing.T) {
	key, keyPEM := newTestKey(t)
	transport := &pubKeyRoundTripper{status: http.StatusOK, body: keyPEM}
	service := newCallbackTestService(t, transport)
	authorization := signCallback(t, key, testCallbackPath, testCallbackBody)

	for i := 0; i < 2; i++ {
		if !runCallback(t, service, trustedTestPubKeyURL, authorization, testCallbackBody) {
			t.Fatalf("ValidCallback() call %d = false, want true", i+1)
		}
	}
	if calls := transport.calls.Load(); calls != 1 {
		t.Fatalf("public key fetched %d times, want 1 (cached)", calls)
	}
}

func TestValidCallbackRejectsTamperedBody(t *testing.T) {
	key, keyPEM := newTestKey(t)
	service := newCallbackTestService(t, &pubKeyRoundTripper{status: http.StatusOK, body: keyPEM})
	authorization := signCallback(t, key, testCallbackPath, testCallbackBody)

	tampered := `{"mimeType":"image/png","size":1,"key":"other/b.png","hash":"abc"}`
	if runCallback(t, service, trustedTestPubKeyURL, authorization, tampered) {
		t.Fatal("ValidCallback() = true for tampered callback body")
	}
}

func TestValidCallbackDoesNotCacheFailedFetch(t *testing.T) {
	key, keyPEM := newTestKey(t)
	transport := &pubKeyRoundTripper{status: http.StatusNotFound, body: keyPEM}
	service := newCallbackTestService(t, transport)
	authorization := signCallback(t, key, testCallbackPath, testCallbackBody)

	if runCallback(t, service, trustedTestPubKeyURL, authorization, testCallbackBody) {
		t.Fatal("ValidCallback() = true when public key download returned 404")
	}
	transport.status = http.StatusOK
	if !runCallback(t, service, trustedTestPubKeyURL, authorization, testCallbackBody) {
		t.Fatal("ValidCallback() = false after public key became available; failed fetch must not be cached")
	}
}
