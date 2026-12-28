package additional

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/naming"
)

// DanmakuElem mirrors bilibili.community.service.dm.v1.DanmakuElem verbatim.
type DanmakuElem struct {
	ID     int64  `json:"id,omitempty"`
	Stime  int32  `json:"stime"` // appearance time in milliseconds
	Mode   int32  `json:"mode"`  // 1/2/3=scroll, 4=bottom, 5=top
	Size   int32  `json:"size"`
	Color  uint32 `json:"color"`
	Uhash  string `json:"uhash,omitempty"`
	Text   string `json:"text"`
	Date   int64  `json:"date,omitempty"`
	Weight int32  `json:"weight,omitempty"`
	Pool   int32  `json:"pool,omitempty"`
	DMID   string `json:"dmid,omitempty"`
	Attr   int32  `json:"attr,omitempty"`
}

// DecodeDanmakuSegment decodes a raw bilibili seg.so protobuf payload into DanmakuElem slices
// without requiring generated .pb.go stubs.
func DecodeDanmakuSegment(data []byte) ([]DanmakuElem, error) {
	var elems []DanmakuElem
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		b = b[n:]
		if num == 1 && typ == protowire.BytesType {
			raw, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			b = b[m:]
			if el, err := decodeDanmakuElem(raw); err == nil && el.Stime > 0 && el.Text != "" {
				elems = append(elems, el)
			}
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return nil, protowire.ParseError(m)
		}
		b = b[m:]
	}
	return elems, nil
}

func decodeDanmakuElem(b []byte) (DanmakuElem, error) {
	el := DanmakuElem{Mode: 1, Size: 25, Color: 16777215}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return el, protowire.ParseError(n)
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.ID = int64(v)
			b = b[m:]
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Stime = int32(v)
			b = b[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Mode = int32(v)
			b = b[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Size = int32(v)
			b = b[m:]
		case num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Color = uint32(v)
			b = b[m:]
		case num == 6 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Uhash = v
			b = b[m:]
		case num == 7 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Text = v
			b = b[m:]
		case num == 8 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Date = int64(v)
			b = b[m:]
		case num == 9 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Weight = int32(v)
			b = b[m:]
		case num == 11 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Pool = int32(v)
			b = b[m:]
		case num == 12 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.DMID = v
			b = b[m:]
		case num == 13 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			el.Attr = int32(v)
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return el, protowire.ParseError(m)
			}
			b = b[m:]
		}
	}
	return el, nil
}

// FetchDanmaku downloads and decodes all 6-minute protobuf danmaku segments for cid.
func FetchDanmaku(ctx context.Context, client *bilibili.Client, cid int64, durationSec int) ([]DanmakuElem, error) {
	if cid == 0 {
		return nil, nil
	}
	parts := 1
	if durationSec > 0 {
		parts = max(1, int(math.Ceil(float64(durationSec)/360.0)))
	}
	var all []DanmakuElem
	for idx := 1; idx <= parts; idx++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		signedURL, err := client.SignWBIURL(ctx, "https://api.bilibili.com/x/v2/dm/wbi/web/seg.so", map[string]string{
			"type":          "1",
			"oid":           strconv.FormatInt(cid, 10),
			"segment_index": strconv.Itoa(idx),
		})
		if err != nil {
			return nil, err
		}
		raw, err := client.GetBytes(ctx, signedURL)
		if err != nil {
			continue
		}
		seg, err := DecodeDanmakuSegment(raw)
		if err == nil {
			all = append(all, seg...)
		}
	}
	return all, nil
}

// DanmakuFileName builds the target danmaku file path honoring suffix mode.
func DanmakuFileName(dir, baseName, format, suffixMode, customSuffix string) string {
	ext := strings.ToLower(format)
	if ext == "" {
		ext = "xml"
	}
	switch suffixMode {
	case "none":
		return filepath.Join(dir, fmt.Sprintf("%s.%s", baseName, ext))
	case "custom":
		clean := strings.Trim(naming.SanitizeComponent(customSuffix), " .")
		for strings.Contains(clean, "..") {
			clean = strings.ReplaceAll(clean, "..", ".")
		}
		if clean != "" {
			return filepath.Join(dir, fmt.Sprintf("%s.%s.%s", baseName, clean, ext))
		}
		return filepath.Join(dir, fmt.Sprintf("%s.%s", baseName, ext))
	default:
		return filepath.Join(dir, fmt.Sprintf("%s.弹幕.%s", baseName, ext))
	}
}

