package ffmpeg

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
)

// FindExecutable discovers FFmpeg from custom path, bundled directory, or system PATH.
func FindExecutable(customPath string) (string, error) {
	if strings.TrimSpace(customPath) != "" {
		if info, err := os.Stat(customPath); err == nil && !info.IsDir() {
			return customPath, nil
		}
	}
	exeName := "ffmpeg"
	if runtime.GOOS == "windows" {
		exeName = "ffmpeg.exe"
	}
	if selfExe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(selfExe)
		for _, candidate := range []string{
			filepath.Join(exeDir, "bundle", exeName),
			filepath.Join(exeDir, "..", "Resources", exeName),
			filepath.Join(exeDir, "..", "Resources", "bundle", exeName),
		} {
			if info, serr := os.Stat(candidate); serr == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	if p, err := exec.LookPath(exeName); err == nil {
		return p, nil
	}
	// macOS Homebrew fallback paths when launched as .app without login PATH.
	for _, p := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("未找到 FFmpeg，请先安装 FFmpeg 或在设置中指定可执行文件路径")
}

// MergeOptions configures DASH/concat muxing with cover, chapters, and MKV ASS tracks.
type MergeOptions struct {
	WorkDir       string
	VideoInput    string
	AudioInput    string   // empty when concatting single-container FLV/MP4 parts
	ConcatList    []string // non-empty for multi-part FLV/MP4 concat
	OutputFile    string
	VideoCodecID  int
	CoverFile     string
	ChapterFile   string
	Subtitles     []additional.SubtitleTrackInfo
	DurationSec   float64
}

var coverMIMETypes = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".avif": "image/avif",
}

