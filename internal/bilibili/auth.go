package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"bili23-mygo/internal/config"
)

// QRCodeScanStatus mirrors Bilibili passport QR poll status codes.
const (
	QRStatusSuccess   = 0
	QRStatusExpired   = 86038
	QRStatusScanned   = 86090
	QRStatusWaiting   = 86101
)

// QRSession holds a generated QR code login session.
type QRSession struct {
	URL       string
	QRCodeKey string
}

// GenerateQR requests a fresh Bilibili QR code login session.
func (c *Client) GenerateQR(ctx context.Context) (*QRSession, error) {
	q := url.Values{}
	q.Set("source", "main-fe-header")
	q.Set("go_url", "https://www.bilibili.com/")
	q.Set("web_location", "333.1007")

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL       string `json:"url"`
			QRCodeKey string `json:"qrcode_key"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "https://passport.bilibili.com/x/passport-login/web/qrcode/generate?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	if resp.Data.URL == "" || resp.Data.QRCodeKey == "" {
		return nil, errors.New("二维码返回为空")
	}
	return &QRSession{URL: resp.Data.URL, QRCodeKey: resp.Data.QRCodeKey}, nil
}

// PollQR polls the QR login status; when confirmed (code=0), extracts cookies directly from
// Set-Cookie headers, cookie jar, and crossDomain data.url, then persists them into config.
func (c *Client) PollQR(ctx context.Context, qrcodeKey string) (status int, msg string, err error) {
	q := url.Values{}
	q.Set("qrcode_key", qrcodeKey)
	pollURL := "https://passport.bilibili.com/x/passport-login/web/qrcode/poll?" + q.Encode()

	httpResp, err := c.DoRequest(ctx, http.MethodGet, pollURL, nil, "", nil)
	if err != nil {
		return -1, "", err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode == http.StatusPreconditionFailed {
		return -1, "", &APIError{Code: -412, Message: "HTTP 412 风控拦截"}
	}
	if httpResp.StatusCode >= 400 {
		return -1, "", fmt.Errorf("HTTP %d: %s", httpResp.StatusCode, pollURL)
	}
	bodyBytes, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return -1, "", err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bodyBytes, &resp); err != nil {
		return -1, "", fmt.Errorf("解析扫码状态响应失败: %w", err)
	}
	if resp.Code != 0 {
		return -1, "", &APIError{Code: resp.Code, Message: resp.Message}
	}
	if resp.Data.Code == QRStatusSuccess {
		cookies := extractQRLoginCookies(httpResp.Cookies(), c.SnapshotJarLoginCookies(), resp.Data.URL)
		if cookies["SESSDATA"] == "" {
			return QRStatusSuccess, "", errors.New("扫码成功但未能获取 SESSDATA Cookie")
		}
		_ = c.cfg.Update(func(cfg *config.Config) {
			cfg.Auth.IsLogin = true
			cfg.Auth.SESSDATA = sanitizeSESSDATA(cookies["SESSDATA"])
			cfg.Auth.BiliJCT = cookies["bili_jct"]
			cfg.Auth.DedeUserID = cookies["DedeUserID"]
			cfg.Auth.DedeUserIDCkMd5 = cookies["DedeUserID__ckMd5"]
		})
		c.SyncCookiesFromConfig()
	}
	return resp.Data.Code, resp.Data.Message, nil
}

// extractQRLoginCookies merges login cookies from direct Set-Cookie headers, jar snapshot, and data.url query.
func extractQRLoginCookies(respCookies []*http.Cookie, jarCookies map[string]string, dataURL string) map[string]string {
	out := map[string]string{}
	keys := []string{"SESSDATA", "bili_jct", "DedeUserID", "DedeUserID__ckMd5"}
	want := func(name string) bool {
		for _, k := range keys {
			if k == name {
				return true
			}
		}
		return false
	}

	// 1. Direct Set-Cookie headers from the poll response (most reliable, immune to jar races).
	for _, ck := range respCookies {
		if want(ck.Name) && ck.Value != "" {
			out[ck.Name] = ck.Value
		}
	}
	// 2. Fallback to cookie jar snapshot.
	for _, k := range keys {
		if out[k] == "" && jarCookies[k] != "" {
			out[k] = jarCookies[k]
		}
	}
	// 3. Fallback to data.url raw query parameters (preserving %2C in SESSDATA).
	if dataURL != "" {
		if u, err := url.Parse(dataURL); err == nil {
			for _, pair := range strings.Split(u.RawQuery, "&") {
				k, v, ok := strings.Cut(pair, "=")
				if !ok || !want(k) || out[k] != "" || v == "" {
					continue
				}
				if k == "SESSDATA" {
					out[k] = sanitizeSESSDATA(v)
				} else if unesc, uerr := url.QueryUnescape(v); uerr == nil {
					out[k] = unesc
				} else {
					out[k] = v
				}
			}
		}
	}
	if out["SESSDATA"] != "" {
		out["SESSDATA"] = sanitizeSESSDATA(out["SESSDATA"])
	}
	return out
}

// ParseCookieInput parses either a Cookie header string or JSON object into key-value pairs.
func ParseCookieInput(raw string) (map[string]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("Cookie 内容为空")
	}
	if strings.HasPrefix(strings.ToLower(s), "cookie:") {
		s = strings.TrimSpace(s[len("cookie:"):])
	}

	out := map[string]string{}
	if strings.HasPrefix(s, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(s), &obj); err == nil {
			for k, v := range obj {
				if sv, ok := v.(string); ok {
					out[strings.TrimSpace(k)] = strings.TrimSpace(sv)
				}
			}
		}
	}
	if len(out) == 0 {
		s = strings.ReplaceAll(s, "\r\n", ";")
		s = strings.ReplaceAll(s, "\n", ";")
		for _, part := range strings.Split(s, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.Trim(strings.TrimSpace(v), `"`)
			if k == "" || strings.ContainsAny(k, " \t\r\n") {
				continue
			}
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil, errors.New("无法解析 Cookie 格式，请粘贴浏览器 Cookie 字符串或 JSON")
	}
	if out["SESSDATA"] == "" {
		return nil, errors.New("Cookie 中缺少必需的 SESSDATA 字段")
	}
	return out, nil
}

