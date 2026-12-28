package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	bvXORCode  int64 = 23442827791579
	bvMaxAID   int64 = 1 << 51
	bvAlphabet       = "FcwAPNKTMug3GV5Lj7EJnHpWsx4tb8haYeviqBz6rkCy12mUSDQX9RdoZf"
)

var bvEncodeMap = [9]int{8, 7, 0, 5, 1, 3, 2, 4, 6}

// AidToBvid converts a numeric Bilibili avid into a canonical BV1... ID.
func AidToBvid(aid int64) string {
	chars := [9]byte{'0', '0', '0', '0', '0', '0', '0', '0', '0'}
	tmp := (bvMaxAID | aid) ^ bvXORCode
	for i := 0; i < 9; i++ {
		chars[bvEncodeMap[i]] = bvAlphabet[tmp%58]
		tmp /= 58
	}
	return "BV1" + string(chars[:])
}

type urlPatternRule struct {
	parserType string
	re         *regexp.Regexp
	bare       bool
	allowCJK   bool // true for bare BV IDs
}

var urlPatternRules = []urlPatternRule{
	{"video", regexp.MustCompile(`bilibili\.com/video/([a-zA-Z0-9]+)`), false, false},
	{"bangumi", regexp.MustCompile(`bilibili\.com/bangumi/(?:play|media)/(ss\d+|ep\d+|md\d+)`), false, false},
	{"cheese", regexp.MustCompile(`bilibili\.com/cheese/play/(ss\d+|ep\d+)`), false, false},
	{"lesson", regexp.MustCompile(`mall\.bilibili\.com/lesson/play`), false, false},
	{"list", regexp.MustCompile(`space\.bilibili\.com/(\d+)/lists`), false, false},
	{"favlist", regexp.MustCompile(`space\.bilibili\.com/(\d+)/favlist`), false, false},
	{"favlist", regexp.MustCompile(`www\.bilibili\.com/list/ml(\d+)`), false, false},
	{"space", regexp.MustCompile(`space\.bilibili\.com/(\d+)`), false, false},
	{"space", regexp.MustCompile(`www\.bilibili\.com/medialist/play/(\d+)`), false, false},
	{"list", regexp.MustCompile(`bilibili\.com/list/(\d+)`), false, false},
	{"popular", regexp.MustCompile(`bilibili\.com/v/popular`), false, false},
	{"watch_later", regexp.MustCompile(`bili23://watch_later`), false, false},
	{"watch_later", regexp.MustCompile(`bilibili\.com/list/watchlater`), false, false},
	{"history", regexp.MustCompile(`bili23://history`), false, false},
	{"history", regexp.MustCompile(`bilibili\.com/account/history`), false, false},
	{"festival", regexp.MustCompile(`bilibili\.com/festival`), false, false},
	{"b23", regexp.MustCompile(`(?:b23\.tv|bili2233\.cn)`), false, false},
	// Bare IDs (matched with explicit boundary checks since Go regexp lacks lookarounds)
	{"video", regexp.MustCompile(`[Bb][Vv][a-zA-Z0-9]{10}`), true, true},
	{"video", regexp.MustCompile(`[Aa][Vv][0-9]+`), true, false},
	{"bangumi", regexp.MustCompile(`(?:ep[0-9]+|ss[0-9]+|md[0-9]+)`), true, false},
	{"audio", regexp.MustCompile(`(?:am[0-9]+|au[0-9]+)`), true, false},
}

var (
	clipboardURLRe = regexp.MustCompile(`https?://(?:[\w-]+\.)*(?:bilibili\.com|b23\.tv|bili2233\.cn)/[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	urlTailRe      = regexp.MustCompile(`[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	festivalInitRe = regexp.MustCompile(`(?s)window\.__INITIAL_STATE__\s*=\s*(\{.*?\});`)
)

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r)
}

func checkBareBoundary(s string, start, end int, allowCJK bool) bool {
	if start > 0 {
		prev := []rune(s[:start])
		r := prev[len(prev)-1]
		if isASCIIAlnum(r) || (!allowCJK && isCJK(r)) {
			return false
		}
	}
	if end < len(s) {
		r := []rune(s[end:])[0]
		if isASCIIAlnum(r) || (!allowCJK && isCJK(r)) {
			return false
		}
	}
	return true
}

