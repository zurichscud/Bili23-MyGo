package bilibili

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// mixinKeyEncTab is Bilibili's official 64-byte permutation table for WBI signing.
var mixinKeyEncTab = [64]int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49,
	33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40,
	61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11,
	36, 20, 34, 44, 52,
}

const wbiKeyMinLength = 64

// MixinKey derives the 32-char WBI signing salt from imgKey + subKey.
func MixinKey(imgKey, subKey string) (string, error) {
	orig := imgKey + subKey
	if len(orig) < wbiKeyMinLength {
		return "", fmt.Errorf("wbi keys incomplete (%d < %d)", len(orig), wbiKeyMinLength)
	}
	var b strings.Builder
	b.Grow(32)
	for i := 0; i < 32; i++ {
		b.WriteByte(orig[mixinKeyEncTab[i]])
	}
	return b.String(), nil
}

// ExtractKeyStem extracts the filename stem from a WBI image URL.
func ExtractKeyStem(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	p := rawURL
	if err == nil && u.Path != "" {
		p = u.Path
	}
	base := path.Base(p)
	ext := path.Ext(base)
	return strings.TrimSuffix(base, ext)
}

// EncodeWBI signs query params with WBI wts + w_rid matching Python's urllib.parse.urlencode.
func EncodeWBI(params map[string]string, imgKey, subKey string, now time.Time) (string, error) {
	mixin, err := MixinKey(imgKey, subKey)
	if err != nil {
		return "", err
	}

	keys := make([]string, 0, len(params)+1)
	cleaned := make(map[string]string, len(params)+1)
	for k, v := range params {
		keys = append(keys, k)
		cleaned[k] = stripWBIChars(v)
	}
	if _, exists := cleaned["wts"]; !exists {
		keys = append(keys, "wts")
		cleaned["wts"] = strconv.FormatInt(now.Unix(), 10)
	}
	sort.Strings(keys)

	var query strings.Builder
	for i, k := range keys {
		if i > 0 {
			query.WriteByte('&')
		}
		query.WriteString(url.QueryEscape(k))
		query.WriteByte('=')
		query.WriteString(url.QueryEscape(cleaned[k]))
	}
	q := query.String()
	sum := md5.Sum([]byte(q + mixin))
	wRid := hex.EncodeToString(sum[:])
	return q + "&w_rid=" + wRid, nil
}

func stripWBIChars(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '!', '\'', '(', ')', '*':
			return -1
		default:
			return r
		}
	}, s)
}

// GenerateUUID builds Bilibili's _uuid cookie value.
func GenerateUUID(now time.Time) string {
	mp := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "A", "B", "C", "D", "E", "F", "10"}
	pck := []int{8, 4, 4, 4, 12}
	parts := make([]string, len(pck))
	for i, n := range pck {
		var sb strings.Builder
		for range n {
			sb.WriteString(mp[rand.IntN(len(mp))])
		}
		parts[i] = sb.String()
	}
	t := fmt.Sprintf("%d", now.Unix()%100000)
	for len(t) < 5 {
		t += "0"
	}
	return strings.Join(parts, "-") + t + "infoc"
}

// GenerateBLsid builds Bilibili's b_lsid cookie value.
func GenerateBLsid(now time.Time) string {
	const hexChars = "0123456789ABCDEF"
	var sb strings.Builder
	for range 8 {
		sb.WriteByte(hexChars[rand.IntN(16)])
	}
	sb.WriteByte('_')
	sb.WriteString(strings.ToUpper(strconv.FormatInt(now.Unix(), 16)))
	return sb.String()
}

