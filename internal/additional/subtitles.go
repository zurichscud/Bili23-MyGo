package additional

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
)

// PlayerV2Data holds subtitle and chapter metadata from /x/player/wbi/v2.
type PlayerV2Data struct {
	Subtitles  []SubtitleMeta `json:"subtitles"`
	ViewPoints []ViewPoint    `json:"view_points"`
}

// SubtitleMeta describes an available Bilibili subtitle track.
type SubtitleMeta struct {
	Lan         string `json:"lan"`
	LanDoc      string `json:"lan_doc"`
	SubtitleURL string `json:"subtitle_url"`
}

// ViewPoint describes a video chapter marker.
type ViewPoint struct {
	From    int    `json:"from"`
	To      int    `json:"to"`
	Content string `json:"content"`
}

// SubtitleCue represents a single timed subtitle entry from Bilibili JSON.
type SubtitleCue struct {
	From    float64 `json:"from"`
	To      float64 `json:"to"`
	Content string  `json:"content"`
}

// SubtitleTrackInfo records a saved subtitle or danmaku track eligible for MKV embedding.
type SubtitleTrackInfo struct {
	File     string `json:"file"`
	Title    string `json:"title"`
	Language string `json:"language"`
	Kind     string `json:"kind"` // "subtitle" or "danmaku"
}

var isoLangMap = map[string]string{
	"zh": "chi", "zh-cn": "chi", "zh-hans": "chi", "zh-hant": "chi", "zh-hk": "chi", "zh-tw": "chi",
	"en": "eng", "en-us": "eng", "en-gb": "eng",
	"ja": "jpn", "jp": "jpn",
	"ko": "kor", "es": "spa", "ar": "ara", "pt": "por", "fr": "fre",
	"de": "ger", "ru": "rus", "it": "ita", "vi": "vie", "th": "tha",
	"id": "ind", "ms": "may", "hi": "hin", "tr": "tur", "pl": "pol",
	"nl": "dut", "tl": "tgl",
}

// MapISOLanguage maps Bilibili subtitle language codes (including ai-* prefixes) to ISO 639-2.
func MapISOLanguage(lan string) string {
	low := strings.ToLower(strings.TrimSpace(lan))
	if code, ok := isoLangMap[low]; ok {
		return code
	}
	if strings.HasPrefix(low, "ai-") {
		stripped := strings.TrimPrefix(low, "ai-")
		if code, ok := isoLangMap[stripped]; ok {
			return code
		}
	}
	return low
}

// FetchPlayerV2 fetches subtitles & chapters from /x/player/wbi/v2 in one shared request.
func FetchPlayerV2(ctx context.Context, client *bilibili.Client, ep *bilibili.Episode) (*PlayerV2Data, error) {
	if ep == nil || ep.CID == 0 {
		return &PlayerV2Data{}, nil
	}
	params := map[string]string{
		"cid":              strconv.FormatInt(ep.CID, 10),
		"dm_img_list":      "[]",
		"dm_img_str":       "V2ViR0wgMS4wIChPcGVuR0wgRVMgMi4wIENocm9taXVtKQ",
		"dm_cover_img_str": "QU5HTEUgKE5WSURJQSwgTlZJRElBIEdlRm9yY2UgUlRYIDQwNjAgTGFwdG9wIEdQVSAoMHgwMDAwMjhFMCkgRGlyZWN0M0QxMSB2c181XzAgcHNfNV8wLCBEM0QxMSlHb29nbGUgSW5jLiAoTlZJRElBKQ",
		"dm_img_inter":     `{"ds":[],"wh":[5231,6067,75],"of":[475,950,475]}`,
	}
	if ep.BVID != "" {
		params["bvid"] = ep.BVID
	} else if ep.AID > 0 {
		params["aid"] = strconv.FormatInt(ep.AID, 10)
	}
	signedURL, err := client.SignWBIURL(ctx, "https://api.bilibili.com/x/player/wbi/v2", params)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Subtitle struct {
				Subtitles []SubtitleMeta `json:"subtitles"`
			} `json:"subtitle"`
			ViewPoints []ViewPoint `json:"view_points"`
		} `json:"data"`
	}
	if err := client.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &bilibili.APIError{Code: resp.Code, Message: resp.Message}
	}
	return &PlayerV2Data{
		Subtitles:  resp.Data.Subtitle.Subtitles,
		ViewPoints: resp.Data.ViewPoints,
	}, nil
}

