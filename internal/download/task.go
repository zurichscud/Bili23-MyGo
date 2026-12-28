package download

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/store"
)

// Status represents the lifecycle state of a download task.
type Status int

const (
	StatusQueued               Status = 0
	StatusParsing              Status = 1
	StatusDownloading          Status = 2
	StatusPaused               Status = 3
	StatusCompleted            Status = 4
	StatusFFmpegQueued         Status = 5
	StatusMerging              Status = 6
	StatusConverting           Status = 7
	StatusAdditionalProcessing Status = 8
	StatusFailed               Status = 100
	StatusFFmpegFailed         Status = 101
)

func (s Status) Label() string {
	switch s {
	case StatusQueued:
		return "排队中"
	case StatusParsing:
		return "解析流中"
	case StatusDownloading:
		return "下载中"
	case StatusPaused:
		return "已暂停"
	case StatusCompleted:
		return "已完成"
	case StatusFFmpegQueued:
		return "等待混流"
	case StatusMerging:
		return "混流中"
	case StatusConverting:
		return "转码中"
	case StatusAdditionalProcessing:
		return "处理附加项"
	case StatusFailed:
		return "下载失败"
	case StatusFFmpegFailed:
		return "混流失败"
	default:
		return "未知"
	}
}

func (s Status) IsActiveDownload() bool {
	return s == StatusParsing || s == StatusDownloading || s == StatusAdditionalProcessing
}

func (s Status) IsActiveMerge() bool {
	return s == StatusMerging || s == StatusConverting
}

// DownloadType bitflags control which media & additional components a task downloads.
type DownloadType uint32

const (
	TypeVideo    DownloadType = 1 << 0
	TypeAudio    DownloadType = 1 << 1
	TypeDanmaku  DownloadType = 1 << 2
	TypeSubtitle DownloadType = 1 << 3
	TypeCover    DownloadType = 1 << 4
	TypeMetadata DownloadType = 1 << 5
	TypeChapter  DownloadType = 1 << 6
)

func (t DownloadType) Has(flag DownloadType) bool {
	return t&flag != 0
}

// TaskOptions freezes user choices at the moment a task is created.
type TaskOptions struct {
	Types                  DownloadType `json:"types"`
	VideoQualityID         int          `json:"videoQualityId"`
	AudioQualityID         int          `json:"audioQualityId"`
	VideoCodecID           int          `json:"videoCodecId"`
	VideoContainer         string       `json:"videoContainer"` // "mp4" or "mkv"
	MergeVideoAudio        bool         `json:"mergeVideoAudio"`
	KeepOriginalFiles      bool         `json:"keepOriginalFiles"`
	M4AToMP3               bool         `json:"m4aToMp3"`
	DanmakuType            string       `json:"danmakuType"`
	DanmakuSuffixMode      string       `json:"danmakuSuffixMode"`
	CustomDanmakuSuffix    string       `json:"customDanmakuSuffix"`
	EmbedDanmaku           bool         `json:"embedDanmaku"`
	DeleteDanmakuAfter     bool         `json:"deleteDanmakuAfter"`
	SubtitleType           string       `json:"subtitleType"`
	SubtitleFilterEnabled  bool         `json:"subtitleFilterEnabled"`
	SubtitleLanguages      []string     `json:"subtitleLanguages,omitempty"`
	EmbedSubtitle          bool         `json:"embedSubtitle"`
	DeleteSubtitleAfter    bool         `json:"deleteSubtitleAfter"`
	CoverType              string       `json:"coverType"`
	AttachCover            bool         `json:"attachCover"`
	DeleteCoverAfterAttach bool         `json:"deleteCoverAfterAttach"`
	MetadataType           string       `json:"metadataType"`
	NamingRule             string       `json:"namingRule"`
	DownloadPath           string       `json:"downloadPath"`
	AsSingleVideo          bool         `json:"asSingleVideo"`
}

