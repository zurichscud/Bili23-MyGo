package bilibili

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"bili23-mygo/internal/config"
)

const (
	NavAPIURL = "https://api.bilibili.com/x/web-interface/nav"
	Referer   = "https://www.bilibili.com/"
)

// APIError represents a non-zero Bilibili JSON API response code.
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	switch e.Code {
	case -412, 412:
		return fmt.Sprintf("请求被风控拦截 (%d): %s", e.Code, e.Message)
	case 87008:
		return fmt.Sprintf("付费内容需要购买后观看 (%d): %s", e.Code, e.Message)
	default:
		if e.Message != "" {
			return fmt.Sprintf("B站接口错误 (%d): %s", e.Code, e.Message)
		}
		return fmt.Sprintf("B站接口错误 (%d)", e.Code)
	}
}

// IsRetryableAPICode matches Bili23-Downloader's ParseWorker.RETRYABLE_API_CODES.
func IsRetryableAPICode(code int) bool {
	switch code {
	case -352, -412, -500, -504, -509:
		return true
	default:
		return false
	}
}

// HostHealth tracks consecutive transport failures per CDN host with a 180s cooldown.
type HostHealth struct {
	mu       sync.Mutex
	failures map[string]int
	cooldown map[string]time.Time
}

const (
	hostFailureThreshold = 2
	hostCooldownDuration = 180 * time.Second
)

func NewHostHealth() *HostHealth {
	return &HostHealth{
		failures: map[string]int{},
		cooldown: map[string]time.Time{},
	}
}

func (h *HostHealth) ReportFailure(host string) {
	if host == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failures[host]++
	if h.failures[host] >= hostFailureThreshold {
		h.cooldown[host] = time.Now().Add(hostCooldownDuration)
		h.failures[host] = 0
	}
}

func (h *HostHealth) ReportSuccess(host string) {
	if host == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.failures, host)
	delete(h.cooldown, host)
}

func (h *HostHealth) IsCooling(host string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	until, ok := h.cooldown[host]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(h.cooldown, host)
		return false
	}
	return true
}

var cdnBlacklist = []string{
	"mcdn",
	"pcdn",
	"szbdyd.com",
	"mountaintoys.cn",
	"upos-sz-mirror14b.bilivideo.com",
	"nexusedgeio.com",
	"ahdohpiechei.com",
}

func isBlacklistedHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Host)
	for _, bad := range cdnBlacklist {
		if strings.Contains(host, bad) {
			return true
		}
	}
	return false
}

func isMallCourseURL(rawURL string) bool {
	return strings.Contains(rawURL, "/mallxcodeboss/") || strings.Contains(rawURL, "gen=playurlv2_itemsvideo")
}

// Client manages authenticated Bilibili HTTP requests, WBI keys, proxies, and CDN probing.
type Client struct {
	cfg *config.Config

	mu          sync.RWMutex
	httpClient  *http.Client
	probeClient *http.Client
	jar         *cookiejar.Jar

	wbiMu           sync.Mutex
	imgKey          string
	subKey          string
	lastWBIAttempt  time.Time
	hostHealth      *HostHealth
	unameCacheMu    sync.RWMutex
	unameCache      map[int64]string
}

// NewClient initializes a Bilibili HTTP client from cfg.
func NewClient(cfg *config.Config) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{
		cfg:        cfg,
		jar:        jar,
		hostHealth: NewHostHealth(),
		unameCache: map[int64]string{},
	}
	c.RebuildHTTPClients()
	c.SyncCookiesFromConfig()
	return c
}

// Config returns the underlying config pointer.
func (c *Client) Config() *config.Config {
	return c.cfg
}

// HostHealth returns the shared CDN host health tracker.
func (c *Client) HostHealth() *HostHealth {
	return c.hostHealth
}

