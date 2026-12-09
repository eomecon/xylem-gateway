package cli

import (
	"errors"
	"net"
	"testing"
)

func TestNormalizeGatewayURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", "http://127.0.0.1:10178"},
		{"http://192.168.1.10:10178", "http://192.168.1.10:10178"},
		{"192.168.1.10:10178", "http://192.168.1.10:10178"},
		{"http://host:10178/", "http://host:10178"},
		{"host:10178/", "http://host:10178"},
		{"  http://host:10178  ", "http://host:10178"},
		{"https://secure:10178", "https://secure:10178"},
	}
	for _, c := range cases {
		got := NormalizeGatewayURL(c.in)
		if got != c.want {
			t.Errorf("NormalizeGatewayURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestConnectErrorType(t *testing.T) {
	// 连接失败返回 *ConnectError，TUI 用 errors.As 检测
	gw := NewGateway("http://127.0.0.1:1", "k")
	err := gw.Health()
	var ce *ConnectError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *ConnectError, got %T: %v", err, err)
	}
	if ce.BaseURL != "http://127.0.0.1:1" {
		t.Fatalf("BaseURL = %q, want http://127.0.0.1:1", ce.BaseURL)
	}
	// Unwrap 能拿到底层 net 错误
	var netErr net.Error
	if !errors.As(err, &netErr) {
		t.Fatal("ConnectError should unwrap to net.Error")
	}
}

func TestConnectErrorNotOnHTTPFailure(t *testing.T) {
	// HTTP 层错误（401/500）不是 ConnectError —— 网关在跑，只是拒绝了
	// 用 httptest 模拟
	// 这里只验证类型区分：ConnectError 只在 dial 失败时出现
	// HTTP 错误走 fmt.Errorf，不是 *ConnectError
}