// OptionsFromConfig creates default TaskOptions from current application settings.
func OptionsFromConfig(cfg config.Config) TaskOptions {
	var dt DownloadType = TypeVideo | TypeAudio
	if cfg.DownloadDanmaku {
		dt |= TypeDanmaku
	}
	if cfg.DownloadSubtitle {
		dt |= TypeSubtitle
	}
	if cfg.DownloadCover {
		dt |= TypeCover
	}
	if cfg.DownloadMetadata {
		dt |= TypeMetadata
	}
	if cfg.DownloadChapter {
		dt |= TypeChapter
	}
	return TaskOptions{
		Types:                  dt,
		VideoQualityID:         cfg.DefaultVideoQuality,
		AudioQualityID:         cfg.DefaultAudioQuality,
		VideoCodecID:           cfg.DefaultVideoCodec,
		VideoContainer:         cfg.VideoContainer,
		MergeVideoAudio:        cfg.MergeVideoAudio,
		KeepOriginalFiles:      cfg.KeepOriginalFiles,
		M4AToMP3:               cfg.M4AToMP3,
		DanmakuType:            cfg.DanmakuType,
		DanmakuSuffixMode:      cfg.DanmakuSuffixMode,
		CustomDanmakuSuffix:    cfg.CustomDanmakuSuffix,
		EmbedDanmaku:           cfg.EmbedDanmaku,
		DeleteDanmakuAfter:     cfg.DeleteDanmakuAfter,
		SubtitleType:           cfg.SubtitleType,
		SubtitleFilterEnabled:  cfg.SubtitleFilterEnabled,
		SubtitleLanguages:      append([]string(nil), cfg.SubtitleLanguages...),
		EmbedSubtitle:          cfg.EmbedSubtitle,
		DeleteSubtitleAfter:    cfg.DeleteSubtitleAfter,
		CoverType:              cfg.CoverType,
		AttachCover:            cfg.AttachCover,
		DeleteCoverAfterAttach: cfg.DeleteCoverAfterAttach,
		MetadataType:           cfg.MetadataType,
		DownloadPath:           cfg.DownloadPath,
	}
}

// FileProgress tracks resumable chunk offsets for one temp stream file inside a Task.
type FileProgress struct {
	Key          string          `json:"key"`
	TempName     string          `json:"tempName"`
	Ext          string          `json:"ext"`
	URLs         []string        `json:"-"`
	ResolvedURL  string          `json:"-"`
	FileSize     int64           `json:"fileSize"`
	ChunkSize    int64           `json:"chunkSize"`
	TotalChunks  int             `json:"totalChunks"`
	ChunkOffsets map[int]int64   `json:"chunkOffsets"`
	Completed    bool            `json:"completed"`
	ETagMD5      string          `json:"etagMd5,omitempty"`
	MD5Failures  int             `json:"md5Failures,omitempty"`
}

// Task represents a persisted and live download item.
type Task struct {
	ID              string                         `json:"id"`
	HashID          string                         `json:"hashId"`
	Title           string                         `json:"title"`
	Episode         *bilibili.Episode              `json:"episode"`
	Options         TaskOptions                    `json:"options"`
	Number          string                         `json:"number"`
	DownloadDir     string                         `json:"downloadDir"`
	RelFolder       string                         `json:"relFolder"`
	BaseName        string                         `json:"baseName"`
	OutputPath      string                         `json:"outputPath"`
	FinalFiles          []string                       `json:"finalFiles,omitempty"`
	AdditionalFiles     []string                       `json:"additionalFiles,omitempty"`
	SubtitleTracks      []additional.SubtitleTrackInfo `json:"subtitleTracks,omitempty"`
	DownloadedSubtitles []additional.SubtitleTrackInfo `json:"downloadedSubtitles,omitempty"`
	CoverFile           string                         `json:"coverFile,omitempty"`
	ChapterFile         string                         `json:"chapterFile,omitempty"`

	Status          Status             `json:"status"`
	StatusText      string             `json:"statusText"`
	ErrorMsg        string             `json:"errorMsg,omitempty"`
	Progress        int                `json:"progress"`
	TotalSize       int64              `json:"totalSize"`
	DownloadedSize  int64              `json:"downloadedSize"`
	SpeedBps        int64              `json:"-"`
	ETASec          int                `json:"-"`
	RetryCount      int                `json:"retryCount"`
	RetryCountdown  int                `json:"-"`
	RetryBaseline   int64              `json:"retryBaseline"`
	CreatedAt       int64              `json:"createdAt"`
	CompletedAt     int64              `json:"completedAt,omitempty"`

	MediaType       bilibili.MediaType      `json:"mediaType"`
	ActualQualityID int                     `json:"actualQualityId"`
	ActualAudioID   int                     `json:"actualAudioId"`
	ActualCodecID   int                     `json:"actualCodecId"`
	CodecFallback   bool                    `json:"codecFallback"`
	VideoPartsCount int                     `json:"videoPartsCount"`
	VideoExt        string                  `json:"videoExt"`
	AudioExt        string                  `json:"audioExt"`
	FileQueue       []string                `json:"fileQueue"`
	Files           map[string]*FileProgress `json:"files"`
	TempFiles       []string                `json:"tempFiles,omitempty"`

	// Runtime-only cancellation handle (protected by Manager.mu)
	gen    int64  `json:"-"`
	cancel func() `json:"-"`
}