// BuildMergeArgs constructs the exact FFmpeg argument list matching Bili23-Downloader's FFmpegCommand.
func BuildMergeArgs(opts MergeOptions) ([]string, string, error) {
	var args []string
	var concatListFile string
	args = append(args, "-y")

	inputCount := 0
	audioMap := ""

	if len(opts.ConcatList) > 0 {
		concatListFile = filepath.Join(opts.WorkDir, fmt.Sprintf("concat_%d.txt", time.Now().UnixNano()))
		var sb strings.Builder
		for _, p := range opts.ConcatList {
			escaped := strings.ReplaceAll(p, "'", `'\''`)
			fmt.Fprintf(&sb, "file '%s'\n", escaped)
		}
		if err := os.WriteFile(concatListFile, []byte(sb.String()), 0o644); err != nil {
			return nil, "", err
		}
		args = append(args, "-f", "concat", "-safe", "0", "-i", concatListFile)
		inputCount = 1
		audioMap = "0:a?"
	} else {
		args = append(args, "-i", opts.VideoInput)
		inputCount = 1
		if opts.AudioInput != "" {
			args = append(args, "-i", opts.AudioInput)
			inputCount = 2
			audioMap = "1:a:0"
		}
	}

	isMKV := strings.HasSuffix(strings.ToLower(opts.OutputFile), ".mkv")
	hasCover := opts.CoverFile != "" && fileExists(opts.CoverFile)
	hasChapter := opts.ChapterFile != "" && fileExists(opts.ChapterFile)

	// Filter valid ASS subtitle/danmaku tracks (only embedded into MKV).
	var embedSubs []additional.SubtitleTrackInfo
	if isMKV && len(opts.Subtitles) > 0 {
		for _, s := range opts.Subtitles {
			if strings.HasSuffix(strings.ToLower(s.File), ".ass") && fileExists(s.File) {
				embedSubs = append(embedSubs, s)
			}
		}
		// Subtitles before danmaku; preserve relative order.
		sort.SliceStable(embedSubs, func(i, j int) bool {
			ki := 1
			if embedSubs[i].Kind == "subtitle" {
				ki = 0
			}
			kj := 1
			if embedSubs[j].Kind == "subtitle" {
				kj = 0
			}
			return ki < kj
		})
	}

	coverInputIdx := -1
	if hasCover && !isMKV {
		coverInputIdx = inputCount
		args = append(args, "-i", opts.CoverFile)
		inputCount++
	}

	chapterInputIdx := -1
	if hasChapter {
		chapterInputIdx = inputCount
		args = append(args, "-f", "ffmetadata", "-i", opts.ChapterFile)
		inputCount++
	}

	subInputStart := inputCount
	for _, s := range embedSubs {
		args = append(args, "-i", s.File)
		inputCount++
	}

	// Stream maps
	needExplicitMap := hasCover || len(embedSubs) > 0
	if needExplicitMap {
		args = append(args, "-map", "0:v:0")
		if audioMap != "" {
			args = append(args, "-map", audioMap)
		}
	}

	args = append(args, "-c:v", "copy", "-c:a", "copy", "-strict", "unofficial")

	// HEVC in MKV needs hvc1 tag to prevent dvh1 incompatibility.
	if isMKV && opts.VideoCodecID == bilibili.VideoCodecHEVC {
		args = append(args, "-tag:v:0", "hvc1")
	}

	// Cover art embedding
	if hasCover {
		if !isMKV {
			args = append(args, "-map", fmt.Sprintf("%d:v:0", coverInputIdx),
				"-c:v:1", "png", "-disposition:v:1", "attached_pic", "-pix_fmt:v:1", "rgba")
		} else {
			ext := strings.ToLower(filepath.Ext(opts.CoverFile))
			mime := coverMIMETypes[ext]
			if mime == "" {
				mime = "image/jpeg"
			}
			args = append(args, "-attach", opts.CoverFile,
				"-metadata:s:t:0", "mimetype="+mime,
				"-metadata:s:t:0", "filename=cover"+ext)
		}
	}

	// Chapters
	if chapterInputIdx >= 0 {
		args = append(args, "-map_chapters", strconv.Itoa(chapterInputIdx))
	}

	// MKV ASS subtitles & danmaku
	if len(embedSubs) > 0 {
		for idx, s := range embedSubs {
			args = append(args, "-map", fmt.Sprintf("%d:s:0", subInputStart+idx))
			if s.Title != "" {
				args = append(args, fmt.Sprintf("-metadata:s:s:%d", idx), "title="+s.Title)
			}
			if s.Language != "" {
				args = append(args, fmt.Sprintf("-metadata:s:s:%d", idx), "language="+s.Language)
			}
			disp := "0"
			if idx == 0 && s.Kind == "subtitle" {
				disp = "default"
			}
			args = append(args, fmt.Sprintf("-disposition:s:%d", idx), disp)
		}
		args = append(args, "-c:s", "copy")
	}

	args = append(args, opts.OutputFile)
	return args, concatListFile, nil
}

// BuildRemuxAudioArgs remuxes fragmented DASH fMP4 audio streams with +faststart.
func BuildRemuxAudioArgs(inputFile, outputFile, ext string) []string {
	muxer := "mp4"
	switch strings.ToLower(ext) {
	case "flac":
		muxer = "flac"
	case "ec3":
		muxer = "eac3"
	}
	return []string{
		"-y", "-i", inputFile,
		"-c", "copy", "-movflags", "+faststart", "-strict", "unofficial",
		"-f", muxer, outputFile,
	}
}

// BuildM4AToMP3Args converts M4A audio to VBR MP3 (libmp3lame -q:a 2).
func BuildM4AToMP3Args(inputFile, outputFile string) []string {
	return []string{
		"-y", "-i", inputFile,
		"-c:a", "libmp3lame", "-q:a", "2", outputFile,
	}
}

var durationRe = regexp.MustCompile(`Duration:\s*(\d+):(\d{2}):(\d{2})\.(\d+)`)

