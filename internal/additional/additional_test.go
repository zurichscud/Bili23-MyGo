package additional

import (
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
)

func buildTestDanmakuSegment() []byte {
	var elem []byte
	elem = protowire.AppendTag(elem, 1, protowire.VarintType)
	elem = protowire.AppendVarint(elem, 99999)
	elem = protowire.AppendTag(elem, 2, protowire.VarintType)
	elem = protowire.AppendVarint(elem, 12500) // 12.5s
	elem = protowire.AppendTag(elem, 3, protowire.VarintType)
	elem = protowire.AppendVarint(elem, 1) // scroll
	elem = protowire.AppendTag(elem, 4, protowire.VarintType)
	elem = protowire.AppendVarint(elem, 25)
	elem = protowire.AppendTag(elem, 5, protowire.VarintType)
	elem = protowire.AppendVarint(elem, 0xFF0000) // red
	elem = protowire.AppendTag(elem, 6, protowire.BytesType)
	elem = protowire.AppendString(elem, "abcd1234")
	elem = protowire.AppendTag(elem, 7, protowire.BytesType)
	elem = protowire.AppendString(elem, "前方高能 <test> & 弹幕")
	elem = protowire.AppendTag(elem, 8, protowire.VarintType)
	elem = protowire.AppendVarint(elem, 1700000000)

	var msg []byte
	msg = protowire.AppendTag(msg, 1, protowire.BytesType)
	msg = protowire.AppendBytes(msg, elem)
	return msg
}

func TestDanmakuDecodeAndFormats(t *testing.T) {
	elems, err := DecodeDanmakuSegment(buildTestDanmakuSegment())
	if err != nil {
		t.Fatalf("DecodeDanmakuSegment error: %v", err)
	}
	if len(elems) != 1 || elems[0].Stime != 12500 || elems[0].Color != 0xFF0000 {
		t.Fatalf("unexpected decoded elems: %+v", elems)
	}

	xmlOut := FormatDanmakuXML(12345, elems)
	if !strings.Contains(xmlOut, "<chatid>12345</chatid>") || !strings.Contains(xmlOut, "&lt;test&gt; &amp; 弹幕") {
		t.Fatalf("unexpected XML output:\n%s", xmlOut)
	}

	assOut := FormatDanmakuASS(elems, config.Default().DanmakuStyle)
	// Red RGB 0xFF0000 converts to BGR 0x0000FF in ASS
	if !strings.Contains(assOut, `\c&H0000FF&`) || !strings.Contains(assOut, `\move(`) {
		t.Fatalf("unexpected ASS output:\n%s", assOut)
	}
}

func TestSubtitlesAndChaptersAndNFO(t *testing.T) {
	cues := []SubtitleCue{
		{From: 1.5, To: 4.25, Content: "你好，B站"},
		{From: 65.0, To: 68.5, Content: "第二句字幕"},
	}
	if srt := FormatSubtitlesSRT(cues); !strings.Contains(srt, "00:00:01,500 --> 00:00:04,250") {
		t.Fatalf("unexpected SRT:\n%s", srt)
	}
	if lrc := FormatSubtitlesLRC(cues); !strings.Contains(lrc, "[01:05.00]第二句字幕") {
		t.Fatalf("unexpected LRC:\n%s", lrc)
	}
	if ass := FormatSubtitlesASS(cues, config.Default().SubtitleStyle); !strings.Contains(ass, "Dialogue: 0,0:00:01.50,0:00:04.25") {
		t.Fatalf("unexpected ASS:\n%s", ass)
	}
	if MapISOLanguage("ai-zh") != "chi" || MapISOLanguage("en-US") != "eng" {
		t.Fatalf("unexpected ISO lang mapping")
	}

	dir := t.TempDir()
	chapFile, err := WriteChaptersMetadata(dir, "t1", []ViewPoint{{From: 0, To: 30, Content: "OP=开场#1"}}, 120)
	if err != nil || chapFile == "" {
		t.Fatalf("WriteChaptersMetadata error: %v", err)
	}
	raw, _ := os.ReadFile(chapFile)
	if !strings.Contains(string(raw), `title=OP\=开场\#1`) {
		t.Fatalf("chapter escaping failed:\n%s", string(raw))
	}

	ep := &bilibili.Episode{
		Attribute:   bilibili.AttrVideo,
		BVID:        "BV1xx411c7mD",
		Title:       "测试视频 <1>",
		Description: "简介",
		Duration:    125,
		PubTime:     1700000000,
		Uploader:    "UP主",
		UploaderUID: 99,
		Tags:        []string{"科技", "Go"},
	}
	nfo := FormatMovieNFO(ep)
	if !strings.Contains(nfo, "<uniqueid type=\"bvid\">BV1xx411c7mD</uniqueid>") || !strings.Contains(nfo, "<runtime>3</runtime>") {
		t.Fatalf("unexpected movie NFO:\n%s", nfo)
	}
}

func TestParseSubtitleFormats(t *testing.T) {
	cues := []SubtitleCue{
		{From: 1.5, To: 4.25, Content: "你好，B站"},
		{From: 65.0, To: 68.5, Content: "第二句字幕"},
	}

	// SRT round-trip
	srtCues, err := ParseSubtitleContent("srt", FormatSubtitlesSRT(cues))
	if err != nil || len(srtCues) != 2 || srtCues[0].Content != "你好，B站" || FormatCueTimestamp(srtCues[1].From) != "01:05" {
		t.Fatalf("SRT parse failed: err=%v cues=%+v", err, srtCues)
	}

	// LRC round-trip
	lrcCues, err := ParseSubtitleContent("lrc", FormatSubtitlesLRC(cues))
	if err != nil || len(lrcCues) != 2 || lrcCues[1].Content != "第二句字幕" {
		t.Fatalf("LRC parse failed: err=%v cues=%+v", err, lrcCues)
	}

	// ASS round-trip with override tag stripping
	assRaw := FormatSubtitlesASS([]SubtitleCue{{From: 2.0, To: 5.0, Content: "第一行\n第二行"}}, config.Default().SubtitleStyle)
	assRaw = strings.Replace(assRaw, "第一行", `{\an8}第一行`, 1)
	assCues, err := ParseSubtitleContent("ass", assRaw)
	if err != nil || len(assCues) != 1 || assCues[0].Content != "第一行\n第二行" {
		t.Fatalf("ASS parse failed: err=%v cues=%+v", err, assCues)
	}

	// JSON round-trip
	jsonRaw := `{"body":[{"from":3.2,"to":6.0,"content":"JSON 字幕"}]}`
	jsonCues, err := ParseSubtitleContent("json", jsonRaw)
	if err != nil || len(jsonCues) != 1 || jsonCues[0].Content != "JSON 字幕" {
		t.Fatalf("JSON parse failed: err=%v cues=%+v", err, jsonCues)
	}

	// TXT plain lines + file read
	dir := t.TempDir()
	txtPath := dir + "/sample.字幕.zh-CN.txt"
	_ = os.WriteFile(txtPath, []byte(FormatSubtitlesTXT(cues)), 0o644)
	txtCues, raw, err := ParseSubtitleFile(txtPath)
	if err != nil || len(txtCues) != 2 || !strings.Contains(raw, "你好，B站") {
		t.Fatalf("TXT ParseSubtitleFile failed: err=%v cues=%+v", err, txtCues)
	}
	if plain := FormatSubtitlePlainText(txtCues); plain != "你好，B站\n第二句字幕" {
		t.Fatalf("FormatSubtitlePlainText = %q", plain)
	}
}