func findRuleMatch(s string, rule urlPatternRule) (int, int, bool) {
	if !rule.bare {
		loc := rule.re.FindStringIndex(s)
		if loc == nil {
			return 0, 0, false
		}
		return loc[0], loc[1], true
	}
	locs := rule.re.FindAllStringIndex(s, -1)
	for _, loc := range locs {
		if checkBareBoundary(s, loc[0], loc[1], rule.allowCJK) {
			return loc[0], loc[1], true
		}
	}
	return 0, 0, false
}

// MatchParserType determines which parser handles rawURL, preserving Bili23's exact precedence.
func MatchParserType(rawURL string) (string, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return "", errors.New("请输入有效的 B 站链接或 BV/av/ep/ss/au 号")
	}
	for _, rule := range urlPatternRules {
		if _, _, ok := findRuleMatch(s, rule); ok {
			return rule.parserType, nil
		}
	}
	return "", fmt.Errorf("无法识别的 B 站链接格式: %s", s)
}

// ExtractClipboardURL extracts a Bilibili URL or bare ID from arbitrary clipboard text.
func ExtractClipboardURL(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if m := clipboardURLRe.FindString(text); m != "" {
		return strings.TrimRight(m, ".,;:!?)]}>'*")
	}
	if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
		return ""
	}
	for _, rule := range urlPatternRules {
		start, end, ok := findRuleMatch(text, rule)
		if !ok {
			continue
		}
		if rule.bare {
			return text[start:end]
		}
		tail := urlTailRe.FindString(text[start:])
		if tail != "" {
			return strings.TrimRight(tail, ".,;:!?)]}>'*")
		}
		return text[start:end]
	}
	return ""
}

// KeywordParamFor returns the query parameter name used for server-side keyword search.
func KeywordParamFor(parserType string) string {
	switch parserType {
	case "space", "favlist", "history":
		return "keyword"
	case "watch_later":
		return "key"
	default:
		return ""
	}
}

// ExtractSearchKeyword extracts any embedded server-search keyword from rawURL.
func ExtractSearchKeyword(rawURL, parserType string) string {
	param := KeywordParamFor(parserType)
	if param == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Query().Get(param))
}

// BuildSearchURL rewrites rawURL with or without the parser's keyword query parameter.
func BuildSearchURL(rawURL, parserType, keyword string) string {
	param := KeywordParamFor(parserType)
	if param == "" {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		q.Del(param)
	} else {
		q.Set(param, kw)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// ResolveRedirectURL resolves b23.tv / bili2233.cn short links and festival activity pages.
func (c *Client) ResolveRedirectURL(ctx context.Context, rawURL, parserType string) (string, error) {
	switch parserType {
	case "b23":
		idx := strings.Index(rawURL, "http://")
		if idx < 0 {
			idx = strings.Index(rawURL, "https://")
		}
		target := rawURL
		if idx >= 0 {
			target = rawURL[idx:]
		} else {
			target = "https://" + strings.TrimSpace(rawURL)
		}
		if sp := strings.IndexAny(target, " \t\r\n"); sp > 0 {
			target = target[:sp]
		}
		finalURL, err := c.ResolveRedirect(ctx, target)
		if err != nil {
			return "", err
		}
		if finalURL == target {
			return "", errors.New("短链接已失效或无法重定向")
		}
		return finalURL, nil

	case "festival":
		target := rawURL
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			target = "https://" + target
		}
		body, err := c.GetBytes(ctx, target)
		if err != nil {
			return "", err
		}
		m := festivalInitRe.FindSubmatch(body)
		if len(m) < 2 {
			return "", errors.New("无法从活动页提取视频信息")
		}
		var state struct {
			VideoInfo struct {
				BVID string `json:"bvid"`
			} `json:"videoInfo"`
		}
		if err := json.Unmarshal(m[1], &state); err != nil || state.VideoInfo.BVID == "" {
			return "", errors.New("活动页未包含有效的投稿视频 BV 号")
		}
		return "https://www.bilibili.com/video/" + state.VideoInfo.BVID, nil

	default:
		return rawURL, nil
	}
}

// ParseDurationString parses "HH:MM:SS", "MM:SS", or "SS" into seconds.
func ParseDurationString(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	total := 0
	for _, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0
		}
		total = total*60 + v
	}
	return total
}

func normalizeURLScheme(u string) string {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}