// DownloadSubtitles downloads and converts matching subtitle tracks, returning saved paths and embed metadata.
func DownloadSubtitles(ctx context.Context, client *bilibili.Client, dir, baseName string, pv2 *PlayerV2Data, format string, filterEnabled bool, allowedLangs []string, style config.SubtitleStyle) ([]SubtitleTrackInfo, error) {
	if pv2 == nil || len(pv2.Subtitles) == 0 {
		return nil, nil
	}
	ext := strings.ToLower(format)
	if ext == "" {
		ext = "srt"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	var tracks []SubtitleTrackInfo
	for _, sub := range pv2.Subtitles {
		if ctx.Err() != nil {
			return tracks, ctx.Err()
		}
		if filterEnabled && len(allowedLangs) > 0 && !slices.Contains(allowedLangs, sub.Lan) {
			continue
		}
		subURL := strings.TrimSpace(sub.SubtitleURL)
		if subURL == "" {
			continue
		}
		if strings.HasPrefix(subURL, "//") {
			subURL = "https:" + subURL
		}
		raw, err := client.GetBytes(ctx, subURL)
		if err != nil {
			continue
		}
		var doc struct {
			Body []SubtitleCue `json:"body"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Body) == 0 {
			continue
		}

		var outBytes []byte
		switch ext {
		case "lrc":
			outBytes = []byte(FormatSubtitlesLRC(doc.Body))
		case "txt":
			outBytes = []byte(FormatSubtitlesTXT(doc.Body))
		case "ass":
			outBytes = []byte(FormatSubtitlesASS(doc.Body, style))
		case "json":
			outBytes, _ = json.MarshalIndent(doc, "", "  ")
		default:
			ext = "srt"
			outBytes = []byte(FormatSubtitlesSRT(doc.Body))
		}

		outFile := filepath.Join(dir, fmt.Sprintf("%s.字幕.%s.%s", baseName, sub.Lan, ext))
		if err := os.WriteFile(outFile, outBytes, 0o644); err != nil {
			continue
		}
		title := sub.LanDoc
		if title == "" {
			title = sub.Lan
		}
		if strings.HasPrefix(strings.ToLower(sub.Lan), "ai-") && !strings.Contains(title, "AI") {
			title += " (AI 生成)"
		}
		tracks = append(tracks, SubtitleTrackInfo{
			File:     outFile,
			Title:    title,
			Language: MapISOLanguage(sub.Lan),
			Kind:     "subtitle",
		})
	}
	return tracks, nil
}

// FormatSubtitlesSRT formats cues into SubRip (.srt).
func FormatSubtitlesSRT(cues []SubtitleCue) string {
	var sb strings.Builder
	for i, c := range cues {
		fmt.Fprintf(&sb, "%d\n%s --> %s\n%s\n\n", i+1, formatSRTTime(c.From), formatSRTTime(c.To), c.Content)
	}
	return sb.String()
}

func formatSRTTime(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	totalMS := int(math.Round(sec * 1000))
	h := totalMS / 3600000
	totalMS %= 3600000
	m := totalMS / 60000
	totalMS %= 60000
	s := totalMS / 1000
	ms := totalMS % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, ms)
}

// FormatSubtitlesLRC formats cues into synced LRC lyrics.
func FormatSubtitlesLRC(cues []SubtitleCue) string {
	var sb strings.Builder
	for _, c := range cues {
		start := max(0.0, c.From)
		m := int(start) / 60
		s := start - float64(m*60)
		fmt.Fprintf(&sb, "[%02d:%05.2f]%s\n", m, s, c.Content)
	}
	return sb.String()
}

// FormatSubtitlesTXT formats cues into plain newline-separated text.
func FormatSubtitlesTXT(cues []SubtitleCue) string {
	lines := make([]string, len(cues))
	for i, c := range cues {
		lines[i] = c.Content
	}
	return strings.Join(lines, "\n") + "\n"
}

// FormatSubtitlesASS formats cues into styled ASS subtitles.
func FormatSubtitlesASS(cues []SubtitleCue, style config.SubtitleStyle) string {
	if style.FontName == "" {
		style.FontName = "黑体"
	}
	if style.FontSize <= 0 {
		style.FontSize = 36
	}
	if style.Width <= 0 {
		style.Width = 1280
	}
	if style.Height <= 0 {
		style.Height = 720
	}
	if style.PrimaryColor == "" {
		style.PrimaryColor = "&H00FFFFFF"
	}
	if style.SecondaryColor == "" {
		style.SecondaryColor = "&H000000FF"
	}
	if style.BorderColor == "" {
		style.BorderColor = "&H00000000"
	}
	if style.ShadowColor == "" {
		style.ShadowColor = "&H00000000"
	}
	if style.Alignment == 0 {
		style.Alignment = 2
	}
	boolBit := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}

	var sb strings.Builder
	sb.WriteString("[Script Info]\nScriptType: v4.00+\nWrapStyle: 2\nCollisions: Normal\nScaledBorderAndShadow: yes\n")
	fmt.Fprintf(&sb, "Aspect Ratio: %d:%d\nYCbCr Matrix: TV.601\nPlayResX: %d\nPlayResY: %d\n\n", style.Width, style.Height, style.Width, style.Height)
	sb.WriteString("[V4+ Styles]\n")
	sb.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	fmt.Fprintf(&sb, "Style: Default,%s,%d,%s,%s,%s,%s,%d,%d,%d,%d,100,100,0,0,1,%.1f,%.1f,%d,%d,%d,%d,1\n\n",
		style.FontName, style.FontSize,
		style.PrimaryColor, style.SecondaryColor, style.BorderColor, style.ShadowColor,
		boolBit(style.Bold), boolBit(style.Italic), boolBit(style.Underline), boolBit(style.Strike),
		style.Border, style.Shadow, style.Alignment, style.MarginLeft, style.MarginRight, style.MarginVertical)

	sb.WriteString("[Events]\n")
	sb.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	for _, c := range cues {
		text := strings.NewReplacer("\r\n", `\N`, "\n", `\N`).Replace(c.Content)
		fmt.Fprintf(&sb, "Dialogue: 0,%s,%s,Default,,0,0,0,,%s\n",
			FormatASSTimeMS(int(math.Round(c.From*1000))),
			FormatASSTimeMS(int(math.Round(c.To*1000))),
			text)
	}
	return sb.String()
}

var (
	lrcLineRe     = regexp.MustCompile(`^\[(\d+):(\d+(?:\.\d+)?)\](.*)$`)
	assTagRe      = regexp.MustCompile(`\{[^}]*\}`)
	srtTimePartRe = regexp.MustCompile(`(\d{1,2}):(\d{2}):(\d{2})[,.](\d{1,3})`)
)

// ParseSubtitleFile reads a downloaded subtitle file (.srt/.vtt/.lrc/.ass/.json/.txt)
// and returns parsed cues alongside the original raw file text.
func ParseSubtitleFile(path string) ([]SubtitleCue, string, error) {
	rawBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	raw := strings.TrimPrefix(string(rawBytes), "\ufeff")
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	cues, err := ParseSubtitleContent(ext, raw)
	return cues, raw, err
}

// ParseSubtitleContent parses subtitle cues from SRT, VTT, LRC, ASS, JSON, or TXT text.
func ParseSubtitleContent(ext, raw string) ([]SubtitleCue, error) {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	switch ext {
	case "srt", "vtt":
		return parseSRT(raw), nil
	case "lrc":
		return parseLRC(raw), nil
	case "ass", "ssa":
		return parseASS(raw), nil
	case "json":
		return parseJSONSubtitles(raw)
	default:
		return parseTXTSubtitles(raw), nil
	}
}

func parseSRT(raw string) []SubtitleCue {
	blocks := strings.Split(strings.TrimSpace(raw), "\n\n")
	cues := make([]SubtitleCue, 0, len(blocks))
	for _, blk := range blocks {
		lines := strings.Split(strings.TrimSpace(blk), "\n")
		if len(lines) == 0 {
			continue
		}
		timeIdx := -1
		for i, ln := range lines {
			if strings.Contains(ln, "-->") {
				timeIdx = i
				break
			}
		}
		if timeIdx < 0 || timeIdx+1 >= len(lines) {
			continue
		}
		parts := strings.SplitN(lines[timeIdx], "-->", 2)
		from, ok1 := parseHMSDuration(parts[0])
		to, ok2 := parseHMSDuration(parts[1])
		if !ok1 {
			continue
		}
		if !ok2 {
			to = from
		}
		content := strings.TrimSpace(strings.Join(lines[timeIdx+1:], "\n"))
		if content == "" {
			continue
		}
		cues = append(cues, SubtitleCue{From: from, To: to, Content: content})
	}
	return cues
}

func parseHMSDuration(s string) (float64, bool) {
	m := srtTimePartRe.FindStringSubmatch(strings.TrimSpace(s))
	if len(m) != 5 {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	fracStr := m[4]
	for len(fracStr) < 3 {
		fracStr += "0"
	}
	ms, _ := strconv.Atoi(fracStr[:3])
	return float64(h*3600+mi*60+sec) + float64(ms)/1000.0, true
}

func parseLRC(raw string) []SubtitleCue {
	lines := strings.Split(raw, "\n")
	cues := make([]SubtitleCue, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		m := lrcLineRe.FindStringSubmatch(ln)
		if len(m) != 4 {
			continue
		}
		mi, _ := strconv.Atoi(m[1])
		sec, _ := strconv.ParseFloat(m[2], 64)
		txt := strings.TrimSpace(m[3])
		if txt == "" {
			continue
		}
		from := float64(mi*60) + sec
		cues = append(cues, SubtitleCue{From: from, To: from, Content: txt})
	}
	for i := 0; i+1 < len(cues); i++ {
		if cues[i].To <= cues[i].From {
			cues[i].To = cues[i+1].From
		}
	}
	return cues
}

func parseASS(raw string) []SubtitleCue {
	lines := strings.Split(raw, "\n")
	cues := make([]SubtitleCue, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if !strings.HasPrefix(ln, "Dialogue:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(ln, "Dialogue:"))
		// Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text (10 fields)
		fields := strings.SplitN(rest, ",", 10)
		if len(fields) < 10 {
			continue
		}
		from, ok1 := parseASSTime(fields[1])
		to, ok2 := parseASSTime(fields[2])
		if !ok1 {
			continue
		}
		if !ok2 {
			to = from
		}
		txt := assTagRe.ReplaceAllString(fields[9], "")
		txt = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(txt)
		txt = strings.TrimSpace(txt)
		if txt == "" {
			continue
		}
		cues = append(cues, SubtitleCue{From: from, To: to, Content: txt})
	}
	return cues
}

func parseASSTime(s string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 3 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	sec, err3 := strconv.ParseFloat(parts[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, false
	}
	return float64(h*3600+mi*60) + sec, true
}

func parseJSONSubtitles(raw string) ([]SubtitleCue, error) {
	var doc struct {
		Body []SubtitleCue `json:"body"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err == nil && len(doc.Body) > 0 {
		return doc.Body, nil
	}
	var list []SubtitleCue
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return list, nil
	}
	return parseTXTSubtitles(raw), nil
}

func parseTXTSubtitles(raw string) []SubtitleCue {
	lines := strings.Split(raw, "\n")
	cues := make([]SubtitleCue, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		cues = append(cues, SubtitleCue{From: -1, To: -1, Content: ln})
	}
	return cues
}

// FormatCueTimestamp formats a cue timestamp in seconds for compact UI display (MM:SS or H:MM:SS).
func FormatCueTimestamp(sec float64) string {
	if sec < 0 {
		return ""
	}
	total := int(math.Floor(sec + 0.0005))
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// FormatSubtitlePlainText joins all cue contents into clean newline-separated plain text.
func FormatSubtitlePlainText(cues []SubtitleCue) string {
	lines := make([]string, 0, len(cues))
	for _, c := range cues {
		if t := strings.TrimSpace(c.Content); t != "" {
			lines = append(lines, t)
		}
	}
	return strings.Join(lines, "\n")
}