// TargetDir returns the full directory where this task's files are written.
func (t *Task) TargetDir() string {
	if t.RelFolder == "" {
		return t.DownloadDir
	}
	return filepath.Join(t.DownloadDir, t.RelFolder)
}

// CloneSnapshot returns a value copy safe to read from the UI thread without locks.
func (t *Task) CloneSnapshot() Task {
	cp := *t
	cp.FinalFiles = append([]string(nil), t.FinalFiles...)
	cp.AdditionalFiles = append([]string(nil), t.AdditionalFiles...)
	cp.SubtitleTracks = append([]additional.SubtitleTrackInfo(nil), t.SubtitleTracks...)
	cp.DownloadedSubtitles = append([]additional.SubtitleTrackInfo(nil), t.DownloadedSubtitles...)
	cp.FileQueue = append([]string(nil), t.FileQueue...)
	cp.TempFiles = append([]string(nil), t.TempFiles...)
	if t.Episode != nil {
		ep := *t.Episode
		cp.Episode = &ep
	}
	return cp
}

// DiscoverSubtitles returns all existing downloaded subtitle files associated with t,
// checking recorded DownloadedSubtitles, AdditionalFiles, and sibling "<BaseName>.字幕.*" files on disk.
func DiscoverSubtitles(t *Task) []additional.SubtitleTrackInfo {
	if t == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []additional.SubtitleTrackInfo
	add := func(tr additional.SubtitleTrackInfo) {
		if tr.File == "" {
			return
		}
		clean := filepath.Clean(tr.File)
		if seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err != nil || info.IsDir() {
			return
		}
		seen[clean] = true
		if tr.Title == "" {
			tr.Title = inferSubtitleTitle(clean)
		}
		if tr.Kind == "" {
			tr.Kind = "subtitle"
		}
		tr.File = clean
		out = append(out, tr)
	}

	for _, tr := range t.DownloadedSubtitles {
		if tr.Kind == "" || tr.Kind == "subtitle" {
			add(tr)
		}
	}
	for _, tr := range t.SubtitleTracks {
		if tr.Kind == "subtitle" {
			add(tr)
		}
	}
	for _, f := range t.AdditionalFiles {
		if isSubtitleFilePath(f) {
			add(additional.SubtitleTrackInfo{
				File:  f,
				Title: inferSubtitleTitle(f),
				Kind:  "subtitle",
			})
		}
	}
	if dir := t.TargetDir(); dir != "" && t.BaseName != "" {
		prefix := t.BaseName + ".字幕."
		if entries, err := os.ReadDir(dir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				name := ent.Name()
				if strings.HasPrefix(name, prefix) && isSubtitleFilePath(name) {
					full := filepath.Join(dir, name)
					add(additional.SubtitleTrackInfo{
						File:  full,
						Title: inferSubtitleTitle(full),
						Kind:  "subtitle",
					})
				}
			}
		}
	}
	return out
}

func isSubtitleFilePath(path string) bool {
	base := filepath.Base(path)
	lowBase := strings.ToLower(base)
	if strings.Contains(base, ".弹幕.") || strings.Contains(lowBase, "_danmaku.") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(base))
	if strings.Contains(base, ".字幕.") {
		switch ext {
		case ".srt", ".ass", ".ssa", ".lrc", ".txt", ".json", ".vtt":
			return true
		}
		return false
	}
	switch ext {
	case ".srt", ".vtt", ".lrc":
		return true
	}
	return false
}