// GenerateBuvidFP computes MurmurHash3 x64 128-bit fingerprint of User-Agent with seed=31.
func GenerateBuvidFP(ua string) string {
	const (
		c1   uint64 = 0x87c37b91114253d5
		c2   uint64 = 0x4cf5ad432745937f
		c3   uint64 = 0x52dce729
		c4   uint64 = 0x38495ab5
		seed uint64 = 31
	)
	data := []byte(ua)
	h1, h2 := seed, seed
	nblocks := len(data) / 16

	for i := 0; i < nblocks; i++ {
		k1 := binary.LittleEndian.Uint64(data[i*16:])
		k2 := binary.LittleEndian.Uint64(data[i*16+8:])

		k1 *= c1
		k1 = bits.RotateLeft64(k1, 31)
		k1 *= c2
		h1 ^= k1
		h1 = bits.RotateLeft64(h1, 27)
		h1 += h2
		h1 = h1*5 + c3

		k2 *= c2
		k2 = bits.RotateLeft64(k2, 33)
		k2 *= c1
		h2 ^= k2
		h2 = bits.RotateLeft64(h2, 31)
		h2 += h1
		h2 = h2*5 + c4
	}

	tail := data[nblocks*16:]
	var k1, k2 uint64
	switch len(tail) {
	case 15:
		k2 ^= uint64(tail[14]) << 48
		fallthrough
	case 14:
		k2 ^= uint64(tail[13]) << 40
		fallthrough
	case 13:
		k2 ^= uint64(tail[12]) << 32
		fallthrough
	case 12:
		k2 ^= uint64(tail[11]) << 24
		fallthrough
	case 11:
		k2 ^= uint64(tail[10]) << 16
		fallthrough
	case 10:
		k2 ^= uint64(tail[9]) << 8
		fallthrough
	case 9:
		k2 ^= uint64(tail[8])
		k2 *= c2
		k2 = bits.RotateLeft64(k2, 33)
		k2 *= c1
		h2 ^= k2
		fallthrough
	case 8:
		k1 ^= uint64(tail[7]) << 56
		fallthrough
	case 7:
		k1 ^= uint64(tail[6]) << 48
		fallthrough
	case 6:
		k1 ^= uint64(tail[5]) << 40
		fallthrough
	case 5:
		k1 ^= uint64(tail[4]) << 32
		fallthrough
	case 4:
		k1 ^= uint64(tail[3]) << 24
		fallthrough
	case 3:
		k1 ^= uint64(tail[2]) << 16
		fallthrough
	case 2:
		k1 ^= uint64(tail[1]) << 8
		fallthrough
	case 1:
		k1 ^= uint64(tail[0])
		k1 *= c1
		k1 = bits.RotateLeft64(k1, 31)
		k1 *= c2
		h1 ^= k1
	}

	h1 ^= uint64(len(data))
	h2 ^= uint64(len(data))
	h1 += h2
	h2 += h1
	h1 = fmix64(h1)
	h2 = fmix64(h2)
	h1 += h2
	h2 += h1

	return fmt.Sprintf("%x%x", h1, h2)
}

func fmix64(k uint64) uint64 {
	k ^= k >> 33
	k *= 0xff51afd7ed558ccd
	k ^= k >> 33
	k *= 0xc4ceb9fe1a85ec53
	k ^= k >> 33
	return k
}

// BiliTicketHexSign computes the HMAC-SHA256 hexsign for GenWebTicket.
func BiliTicketHexSign(ts int64) string {
	mac := hmac.New(sha256.New, []byte("XgwSnGZ1p"))
	mac.Write([]byte(fmt.Sprintf("ts%d", ts)))
	return hex.EncodeToString(mac.Sum(nil))
}

// BuildExClimbWuzhiBody returns the double-encoded JSON payload for activating buvid3.
func BuildExClimbWuzhiBody(ua, uuid string, now time.Time) ([]byte, error) {
	inner := map[string]any{
		"3064": 1,
		"5062": strconv.FormatInt(now.UnixMilli(), 10),
		"03bf": "https%3A%2F%2Fwww.bilibili.com%2F",
		"39c8": "333.1007.fp.risk",
		"34f1": "",
		"d402": "",
		"654a": "",
		"6e7c": "1699x794",
		"3c43": map[string]any{
			"2673": 0,
			"5766": 24,
			"6527": 0,
			"7003": 1,
			"807e": 1,
			"b8ce": ua,
			"641c": 0,
			"07a4": "zh-CN",
			"1c57": 8,
			"0bd0": 16,
			"748e": []int{1920, 1080},
			"d61f": []int{1920, 1040},
			"fc9d": -480,
			"6aa9": "Asia/Shanghai",
			"75b8": 1,
			"3b21": 1,
			"8a1c": 0,
			"d52f": "not available",
			"adca": "Win32",
			"80c9": [][]any{
				{"PDF Viewer", "Portable Document Format", [][]string{{"application/pdf", "pdf"}, {"text/pdf", "pdf"}}},
			},
			"13ab": "f3000000",
			"bfe9": "f3000000",
			"a3c1": []string{},
			"6bc5": "Google Inc. (ANGLE)~ANGLE (Apple, ANGLE Metal Renderer, OpenGL 4.1)",
			"ed31": 0,
			"72bd": 0,
			"097b": 0,
			"52cd": []int{0, 0, 0},
			"a658": []string{"Arial", "Microsoft YaHei", "PingFang SC"},
			"d02f": "124.04347527516074",
		},
		"54ef": `{"in_new_ab":true,"ab_version":{"for_ai_home_version":"V8","enable_web_push":"DISABLE","feed_version":"V8"}}`,
		"8b94": "",
		"df35": uuid,
		"07a4": "zh-CN",
		"5f45": nil,
		"db46": 0,
	}
	innerJSON, err := json.Marshal(inner)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"payload": string(innerJSON)})
}

// NextLocalMidnight returns Unix timestamp for local midnight tomorrow.
func NextLocalMidnight(now time.Time) int64 {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, now.Location()).Unix()
}