// SaveDanmaku writes danmaku in XML, JSON, or ASS format and returns the written file path.
func SaveDanmaku(dir, baseName string, cid int64, elems []DanmakuElem, format, suffixMode, customSuffix string, style config.DanmakuStyle) (string, error) {
	if len(elems) == 0 {
		return "", nil
	}
	outPath := DanmakuFileName(dir, baseName, format, suffixMode, customSuffix)
	var content []byte
	var err error
	switch strings.ToLower(format) {
	case "json":
		content, err = json.MarshalIndent(elems, "", "  ")
	case "ass":
		content = []byte(FormatDanmakuASS(elems, style))
	default:
		content = []byte(FormatDanmakuXML(cid, elems))
	}
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return outPath, os.WriteFile(outPath, content, 0o644)
}

func escapeXMLText(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		case '"':
			sb.WriteString("&quot;")
		case '\'':
			sb.WriteString("&apos;")
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// FormatDanmakuXML renders Bilibili standard XML danmaku.
func FormatDanmakuXML(cid int64, elems []DanmakuElem) string {
	var sb strings.Builder
	sb.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<i>\n")
	sb.WriteString("    <chatserver>chat.bilibili.com</chatserver>\n")
	fmt.Fprintf(&sb, "    <chatid>%d</chatid>\n", cid)
	sb.WriteString("    <mission>0</mission>\n    <maxlimit>1500</maxlimit>\n    <state>0</state>\n    <real_name>0</real_name>\n    <source>k-v</source>\n")
	for _, e := range elems {
		mode := e.Mode
		if mode == 0 {
			mode = 1
		}
		size := e.Size
		if size == 0 {
			size = 25
		}
		color := e.Color
		if color == 0 {
			color = 16777215
		}
		uhash := e.Uhash
		if uhash == "" {
			uhash = "0"
		}
		dmid := e.DMID
		if dmid == "" {
			dmid = strconv.FormatInt(e.ID, 10)
		}
		fmt.Fprintf(&sb, "    <d p=\"%.5f,%d,%d,%d,%d,0,%s,%s\">%s</d>\n",
			float64(e.Stime)/1000.0, mode, size, color, e.Date, uhash, dmid, escapeXMLText(e.Text))
	}
	sb.WriteString("</i>\n")
	return sb.String()
}

type scrollTrack struct {
	lastStime    int
	lastWidth    int
	lastSpeed    float64
	lastDuration int
}

// FormatDanmakuASS converts danmaku to ASS with scroll/static track collision avoidance.
func FormatDanmakuASS(elems []DanmakuElem, style config.DanmakuStyle) string {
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
	if style.DisplayArea <= 0 {
		style.DisplayArea = 60
	}
	if style.Opacity <= 0 {
		style.Opacity = 80
	}
	if style.ScrollDuration <= 0 {
		style.ScrollDuration = 10
	}
	if style.StaticDuration <= 0 {
		style.StaticDuration = 5
	}
	if style.MinimumGap <= 0 {
		style.MinimumGap = 100
	}

	sorted := append([]DanmakuElem(nil), elems...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Stime < sorted[j].Stime })

	alpha := int((1.0 - float64(style.Opacity)/100.0) * 255.0)
	alpha = max(0, min(255, alpha))
	alphaHex := fmt.Sprintf("%02X", alpha)
	boolBit := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}

	var sb strings.Builder
	sb.WriteString("[Script Info]\n")
	sb.WriteString("ScriptType: v4.00+\n")
	sb.WriteString("WrapStyle: 2\n")
	sb.WriteString("Collisions: Normal\n")
	sb.WriteString("ScaledBorderAndShadow: yes\n")
	fmt.Fprintf(&sb, "Aspect Ratio: %d:%d\n", style.Width, style.Height)
	sb.WriteString("YCbCr Matrix: TV.601\n")
	fmt.Fprintf(&sb, "PlayResX: %d\nPlayResY: %d\n\n", style.Width, style.Height)

	sb.WriteString("[V4+ Styles]\n")
	sb.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	fmt.Fprintf(&sb, "Style: Default,%s,%d,&H%sFFFFFF,&H%s0000FF,&H%s000000,&H%s000000,%d,%d,%d,%d,100,100,0,0,1,%.1f,%.1f,7,0,0,0,1\n\n",
		style.FontName, style.FontSize, alphaHex, alphaHex, alphaHex, alphaHex,
		boolBit(style.Bold), boolBit(style.Italic), boolBit(style.Underline), boolBit(style.Strike),
		style.Border, style.Shadow)

	sb.WriteString("[Events]\n")
	sb.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")

	lineHeight := style.FontSize + 8
	maxRows := max(1, int(float64(style.Height)*(float64(style.DisplayArea)/100.0))/lineHeight)
	scrollTracks := make([]scrollTrack, maxRows)
	for i := range scrollTracks {
		scrollTracks[i].lastStime = -1
	}
	topTracks := make([]int, maxRows)
	bottomTracks := make([]int, maxRows)

	scrollDurMS := int(style.ScrollDuration * 1000)
	staticDurMS := int(style.StaticDuration * 1000)

	for _, e := range sorted {
		mode := e.Mode
		if mode != 1 && mode != 2 && mode != 3 && mode != 4 && mode != 5 {
			continue
		}
		stime := int(e.Stime)
		textW := estimateTextWidth(e.Text, style.FontSize)

		var dur int
		var styleTag string

		switch mode {
		case 1, 2, 3:
			dur = scrollDurMS
			speed := float64(style.Width+textW) / float64(dur)
			row := -1
			for r := 0; r < maxRows; r++ {
				tr := &scrollTracks[r]
				if tr.lastStime == -1 {
					row = r
					break
				}
				cond1 := float64(stime) >= float64(tr.lastStime)+float64(tr.lastWidth+style.MinimumGap)/tr.lastSpeed
				cond2 := float64(stime) >= float64(tr.lastStime+tr.lastDuration)-float64(style.Width-style.MinimumGap)/speed
				if cond1 && cond2 {
					row = r
					break
				}
			}
			if row < 0 {
				continue
			}
			scrollTracks[row] = scrollTrack{lastStime: stime, lastWidth: textW, lastSpeed: speed, lastDuration: dur}
			y := row * lineHeight
			styleTag = fmt.Sprintf(`\move(%d,%d,-%d,%d)`, style.Width, y, textW, y)

		case 5: // top static
			dur = staticDurMS
			row := -1
			for r := 0; r < maxRows; r++ {
				if stime >= topTracks[r] {
					row = r
					break
				}
			}
			if row < 0 {
				continue
			}
			topTracks[row] = stime + dur
			styleTag = fmt.Sprintf(`\an8\pos(%d,%d)`, style.Width/2, row*lineHeight)

		case 4: // bottom static
			dur = staticDurMS
			row := -1
			for r := 0; r < maxRows; r++ {
				if stime >= bottomTracks[r] {
					row = r
					break
				}
			}
			if row < 0 {
				continue
			}
			bottomTracks[row] = stime + dur
			styleTag = fmt.Sprintf(`\an2\pos(%d,%d)`, style.Width/2, style.Height-row*lineHeight)
		}

		colorTag := ""
		if e.Color != 0 && e.Color != 16777215 {
			bgr := ((e.Color & 0xFF) << 16) | (e.Color & 0xFF00) | ((e.Color >> 16) & 0xFF)
			colorTag = fmt.Sprintf(`\c&H%06X&`, bgr)
		}
		cleanText := strings.NewReplacer("\r\n", `\N`, "\n", `\N`, "{", `\{`, "}", `\}`).Replace(e.Text)
		fmt.Fprintf(&sb, "Dialogue: 0,%s,%s,Default,,0,0,0,,{%s%s}%s\n",
			FormatASSTimeMS(stime), FormatASSTimeMS(stime+dur), styleTag, colorTag, cleanText)
	}
	return sb.String()
}

func estimateTextWidth(s string, fontSize int) int {
	// CJK runes ~1.0*fontSize, ASCII ~0.55*fontSize.
	var total float64
	for _, r := range s {
		if r < utf8.RuneSelf {
			total += float64(fontSize) * 0.55
		} else {
			total += float64(fontSize)
		}
	}
	return max(fontSize, int(math.Ceil(total)))
}

// FormatASSTimeMS formats milliseconds into ASS H:MM:SS.CC timestamp.
func FormatASSTimeMS(ms int) string {
	if ms < 0 {
		ms = 0
	}
	h := ms / 3600000
	ms %= 3600000
	m := ms / 60000
	ms %= 60000
	s := ms / 1000
	cs := min(99, (ms%1000)/10)
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}