// NewDownloadHTTPClient creates a dedicated HTTP client for chunked downloads with concurrency and proxy applied.
func (c *Client) NewDownloadHTTPClient(maxConns int) *http.Client {
	if maxConns < 1 {
		maxConns = 4
	}
	c.mu.RLock()
	jar := c.jar
	c.mu.RUnlock()
	return &http.Client{
		Transport: c.makeTransport(maxConns, 15*time.Second),
		Jar:       jar,
	}
}

// RebuildHTTPClients rebuilds the API and probe HTTP clients after proxy settings change.
func (c *Client) RebuildHTTPClients() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.httpClient = &http.Client{
		Transport: c.makeTransport(48, 15*time.Second),
		Jar:       c.jar,
		Timeout:   25 * time.Second,
	}
	c.probeClient = &http.Client{
		Transport: c.makeTransport(64, 5*time.Second),
		Timeout:   6 * time.Second,
	}
}

func (c *Client) makeTransport(maxConns int, dialTimeout time.Duration) *http.Transport {
	snap := c.cfg.Snapshot()
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          maxConns,
		MaxIdleConnsPerHost:   maxConns,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	switch snap.ProxyMode {
	case config.ProxyDisabled:
		tr.Proxy = nil
	case config.ProxyManual:
		if proxyURL := buildManualProxyURL(snap); proxyURL != nil {
			tr.Proxy = http.ProxyURL(proxyURL)
		}
	default: // system
		tr.Proxy = netproxy.Proxy
	}
	return tr
}

func buildManualProxyURL(snap config.Config) *url.URL {
	server := strings.TrimSpace(snap.ProxyServer)
	if server == "" {
		return nil
	}
	scheme := "http"
	if strings.Contains(server, "://") {
		if u, err := url.Parse(server); err == nil {
			if snap.ProxyUsername != "" {
				u.User = url.UserPassword(snap.ProxyUsername, snap.ProxyPassword)
			}
			return u
		}
	}
	host := server
	if snap.ProxyPort > 0 && !strings.Contains(server, ":") {
		host = fmt.Sprintf("%s:%d", server, snap.ProxyPort)
	}
	u := &url.URL{Scheme: scheme, Host: host}
	if snap.ProxyUsername != "" {
		u.User = url.UserPassword(snap.ProxyUsername, snap.ProxyPassword)
	}
	return u
}

