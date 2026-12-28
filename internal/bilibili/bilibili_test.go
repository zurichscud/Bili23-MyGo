package bilibili

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"bili23-mygo/internal/config"
)

func TestAidToBvid(t *testing.T) {
	// Classic Bilibili av170001 -> BV17x411w7KC test vector.
	if got := AidToBvid(170001); got != "BV17x411w7KC" {
		t.Fatalf("AidToBvid(170001) = %q, want BV17x411w7KC", got)
	}
}

func TestWBISigning(t *testing.T) {
	imgKey := "7cd084941338484aae1ad9425b84077c"
	subKey := "4932caff0ff746eab6f01bf08b70ac45"
	mixin, err := MixinKey(imgKey, subKey)
	if err != nil {
		t.Fatalf("MixinKey error: %v", err)
	}
	if mixin != "ea1db124af3c7062474693fa704f4ff8" {
		t.Fatalf("MixinKey = %q, want ea1db124af3c7062474693fa704f4ff8", mixin)
	}
	q, err := EncodeWBI(map[string]string{
		"foo": "114",
		"bar": "514",
		"baz": "1919810!()*'",
	}, imgKey, subKey, time.Unix(1702204169, 0))
	if err != nil {
		t.Fatalf("EncodeWBI error: %v", err)
	}
	if !strings.Contains(q, "baz=1919810") || !strings.Contains(q, "w_rid=") {
		t.Fatalf("unexpected WBI query: %s", q)
	}
}

func TestFingerprintHelpers(t *testing.T) {
	fp := GenerateBuvidFP(config.DefaultUA)
	if len(fp) < 20 {
		t.Fatalf("unexpected buvid_fp: %q", fp)
	}
	if fp != GenerateBuvidFP(config.DefaultUA) {
		t.Fatalf("buvid_fp must be deterministic")
	}
	if sign := BiliTicketHexSign(1700000000); len(sign) != 64 {
		t.Fatalf("unexpected bili_ticket hexsign length %d", len(sign))
	}
}