// Run executes FFmpeg with `-progress pipe:1 -nostats`, live progress callback, and a 300s stall watchdog.
func Run(ctx context.Context, ffmpegBin, workDir string, args []string, fallbackDuration float64, onProgress func(percent int)) error {
	fullArgs := append([]string{"-progress", "pipe:1", "-nostats"}, args...)
	cmd := exec.CommandContext(ctx, ffmpegBin, fullArgs...)
	cmd.Dir = workDir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 FFmpeg 失败: %w", err)
	}

	var mu sync.Mutex
	probedDuration := fallbackDuration
	lastActivity := time.Now()
	var stderrTail []string
	watchdogFired := false

	// Stall watchdog (300s no output)
	doneWatch := make(chan struct{})
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-doneWatch:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				mu.Lock()
				idle := time.Since(lastActivity)
				mu.Unlock()
				if idle >= 300*time.Second {
					mu.Lock()
					watchdogFired = true
					mu.Unlock()
					_ = cmd.Process.Kill()
					return
				}
			}
		}
	}()

	// Stderr reader: probes max Duration and keeps error tail.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for sc.Scan() {
			line := sc.Text()
			mu.Lock()
			lastActivity = time.Now()
			if m := durationRe.FindStringSubmatch(line); len(m) == 5 {
				h, _ := strconv.Atoi(m[1])
				minVal, _ := strconv.Atoi(m[2])
				sec, _ := strconv.Atoi(m[3])
				frac, _ := strconv.Atoi(m[4])
				div := 1.0
				for range len(m[4]) {
					div *= 10
				}
				dur := float64(h*3600+minVal*60+sec) + float64(frac)/div
				if dur > probedDuration {
					probedDuration = dur
				}
			}
			if len(stderrTail) >= 200 {
				stderrTail = stderrTail[1:]
			}
			stderrTail = append(stderrTail, line)
			mu.Unlock()
		}
	}()

	// Stdout reader: parses out_time_us= progress.
	lastPct := -1
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		mu.Lock()
		lastActivity = time.Now()
		dur := probedDuration
		mu.Unlock()

		if strings.HasPrefix(line, "out_time_us=") && dur > 0 {
			val := strings.TrimPrefix(line, "out_time_us=")
			if us, err := strconv.ParseInt(val, 10, 64); err == nil && us >= 0 {
				pct := int(float64(us) / 1_000_000.0 / dur * 100.0)
				pct = max(0, min(99, pct))
				if pct != lastPct {
					lastPct = pct
					if onProgress != nil {
						onProgress(pct)
					}
				}
			}
		}
	}

	wg.Wait()
	close(doneWatch)
	err = cmd.Wait()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	mu.Lock()
	wf := watchdogFired
	tail := strings.Join(stderrTail, "\n")
	mu.Unlock()
	if wf {
		return errors.New("FFmpeg 长时间无响应，已自动终止")
	}
	return classifyFFmpegError(tail, err)
}

func classifyFFmpegError(stderr string, rawErr error) error {
	switch {
	case strings.Contains(stderr, "No space left on device"):
		return errors.New("磁盘空间不足，FFmpeg 混流失败")
	case strings.Contains(stderr, "Permission denied"):
		return errors.New("目标目录没有写入权限，FFmpeg 混流失败")
	case strings.Contains(stderr, "Invalid data found when processing input"):
		return errors.New("下载的临时文件已损坏，FFmpeg 无法读取")
	case strings.Contains(stderr, "No such file or directory"):
		return errors.New("找不到待合并的临时文件")
	case strings.Contains(stderr, "Could not open file"):
		return errors.New("FFmpeg 无法打开输入文件")
	case strings.Contains(stderr, "Device or resource busy"):
		return errors.New("目标文件正被其他程序占用")
	case strings.Contains(stderr, "Could not create output file"):
		return errors.New("无法创建输出文件，请检查文件名或路径长度")
	default:
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		msg := rawErr.Error()
		if len(lines) > 0 && lines[len(lines)-1] != "" {
			msg = lines[len(lines)-1]
		}
		return fmt.Errorf("FFmpeg 执行失败: %s", msg)
	}
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