// SyncCookiesFromConfig pushes all auth and fingerprint cookies into the client cookie jar.
func (c *Client) SyncCookiesFromConfig() {
	snap := c.cfg.Snapshot()
	auth := snap.Auth
	cookies := []*http.Cookie{
		{Name: "CURRENT_FNVAL", Value: "4048", Domain: ".bilibili.com", Path: "/"},
		{Name: "CURRENT_QUALITY", Value: "0", Domain: ".bilibili.com", Path: "/"},
	}
	add := func(name, val string) {
		if val != "" {
			cookies = append(cookies, &http.Cookie{Name: name, Value: val, Domain: ".bilibili.com", Path: "/"})
		}
	}
	add("_uuid", auth.UUID)
	add("b_lsid", auth.BLsid)
	if auth.BNut > 0 {
		add("b_nut", strconv.FormatInt(auth.BNut, 10))
	}
	add("bili_ticket", auth.BiliTicket)
	if auth.BiliTicketExpires > 0 {
		add("bili_ticket_expires", strconv.FormatInt(auth.BiliTicketExpires, 10))
	}
	add("buvid_fp", auth.BuvidFP)
	add("buvid3", auth.Buvid3)
	add("buvid4", auth.Buvid4)

	if auth.IsLogin {
		add("SESSDATA", sanitizeSESSDATA(auth.SESSDATA))
		add("bili_jct", auth.BiliJCT)
		add("DedeUserID", auth.DedeUserID)
		add("DedeUserID__ckMd5", auth.DedeUserIDCkMd5)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// Build a fresh jar and clone the http.Client struct so in-flight requests never race on hc.Jar.
	jar, _ := cookiejar.New(nil)
	for _, base := range []string{"https://www.bilibili.com/", "https://api.bilibili.com/", "https://passport.bilibili.com/", "https://mall.bilibili.com/"} {
		u, _ := url.Parse(base)
		jar.SetCookies(u, cookies)
	}
	c.jar = jar
	if c.httpClient != nil {
		cp := *c.httpClient
		cp.Jar = jar
		c.httpClient = &cp
	}
}

// sanitizeSESSDATA ensures commas in SESSDATA stay percent-encoded (%2C) so Go's net/http
// does not wrap the cookie value in double quotes (which Bilibili's /nav endpoint rejects).
func sanitizeSESSDATA(v string) string {
	v = strings.Trim(strings.TrimSpace(v), `"`)
	return strings.ReplaceAll(v, ",", "%2C")
}

// SnapshotJarLoginCookies reads login cookies captured from Set-Cookie headers.
func (c *Client) SnapshotJarLoginCookies() map[string]string {
	c.mu.RLock()
	jar := c.jar
	c.mu.RUnlock()
	out := map[string]string{}
	for _, base := range []string{"https://www.bilibili.com/", "https://api.bilibili.com/", "https://passport.bilibili.com/"} {
		u, _ := url.Parse(base)
		for _, ck := range jar.Cookies(u) {
			switch ck.Name {
			case "SESSDATA", "bili_jct", "DedeUserID", "DedeUserID__ckMd5":
				if ck.Value != "" {
					out[ck.Name] = ck.Value
				}
			}
		}
	}
	return out
}

func (c *Client) userAgent() string {
	snap := c.cfg.Snapshot()
	if snap.UserAgent != "" {
		return snap.UserAgent
	}
	return config.DefaultUA
}

// SetWBIKeys stores the in-memory WBI img_key and sub_key.
func (c *Client) SetWBIKeys(imgURL, subURL string) bool {
	ik := ExtractKeyStem(imgURL)
	sk := ExtractKeyStem(subURL)
	if len(ik)+len(sk) < wbiKeyMinLength {
		return false
	}
	c.wbiMu.Lock()
	c.imgKey = ik
	c.subKey = sk
	c.wbiMu.Unlock()
	return true
}

// EnsureWBIKeys returns valid WBI keys, lazily fetching /x/web-interface/nav if absent.
func (c *Client) EnsureWBIKeys(ctx context.Context) (string, string, error) {
	c.wbiMu.Lock()
	defer c.wbiMu.Unlock()
	if len(c.imgKey)+len(c.subKey) >= wbiKeyMinLength {
		return c.imgKey, c.subKey, nil
	}
	if !c.lastWBIAttempt.IsZero() && time.Since(c.lastWBIAttempt) < 10*time.Second {
		return "", "", errors.New("WBI 签名密钥暂不可用，请稍后重试")
	}
	c.lastWBIAttempt = time.Now()
	var resp struct {
		Code int `json:"code"`
		Data struct {
			WBIImg struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, NavAPIURL, &resp); err != nil {
		return "", "", err
	}
	ik := ExtractKeyStem(resp.Data.WBIImg.ImgURL)
	sk := ExtractKeyStem(resp.Data.WBIImg.SubURL)
	if len(ik)+len(sk) < wbiKeyMinLength {
		return "", "", errors.New("无法从 B 站导航接口获取 WBI 密钥（可能触发风控）")
	}
	c.imgKey, c.subKey = ik, sk
	return ik, sk, nil
}

// SignWBIURL appends WBI-signed query parameters onto baseURL.
func (c *Client) SignWBIURL(ctx context.Context, baseURL string, params map[string]string) (string, error) {
	ik, sk, err := c.EnsureWBIKeys(ctx)
	if err != nil {
		return "", err
	}
	q, err := EncodeWBI(params, ik, sk, time.Now())
	if err != nil {
		return "", err
	}
	return baseURL + "?" + q, nil
}

// InitCookies initializes buvid3/buvid4, local fingerprints, bili_ticket, and ExClimbWuzhi activation.
func (c *Client) InitCookies(ctx context.Context) {
	now := time.Now()
	snap := c.cfg.Snapshot()

	if now.Unix() >= snap.Auth.BuvidExpires || snap.Auth.Buvid3 == "" {
		var spi struct {
			Code int `json:"code"`
			Data struct {
				B3 string `json:"b_3"`
				B4 string `json:"b_4"`
			} `json:"data"`
		}
		if err := c.GetJSON(ctx, "https://api.bilibili.com/x/frontend/finger/spi", &spi); err == nil && spi.Code == 0 && spi.Data.B3 != "" {
			ua := c.userAgent()
			_ = c.cfg.Update(func(cfg *config.Config) {
				cfg.Auth.Buvid3 = spi.Data.B3
				cfg.Auth.Buvid4 = spi.Data.B4
				cfg.Auth.UUID = GenerateUUID(now)
				cfg.Auth.BLsid = GenerateBLsid(now)
				cfg.Auth.BNut = now.Unix()
				cfg.Auth.BuvidFP = GenerateBuvidFP(ua)
				cfg.Auth.BuvidExpires = NextLocalMidnight(now)
			})
			c.SyncCookiesFromConfig()
		}
	}

	snap = c.cfg.Snapshot()
	if now.Unix() >= snap.Auth.BiliTicketExpires || snap.Auth.BiliTicket == "" {
		ts := now.Unix()
		q := url.Values{}
		q.Set("key_id", "ec02")
		q.Set("hexsign", BiliTicketHexSign(ts))
		q.Set("context[ts]", strconv.FormatInt(ts, 10))
		q.Set("csrf", snap.Auth.BiliJCT)
		var ticketResp struct {
			Code int `json:"code"`
			Data struct {
				Ticket string `json:"ticket"`
			} `json:"data"`
		}
		if err := c.PostFormJSON(ctx, "https://api.bilibili.com/bapis/bilibili.api.ticket.v1.Ticket/GenWebTicket?"+q.Encode(), nil, &ticketResp); err == nil && ticketResp.Code == 0 && ticketResp.Data.Ticket != "" {
			_ = c.cfg.Update(func(cfg *config.Config) {
				cfg.Auth.BiliTicket = ticketResp.Data.Ticket
				cfg.Auth.BiliTicketExpires = ts + 3*24*3600
			})
			c.SyncCookiesFromConfig()
		}
	}

	// Best-effort ExClimbWuzhi activation
	snap = c.cfg.Snapshot()
	if body, err := BuildExClimbWuzhiBody(c.userAgent(), snap.Auth.UUID, now); err == nil {
		var ignore map[string]any
		_ = c.PostRawJSON(ctx, "https://api.bilibili.com/x/internal/gaia-gateway/ExClimbWuzhi", body, &ignore)
	}
}

// DoRequest executes an HTTP request with Bilibili headers and retry on transient transport errors.
func (c *Client) DoRequest(ctx context.Context, method, rawURL string, body []byte, contentType string, extraHeaders map[string]string) (*http.Response, error) {
	c.mu.RLock()
	hc := c.httpClient
	c.mu.RUnlock()

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		var rdr io.Reader
		if len(body) > 0 {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Referer", Referer)
		req.Header.Set("User-Agent", c.userAgent())
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}

		resp, err := hc.Do(req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 300 * time.Millisecond):
		}
	}
	return nil, lastErr
}