func TestURLRoutingPrecedence(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://www.bilibili.com/video/BV1xx411c7mD?p=2", "video"},
		{"https://www.bilibili.com/bangumi/play/ep123456", "bangumi"},
		{"https://www.bilibili.com/bangumi/media/md28229233", "bangumi"},
		{"https://www.bilibili.com/cheese/play/ss123", "cheese"},
		{"https://mall.bilibili.com/lesson/play?courseId=1&lessonId=2&itemId=3", "lesson"},
		{"https://space.bilibili.com/12345/lists/999?type=season", "list"},
		{"https://space.bilibili.com/12345/favlist?fid=888", "favlist"},
		{"https://www.bilibili.com/list/ml888", "favlist"},
		{"https://space.bilibili.com/12345", "space"},
		{"https://www.bilibili.com/list/12345?sid=99&bvid=BV1xx411c7mD", "list"},
		{"https://www.bilibili.com/list/watchlater?bvid=BV1xx411c7mD", "watch_later"},
		{"bili23://watch_later", "watch_later"},
		{"bili23://history", "history"},
		{"https://www.bilibili.com/v/popular/weekly?num=200", "popular"},
		{"https://b23.tv/abcdefg", "b23"},
		{"https://bili2233.cn/xyz123", "b23"},
		{"看这个视频BV1xx411c7mD很好看", "video"},
		{"av170001", "video"},
		{"ep12345", "bangumi"},
		{"au987654", "audio"},
		{"https://www.bilibili.com/audio/am12345", "audio"},
	}
	for _, tc := range cases {
		got, err := MatchParserType(tc.in)
		if err != nil {
			t.Errorf("MatchParserType(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("MatchParserType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExtractClipboardURL(t *testing.T) {
	if got := ExtractClipboardURL("【标题】 https://b23.tv/abc1234，快看"); got != "https://b23.tv/abc1234" {
		t.Fatalf("got %q, want https://b23.tv/abc1234", got)
	}
	if got := ExtractClipboardURL("https://example.com/video/BV1xx411c7mD"); got != "" {
		t.Fatalf("must ignore non-Bilibili URL, got %q", got)
	}
	if got := ExtractClipboardURL("推荐 BV1xx411c7mD"); got != "BV1xx411c7mD" {
		t.Fatalf("got %q, want BV1xx411c7mD", got)
	}
}

func TestParseCookieInput(t *testing.T) {
	ck, err := ParseCookieInput("Cookie: SESSDATA=abc123; bili_jct=def456; DedeUserID=999")
	if err != nil || ck["SESSDATA"] != "abc123" || ck["bili_jct"] != "def456" {
		t.Fatalf("header parse failed: %v %v", ck, err)
	}
	ck2, err := ParseCookieInput(`{"SESSDATA":"xyz","bili_jct":"jct"}`)
	if err != nil || ck2["SESSDATA"] != "xyz" {
		t.Fatalf("json parse failed: %v %v", ck2, err)
	}
	if _, err := ParseCookieInput("bili_jct=only"); err == nil {
		t.Fatalf("expected error when SESSDATA is missing")
	}
}

func TestCDNCandidatesAndHealth(t *testing.T) {
	cfg := config.Default()
	client := NewClient(cfg)
	raw := []string{
		"https://xy123.mcdn.bilivideo.cn:4483/v1/resource/abc.m4s?sign=1",
		"https://upos-sz-mirrorcos.bilivideo.com/upgcxcode/abc.m4s?sign=1",
		"https://upos-sz-mirrorhw.bilivideo.com/upgcxcode/abc.m4s?sign=1",
	}
	primary, fallback := client.BuildCDNCandidates(raw)
	if len(primary) != 2 || strings.Contains(primary[0], "mcdn") {
		t.Fatalf("expected mcdn filtered out of primary, got %v", primary)
	}
	if len(fallback) == 0 {
		t.Fatalf("expected fallback replacement nodes")
	}
	// Trigger host cooldown on mirrorcos -> demotes to tail of primary.
	client.HostHealth().ReportFailure("upos-sz-mirrorcos.bilivideo.com")
	client.HostHealth().ReportFailure("upos-sz-mirrorcos.bilivideo.com")
	primary2, _ := client.BuildCDNCandidates(raw)
	if !strings.Contains(primary2[0], "mirrorhw") {
		t.Fatalf("expected cooling host demoted, got %v", primary2)
	}
}

func TestParseContentRangeAndHashID(t *testing.T) {
	s, e, tot, ok := ParseContentRange("bytes 0-1023/4096")
	if !ok || s != 0 || e != 1023 || tot != 4096 {
		t.Fatalf("unexpected ParseContentRange: %d %d %d %v", s, e, tot, ok)
	}
	ep := &Episode{Attribute: AttrVideo | AttrNormal, AID: 1, BVID: "BV1xx411c7mD", CID: 2}
	h1 := ep.CalcHashID("")
	h2 := ep.CalcHashID("different-task")
	if h1 == "" || h1 != h2 {
		t.Fatalf("video hash_id must be deterministic and independent of task_id: %q vs %q", h1, h2)
	}
}

func TestExtractQRLoginCookiesPreservesEncodedComma(t *testing.T) {
	// Regression: decoding %2C in SESSDATA to literal commas caused Go net/http to quote the cookie.
	dataURL := "https://passport.biligame.com/x/passport-login/web/crossDomain?DedeUserID=42&DedeUserID__ckMd5=md5val&SESSDATA=12345%2C1798000000%2Cabcdef*11&bili_jct=jctval"
	got := extractQRLoginCookies(nil, nil, dataURL)
	if got["SESSDATA"] != "12345%2C1798000000%2Cabcdef*11" {
		t.Fatalf("SESSDATA = %q, want %%2C preserved", got["SESSDATA"])
	}
	if got["bili_jct"] != "jctval" || got["DedeUserID"] != "42" {
		t.Fatalf("missing cookies: %+v", got)
	}

	// Direct Set-Cookie headers take precedence over jar and data.url.
	direct := []*http.Cookie{
		{Name: "SESSDATA", Value: "from_header,comma"},
		{Name: "bili_jct", Value: "hdr_jct"},
	}
	got2 := extractQRLoginCookies(direct, map[string]string{"DedeUserID": "99"}, "")
	if got2["SESSDATA"] != "from_header%2Ccomma" || got2["bili_jct"] != "hdr_jct" || got2["DedeUserID"] != "99" {
		t.Fatalf("unexpected merged cookies: %+v", got2)
	}
}