// LoginWithCookies validates raw cookie text against /x/web-interface/nav and persists on success (rolling back on failure).
func (c *Client) LoginWithCookies(ctx context.Context, raw string) (*UserProfile, error) {
	parsed, err := ParseCookieInput(raw)
	if err != nil {
		return nil, err
	}
	prev := c.cfg.Snapshot().Auth

	_ = c.cfg.Update(func(cfg *config.Config) {
		cfg.Auth.IsLogin = true
		cfg.Auth.SESSDATA = sanitizeSESSDATA(parsed["SESSDATA"])
		cfg.Auth.BiliJCT = parsed["bili_jct"]
		cfg.Auth.DedeUserID = parsed["DedeUserID"]
		cfg.Auth.DedeUserIDCkMd5 = parsed["DedeUserID__ckMd5"]
	})
	c.SyncCookiesFromConfig()

	prof, err := c.FetchUserProfile(ctx)
	if err != nil || prof == nil {
		_ = c.cfg.Update(func(cfg *config.Config) {
			cfg.Auth = prev
		})
		c.SyncCookiesFromConfig()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("Cookie 无效或已过期，请重新获取")
	}
	return prof, nil
}

// FetchUserProfile calls /x/web-interface/nav, refreshes WBI keys, and returns the logged-in profile (or nil if guest).
func (c *Client) FetchUserProfile(ctx context.Context) (*UserProfile, error) {
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			IsLogin bool   `json:"isLogin"`
			Mid     int64  `json:"mid"`
			Uname   string `json:"uname"`
			Face    string `json:"face"`
			WBIImg  struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
			LevelInfo struct {
				CurrentLevel int `json:"current_level"`
			} `json:"level_info"`
			VIPStatus int `json:"vipStatus"`
			VIPType   int `json:"vipType"`
			VIPLabel  struct {
				Text string `json:"text"`
			} `json:"vip_label"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, NavAPIURL, &resp); err != nil {
		return nil, err
	}
	c.SetWBIKeys(resp.Data.WBIImg.ImgURL, resp.Data.WBIImg.SubURL)

	if !resp.Data.IsLogin {
		return nil, nil
	}
	label := resp.Data.VIPLabel.Text
	if label == "" && resp.Data.VIPStatus == 1 {
		if resp.Data.VIPType >= 2 {
			label = "年度大会员"
		} else {
			label = "大会员"
		}
	}
	return &UserProfile{
		UID:       resp.Data.Mid,
		Nickname:  resp.Data.Uname,
		AvatarURL: resp.Data.Face,
		VIPStatus: resp.Data.VIPStatus,
		VIPType:   resp.Data.VIPType,
		VIPLabel:  label,
		Level:     resp.Data.LevelInfo.CurrentLevel,
	}, nil
}

// Logout signs out on Bilibili and clears local login credentials.
func (c *Client) Logout(ctx context.Context) error {
	csrf := c.cfg.Snapshot().Auth.BiliJCT
	if csrf != "" {
		q := url.Values{}
		q.Set("biliCSRF", csrf)
		var ignore map[string]any
		_ = c.PostFormJSON(ctx, "https://passport.bilibili.com/login/exit/v2?"+q.Encode(), nil, &ignore)
	}
	err := c.cfg.Update(func(cfg *config.Config) {
		cfg.Auth.IsLogin = false
		cfg.Auth.SESSDATA = ""
		cfg.Auth.BiliJCT = ""
		cfg.Auth.DedeUserID = ""
		cfg.Auth.DedeUserIDCkMd5 = ""
	})
	c.SyncCookiesFromConfig()
	return err
}

// IsLoggedIn reports whether login credentials are active.
func (c *Client) IsLoggedIn() bool {
	auth := c.cfg.Snapshot().Auth
	return auth.IsLogin && auth.SESSDATA != ""
}

// EnsureLoggedIn returns an error if the user is not logged in.
func (c *Client) EnsureLoggedIn() error {
	if !c.IsLoggedIn() {
		return fmt.Errorf("此内容需要登录 B 站账号后才能解析")
	}
	return nil
}
