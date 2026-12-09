package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/eomecon/xylem-gateway/internal/fsx"
)

// Credentials is what `xylem login` leaves behind: a device token plus the
// gateway it belongs to. Never a platform key — that concept is gone.
type Credentials struct {
	Token   string    `json:"token"`
	Gateway string    `json:"gateway"`
	Label   string    `json:"label"`
	SavedAt time.Time `json:"saved_at"`
}

// CredentialsPath is ~/.xylem/credentials.json, next to config.json.
func CredentialsPath() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".xylem", "credentials.json")
	}
	return "credentials.json"
}

// LoadCredentials reads the saved device token, if any.
func LoadCredentials() (*Credentials, error) {
	b, err := os.ReadFile(CredentialsPath())
	if err != nil {
		return nil, err
	}
	var c Credentials
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if strings.TrimSpace(c.Token) == "" {
		return nil, os.ErrNotExist
	}
	return &c, nil
}

// SaveCredentials writes the token with owner-only permissions: it is a bearer
// secret for this machine's gateway.
func SaveCredentials(c *Credentials) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(CredentialsPath()), 0o700); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(CredentialsPath(), append(data, '\n'), 0o600)
}

// ResolveToken returns the device token and where it came from. Order:
// XYLEM_TOKEN, XYLEM_API_KEY (kept for scripts already exporting it), then the
// credentials file. A --token flag is handled by the caller and wins over all.
func ResolveToken() (token, from string) {
	for _, env := range []string{"XYLEM_TOKEN", "XYLEM_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v, env
		}
	}
	if c, err := LoadCredentials(); err == nil {
		return c.Token, CredentialsPath()
	}
	return "", ""
}

// deviceStart is the gateway's reply to POST /api/auth/device.
type deviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// RunLogin runs the device flow: ask for a code, open the browser, poll until
// the human approves, then store the token. No key to copy anywhere.
func RunLogin(args []string) int {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	gatewayURL := fs.String("gateway", DefaultGatewayURL(), "gateway base URL")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	gw := strings.TrimRight(*gatewayURL, "/")
	label, _ := os.Hostname()
	if label == "" {
		label = "cli"
	}

	start, err := startDevice(gw, label)
	if err != nil {
		fmt.Fprintf(os.Stderr, "登录失败: %v\n", err)
		fmt.Fprintln(os.Stderr, "请确认网关已启动，地址正确（--gateway 或 XYLEM_GATEWAY_URL）")
		return 1
	}

	fmt.Println("请在浏览器中确认这台设备：")
	fmt.Printf("  %s\n", start.VerificationURI)
	fmt.Printf("  设备码: %s\n", start.UserCode)
	openBrowser(start.VerificationURI)
	fmt.Printf("等待授权…（%d 分钟内有效）\n", start.ExpiresIn/60)

	interval := time.Duration(start.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(interval)
		token, state, err := pollDevice(gw, start.DeviceCode)
		if err != nil {
			fmt.Fprintf(os.Stderr, "登录失败: %v\n", err)
			return 1
		}
		switch state {
		case "pending":
			continue
		case "approved":
			cred := &Credentials{Token: token, Gateway: gw, Label: label, SavedAt: time.Now()}
			if err := SaveCredentials(cred); err != nil {
				fmt.Fprintf(os.Stderr, "token 已签发但保存失败: %v\n", err)
				fmt.Printf("请手动写入 %s 的 token 字段\n", CredentialsPath())
				return 1
			}
			fmt.Printf("✅ 已登录，token 已保存到 %s\n", CredentialsPath())
			return 0
		}
	}
	fmt.Fprintln(os.Stderr, "授权超时，请重新运行 xylem login")
	return 1
}

func startDevice(gw, label string) (*deviceStart, error) {
	body, _ := json.Marshal(map[string]string{"label": label})
	resp, err := http.Post(gw+"/api/auth/device", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var out deviceStart
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// pollDevice returns ("pending", nil) while the human has not approved yet.
func pollDevice(gw, deviceCode string) (token, state string, err error) {
	body, _ := json.Marshal(map[string]string{"device_code": deviceCode})
	resp, err := http.Post(gw+"/api/auth/device/token", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPreconditionRequired:
		return "", "pending", nil
	case http.StatusOK:
		var out struct {
			AccessToken string `json:"access_token"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return "", "", err
		}
		return out.AccessToken, "approved", nil
	case http.StatusGone, http.StatusNotFound:
		return "", "", fmt.Errorf("设备码已过期或被使用，请重新登录")
	default:
		b, _ := io.ReadAll(resp.Body)
		return "", "", fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
}

// openBrowser best-effort opens the approval page. Headless machines simply
// keep the printed URL.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
