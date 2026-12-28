package ffmpeg

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
)

func TestBuildMergeArgsMKVWithHEVCAndTracks(t *testing.T) {
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.jpg")
	sub := filepath.Join(dir, "zh.ass")
	dm := filepath.Join(dir, "dm.ass")
	chap := filepath.Join(dir, "chapter.txt")
	for _, f := range []string{cover, sub, dm, chap} {
		_ = os.WriteFile(f, []byte("x"), 0o644)
	}

	args, _, err := BuildMergeArgs(MergeOptions{
		WorkDir:      dir,
		VideoInput:   "v.m4s",
		AudioInput:   "a.m4s",
		OutputFile:   "out.mkv",
		VideoCodecID: bilibili.VideoCodecHEVC,
		CoverFile:    cover,
		ChapterFile:  chap,
		Subtitles: []additional.SubtitleTrackInfo{
			{File: dm, Title: "弹幕", Language: "chi", Kind: "danmaku"},
			{File: sub, Title: "中文", Language: "chi", Kind: "subtitle"},
		},
	})
	if err != nil {
		t.Fatalf("BuildMergeArgs error: %v", err)
	}
	// Must contain -strict unofficial, -tag:v:0 hvc1, -attach, -map_chapters, and subtitle placed at index 0 as default.
	for _, must := range []string{"-strict", "unofficial", "-tag:v:0", "hvc1", "-attach", "-map_chapters", "-disposition:s:0", "default", "-disposition:s:1", "0"} {
		if !slices.Contains(args, must) {
			t.Fatalf("missing %q in args: %v", must, args)
		}
	}
}

func TestBuildRemuxAndMP3Args(t *testing.T) {
	remux := BuildRemuxAudioArgs("in.flac", "out.flac", "flac")
	if !slices.Contains(remux, "+faststart") || !slices.Contains(remux, "flac") {
		t.Fatalf("unexpected remux args: %v", remux)
	}
	mp3 := BuildM4AToMP3Args("in.m4a", "out.mp3")
	if !slices.Contains(mp3, "libmp3lame") {
		t.Fatalf("unexpected mp3 args: %v", mp3)
	}
}