func inferSubtitleTitle(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if idx := strings.Index(stem, ".字幕."); idx >= 0 {
		lan := stem[idx+len(".字幕."):]
		if lan != "" {
			return lan + " (" + strings.ToUpper(strings.TrimPrefix(ext, ".")) + ")"
		}
	}
	return base
}

// Badges returns display tag labels (quality, codec, audio, container, additional items).
func (t *Task) Badges() []string {
	var out []string
	if t.Options.Types.Has(TypeVideo) {
		qid := t.ActualQualityID
		if qid == 0 {
			qid = t.Options.VideoQualityID
		}
		out = append(out, bilibili.VideoQualityShort(qid))
		cid := t.ActualCodecID
		if cid == 0 {
			cid = t.Options.VideoCodecID
		}
		if cid != 0 && cid != bilibili.VideoCodecAuto {
			out = append(out, bilibili.VideoCodecShort(cid))
		}
	}
	if t.Options.Types.Has(TypeAudio) {
		aid := t.ActualAudioID
		if aid == 0 {
			aid = t.Options.AudioQualityID
		}
		if aid != 0 {
			out = append(out, bilibili.AudioQualityShort(aid))
		}
	}
	if t.Options.Types.Has(TypeVideo) {
		out = append(out, strings.ToUpper(t.Options.VideoContainer))
	} else if t.Options.Types.Has(TypeAudio) {
		if t.Options.M4AToMP3 {
			out = append(out, "MP3")
		} else if t.AudioExt != "" {
			out = append(out, strings.ToUpper(t.AudioExt))
		}
	}
	if t.Options.Types.Has(TypeDanmaku) {
		out = append(out, "弹幕")
	}
	if t.Options.Types.Has(TypeSubtitle) {
		out = append(out, "字幕")
	}
	if t.Options.Types.Has(TypeCover) {
		out = append(out, "封面")
	}
	if t.Options.Types.Has(TypeChapter) {
		out = append(out, "章节")
	}
	if t.Options.Types.Has(TypeMetadata) {
		out = append(out, "NFO")
	}
	return out
}

// MarkDownloadedEpisodes tags episodes in a ParseResult that already exist in download history.
func MarkDownloadedEpisodes(st *store.Store, episodes []*bilibili.Episode, enabled bool) {
	if !enabled || st == nil {
		return
	}
	for _, ep := range episodes {
		ep.InDownloadHistory = false
		if ep.Attribute.Has(bilibili.AttrNeedParse) {
			if ep.BVID != "" && ep.Attribute.Has(bilibili.AttrVideo) && !ep.Attribute.Has(bilibili.AttrBangumi) && !ep.Attribute.Has(bilibili.AttrCheese) {
				cnt := st.PartCountByBVID(ep.BVID)
				if cnt > 0 && (ep.PageCount == 0 || cnt >= ep.PageCount) {
					ep.InDownloadHistory = true
				}
			}
			continue
		}
		if !ep.IsIdentifiable() {
			continue
		}
		if st.HasHashID(ep.CalcHashID("")) {
			ep.InDownloadHistory = true
		}
	}
}

var renameMu sync.Mutex

// SafeRename renames src to desiredDst respecting overwrite vs auto-rename conflict resolution.
func SafeRename(src, desiredDst string, mode config.FileConflictResolution) (string, error) {
	renameMu.Lock()
	defer renameMu.Unlock()

	dst := desiredDst
	if _, err := os.Stat(dst); err == nil {
		if mode == config.ConflictOverwrite {
			_ = os.Remove(dst)
		} else {
			ext := filepath.Ext(desiredDst)
			stem := strings.TrimSuffix(desiredDst, ext)
			for n := 1; n < 10000; n++ {
				cand := fmt.Sprintf("%s (%d)%s", stem, n, ext)
				if _, serr := os.Stat(cand); os.IsNotExist(serr) {
					dst = cand
					break
				}
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(src, dst); err != nil {
		return "", err
	}
	return dst, nil
}
