package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// deviceRequest is the body of POST /api/auth/device.
type deviceRequest struct {
	Label string `json:"label"`
}

// deviceResponse tells the client what to show the human.
type deviceResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// StartDevice opens a device flow. No auth: the whole point is that a client
// without a token can ask for one.
func StartDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	code, userCode, expiresIn, interval, err := core.DefaultAuth().StartDevice(req.Label)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, deviceResponse{
		DeviceCode:      code,
		UserCode:        userCode,
		VerificationURI: verificationURI(r, userCode),
		ExpiresIn:       expiresIn,
		Interval:        interval,
	})
}

// verificationURI is the page the human opens. It is absolute so a terminal can
// print it as a clickable link.
func verificationURI(r *http.Request, userCode string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/api/auth/device/verify?code=%s", scheme, r.Host, userCode)
}

// VerifyPage renders the approval page. Local-trust: whoever can reach this
// page is the operator, so there is no password — only a confirm button.
func VerifyPage(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	data := struct{ Code string }{Code: code}
	if err := verifyTmpl.Execute(w, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

var verifyTmpl = template.Must(template.New("verify").Parse(`<!doctype html>
<html lang="zh"><head><meta charset="utf-8"><title>XYLEM 设备登录</title>
<style>
 body{font:15px/1.6 system-ui,sans-serif;max-width:34rem;margin:12vh auto;padding:0 1.2rem;color:#1a1a1a}
 .code{font:700 26px/1 ui-monospace,monospace;letter-spacing:.12em;background:#f4f4f5;padding:.7rem 1rem;border-radius:8px;display:inline-block}
 button{font:600 15px system-ui;padding:.6rem 1.6rem;border:0;border-radius:8px;background:#111;color:#fff;cursor:pointer}
 button:hover{background:#333}
 .muted{color:#666;font-size:13px}
 #msg{margin-top:1rem;font-size:14px}
</style></head><body>
<h2>授权一台新设备</h2>
<p class="muted">设备正在请求访问本网关。确认这是你本人发起的操作。</p>
<p>设备码：<span class="code">{{.Code}}</span></p>
<p><button id="ok">允许这台设备</button></p>
<div id="msg"></div>
<script>
document.getElementById('ok').onclick = async () => {
  const msg = document.getElementById('msg');
  msg.textContent = '正在授权…';
  const res = await fetch('/api/auth/device/verify', {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({user_code: '{{.Code}}'})
  });
  if (res.ok) { msg.textContent = '✅ 已授权，可以关闭此页面回到终端。'; }
  else { const t = await res.text(); msg.textContent = '❌ 授权失败：' + t; }
};
</script>
</body></html>`))

// ApproveDevice is the POST the approval page calls.
func ApproveDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserCode string `json:"user_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := core.DefaultAuth().Approve(req.UserCode); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, core.ErrDeviceExpired) {
			status = http.StatusGone
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// PollDevice is what the CLI polls while the human approves.
func PollDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"device_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	token, state, err := core.DefaultAuth().Poll(req.DeviceCode)
	switch {
	case errors.Is(err, core.ErrDeviceExpired):
		writeJSON(w, http.StatusGone, map[string]string{"error": "expired"})
		return
	case errors.Is(err, core.ErrDeviceNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown device code"})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if state == "pending" {
		writeJSON(w, http.StatusPreconditionRequired, map[string]string{"status": "pending"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": token,
		"token_type":   "bearer",
		"expires_in":   int((90 * 24 * 3600)),
	})
}

// ListAuthTokens shows issued devices in the console.
func ListAuthTokens(w http.ResponseWriter, r *http.Request) {
	if !core.Authorize(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, core.DefaultAuth().List())
}

// RevokeAuthToken kills one device token.
func RevokeAuthToken(w http.ResponseWriter, r *http.Request, id string) {
	if !core.Authorize(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !core.DefaultAuth().Revoke(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