// GetBytes performs a GET request and returns the response body bytes.
func (c *Client) GetBytes(ctx context.Context, rawURL string) ([]byte, error) {
	resp, err := c.DoRequest(ctx, http.MethodGet, rawURL, nil, "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		return nil, &APIError{Code: -412, Message: "HTTP 412 风控拦截"}
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
	}
	return io.ReadAll(resp.Body)
}

// GetJSON performs a GET request and decodes JSON into out.
func (c *Client) GetJSON(ctx context.Context, rawURL string, out any) error {
	b, err := c.GetBytes(ctx, rawURL)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// PostRawJSON sends a raw JSON body and decodes JSON into out.
func (c *Client) PostRawJSON(ctx context.Context, rawURL string, payload []byte, out any) error {
	resp, err := c.DoRequest(ctx, http.MethodPost, rawURL, payload, "application/json", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		return &APIError{Code: -412, Message: "HTTP 412 风控拦截"}
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// PostFormJSON performs a POST request with optional form values and decodes JSON into out.
func (c *Client) PostFormJSON(ctx context.Context, rawURL string, form url.Values, out any) error {
	var body []byte
	ct := ""
	if form != nil {
		body = []byte(form.Encode())
		ct = "application/x-www-form-urlencoded"
	}
	resp, err := c.DoRequest(ctx, http.MethodPost, rawURL, body, ct, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// ResolveRedirect follows redirects and returns the final URL.
func (c *Client) ResolveRedirect(ctx context.Context, rawURL string) (string, error) {
	resp, err := c.DoRequest(ctx, http.MethodGet, rawURL, nil, "", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.Request.URL.String(), nil
}

// ZoneInfo holds Bilibili's /x/web-interface/zone response for proxy connectivity testing.
type ZoneInfo struct {
	Addr     string `json:"addr"`
	Country  string `json:"country"`
	Province string `json:"province"`
	City     string `json:"city"`
	ISP      string `json:"isp"`
}

// TestConnection queries Bilibili's zone endpoint to verify connectivity & proxy egress.
func (c *Client) TestConnection(ctx context.Context) (*ZoneInfo, error) {
	var resp struct {
		Code    int      `json:"code"`
		Message string   `json:"message"`
		Data    ZoneInfo `json:"data"`
	}
	if err := c.GetJSON(ctx, "https://api.bilibili.com/x/web-interface/zone", &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	return &resp.Data, nil
}

// BuildCDNCandidates builds layered (primary, fallback) URL lists matching Bili23-Downloader's CDN rules.
func (c *Client) BuildCDNCandidates(rawURLs []string) (primary, fallback []string) {
	seen := map[string]bool{}
	var allOriginal, filtered []string
	for _, u := range rawURLs {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		allOriginal = append(allOriginal, u)
		if !isBlacklistedHost(u) {
			filtered = append(filtered, u)
		}
	}
	if len(filtered) == 0 {
		filtered = allOriginal
	}
	if len(filtered) == 0 {
		return nil, nil
	}

	snap := c.cfg.Snapshot()
	var replaced []string
	baseForReplace := filtered[0]
	if !isMallCourseURL(baseForReplace) {
		if parsed, err := url.Parse(baseForReplace); err == nil {
			seenRepl := map[string]bool{}
			for _, orig := range filtered {
				seenRepl[orig] = true
			}
			for _, srv := range snap.CDNServers {
				host := strings.TrimSpace(srv.Host)
				if host == "" || strings.EqualFold(host, "upos-hz-mirrorakam.akamaized.net") {
					continue
				}
				cp := *parsed
				cp.Host = host
				cand := cp.String()
				if !seenRepl[cand] {
					seenRepl[cand] = true
					replaced = append(replaced, cand)
				}
			}
		}
	}

	arrange := func(list []string) []string {
		var healthy, cooling []string
		for _, raw := range list {
			u, err := url.Parse(raw)
			if err == nil && c.hostHealth.IsCooling(u.Host) {
				cooling = append(cooling, raw)
			} else {
				healthy = append(healthy, raw)
			}
		}
		return append(healthy, cooling...)
	}

	if snap.PreferCustomCDN && len(replaced) > 0 {
		return arrange(replaced), arrange(filtered)
	}
	return arrange(filtered), arrange(replaced)
}

var contentRangeRe = regexp.MustCompile(`(?i)^\s*bytes\s+(\d+)-(\d+)/(\d+|\*)\s*$`)

// ParseContentRange parses an HTTP Content-Range header.
func ParseContentRange(header string) (start, end, total int64, ok bool) {
	m := contentRangeRe.FindStringSubmatch(header)
	if len(m) != 4 {
		return 0, 0, 0, false
	}
	s, err1 := strconv.ParseInt(m[1], 10, 64)
	e, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, 0, false
	}
	if m[3] == "*" {
		return s, e, -1, true
	}
	t, err3 := strconv.ParseInt(m[3], 10, 64)
	if err3 != nil {
		return 0, 0, 0, false
	}
	return s, e, t, true
}

// ProbeResult holds the verified download URL and total size returned by Range 0-0 probing.
type ProbeResult struct {
	URL  string
	Size int64
}

// ProbeDownloadURL probes CDN candidate layers with Range: bytes=0-0 (never HEAD) and returns the first healthy URL + size.
func (c *Client) ProbeDownloadURL(ctx context.Context, rawURLs []string, minSize int64) (*ProbeResult, error) {
	primary, fallback := c.BuildCDNCandidates(rawURLs)
	if len(primary) == 0 && len(fallback) == 0 {
		return nil, errors.New("没有可用的下载链接")
	}

	probeLayer := func(urls []string, isOriginal bool) (*ProbeResult, error) {
		if len(urls) == 0 {
			return nil, errors.New("候选链接为空")
		}
		type result struct {
			res *ProbeResult
			err error
		}
		probeCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		sem := make(chan struct{}, 4)
		ch := make(chan result, len(urls))
		var wg sync.WaitGroup

		for _, u := range urls {
			wg.Add(1)
			go func(target string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-probeCtx.Done():
					ch <- result{err: probeCtx.Err()}
					return
				}
				res, transportErr, err := c.probeOne(probeCtx, target, minSize)
				if err != nil {
					if transportErr {
						if pu, perr := url.Parse(target); perr == nil {
							c.hostHealth.ReportFailure(pu.Host)
						}
					}
					ch <- result{err: err}
					return
				}
				if pu, perr := url.Parse(target); perr == nil {
					c.hostHealth.ReportSuccess(pu.Host)
				}
				cancel()
				ch <- result{res: res}
			}(u)
		}

		go func() {
			wg.Wait()
			close(ch)
		}()

		var lastErr error
		for r := range ch {
			if r.res != nil {
				return r.res, nil
			}
			if r.err != nil && !errors.Is(r.err, context.Canceled) {
				lastErr = r.err
			}
		}
		if lastErr == nil {
			lastErr = errors.New("所有 CDN 节点探测失败")
		}
		return nil, lastErr
	}

	if res, err := probeLayer(primary, true); err == nil {
		return res, nil
	} else if len(fallback) > 0 {
		if res2, err2 := probeLayer(fallback, false); err2 == nil {
			return res2, nil
		} else {
			return nil, err2
		}
	} else {
		return nil, err
	}
}

func (c *Client) probeOne(ctx context.Context, rawURL string, minSize int64) (*ProbeResult, bool, error) {
	c.mu.RLock()
	pc := c.probeClient
	c.mu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Referer", Referer)
	req.Header.Set("User-Agent", c.userAgent())
	req.Header.Set("Range", "bytes=0-0")

	resp, err := pc.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))

	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct == "" || strings.Contains(ct, "text") || strings.Contains(ct, "json") {
		return nil, false, fmt.Errorf("无效内容类型: %s", ct)
	}
	var size int64
	if _, _, total, ok := ParseContentRange(resp.Header.Get("Content-Range")); ok && total > 0 {
		size = total
	} else if resp.ContentLength > 0 {
		size = resp.ContentLength
	}
	if size <= minSize {
		return nil, false, fmt.Errorf("文件大小无效 (%d)", size)
	}
	return &ProbeResult{URL: rawURL, Size: size}, false, nil
}
