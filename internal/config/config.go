package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
)

const (
	AppName    = "Bili23 MyGo"
	AppVersion = "1.0.0-mygo"
	DefaultUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/147.0.0.0 Safari/537.36 Edg/147.0.0.0"

	secretService = "Bili23 MyGo"
)

// ProxyMode controls how HTTP requests route through proxies.
type ProxyMode string

const (
	ProxyDisabled ProxyMode = "disabled"
	ProxySystem   ProxyMode = "system"
	ProxyManual   ProxyMode = "manual"
)

// DuplicateResolution controls how duplicate downloads are handled.
type DuplicateResolution string

const (
	DuplicateAsk  DuplicateResolution = "ask"
	DuplicateSkip DuplicateResolution = "skip"
	DuplicateKeep DuplicateResolution = "download"
)

// FileConflictResolution controls behavior when output file already exists.
type FileConflictResolution string

const (
	ConflictAutoRename FileConflictResolution = "auto_rename"
	ConflictOverwrite  FileConflictResolution = "overwrite"
)

// CDNServer defines a fallback or preferred Bilibili UPOS CDN host.
type CDNServer struct {
	Host     string `json:"host"`
	Provider string `json:"provider"`
}

// NamingRule defines a per-content-type output path template.
type NamingRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    int    `json:"type"` // ConventionType
	Rule    string `json:"rule"`
	Default bool   `json:"default"`
}

// DanmakuStyle configures ASS danmaku rendering and layout.
type DanmakuStyle struct {
	FontName       string  `json:"fontName"`
	FontSize       int     `json:"fontSize"`
	Bold           bool    `json:"bold"`
	Italic         bool    `json:"italic"`
	Underline      bool    `json:"underline"`
	Strike         bool    `json:"strike"`
	Border         float64 `json:"border"`
	Shadow         float64 `json:"shadow"`
	DisplayArea    int     `json:"displayArea"`    // percent 10-100
	Opacity        int     `json:"opacity"`        // percent 10-100
	ScrollDuration float64 `json:"scrollDuration"` // seconds
	StaticDuration float64 `json:"staticDuration"` // seconds
	MinimumGap     int     `json:"minimumGap"`     // pixels
	Width          int     `json:"width"`
	Height         int     `json:"height"`
}

// SubtitleStyle configures ASS subtitle rendering.
type SubtitleStyle struct {
	FontName       string  `json:"fontName"`
	FontSize       int     `json:"fontSize"`
	Bold           bool    `json:"bold"`
	Italic         bool    `json:"italic"`
	Underline      bool    `json:"underline"`
	Strike         bool    `json:"strike"`
	Border         float64 `json:"border"`
	Shadow         float64 `json:"shadow"`
	PrimaryColor   string  `json:"primaryColor"`
	SecondaryColor string  `json:"secondaryColor"`
	BorderColor    string  `json:"borderColor"`
	ShadowColor    string  `json:"shadowColor"`
	MarginLeft     int     `json:"marginLeft"`
	MarginRight    int     `json:"marginRight"`
	MarginVertical int     `json:"marginVertical"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	Alignment      int     `json:"alignment"`
}

// AuthCredentials holds Bilibili session and fingerprint cookies.
type AuthCredentials struct {
	IsLogin           bool   `json:"isLogin"`
	SESSDATA          string `json:"sessdata,omitempty"`
	BiliJCT           string `json:"biliJct,omitempty"`
	DedeUserID        string `json:"dedeUserID,omitempty"`
	DedeUserIDCkMd5   string `json:"dedeUserIDCkMd5,omitempty"`
	UUID              string `json:"uuid,omitempty"`
	BLsid             string `json:"bLsid,omitempty"`
	BNut              int64  `json:"bNut,omitempty"`
	BiliTicket        string `json:"biliTicket,omitempty"`
	BiliTicketExpires int64  `json:"biliTicketExpires,omitempty"`
	BuvidFP           string `json:"buvidFp,omitempty"`
	Buvid3            string `json:"buvid3,omitempty"`
	Buvid4            string `json:"buvid4,omitempty"`
	BuvidExpires      int64  `json:"buvidExpires,omitempty"`
}

// Config is the persistent application configuration.
type Config struct {
	mu   *sync.RWMutex `json:"-"`
	path string        `json:"-"`

	// Appearance & behavior
	Appearance           string                 `json:"appearance"` // "system", "light", "dark"
	MonitorClipboard     bool                   `json:"monitorClipboard"`
	ShowNotification     bool                   `json:"showNotification"`
	MarkDownloaded       bool                   `json:"markDownloaded"`
	SaveParseHistory     bool                   `json:"saveParseHistory"`
	WarnWithoutLogin     bool                   `json:"warnWithoutLogin"`
	DuplicateResolution  DuplicateResolution    `json:"duplicateResolution"`
	FileConflictMode     FileConflictResolution `json:"fileConflictMode"`
	PreallocateSpace     bool                   `json:"preallocateSpace"`
	AutoSelectDownloaded bool                   `json:"autoSelectDownloaded"`

	// Download & concurrency
	DownloadPath      string  `json:"downloadPath"`
	DownloadThread    int     `json:"downloadThread"`
	DownloadParallel  int     `json:"downloadParallel"`
	MergeParallel     int     `json:"mergeParallel"`
	SpeedLimitEnabled bool    `json:"speedLimitEnabled"`
	SpeedLimitMBps    float64 `json:"speedLimitMBps"`
	AutoRetryEnabled  bool    `json:"autoRetryEnabled"`
	AutoRetryMaxCount int     `json:"autoRetryMaxCount"`
	AutoParseInterval float64 `json:"autoParseInterval"`

	// Media defaults & priorities
	DefaultVideoQuality int    `json:"defaultVideoQuality"` // 200 = auto
	DefaultAudioQuality int    `json:"defaultAudioQuality"` // 30300 = auto
	DefaultVideoCodec   int    `json:"defaultVideoCodec"`   // 20 = auto
	VideoContainer      string `json:"videoContainer"`      // "mp4" or "mkv"
	MergeVideoAudio     bool   `json:"mergeVideoAudio"`
	KeepOriginalFiles   bool   `json:"keepOriginalFiles"`
	M4AToMP3            bool   `json:"m4aToMp3"`
	VideoQualityPrio    []int  `json:"videoQualityPriority"`
	AudioQualityPrio    []int  `json:"audioQualityPriority"`
	VideoCodecPrio      []int  `json:"videoCodecPriority"`

	// Additional downloads
	DownloadDanmaku        bool          `json:"downloadDanmaku"`
	DanmakuType            string        `json:"danmakuType"`       // "xml", "ass", "json"
	DanmakuSuffixMode      string        `json:"danmakuSuffixMode"` // "default", "none", "custom"
	CustomDanmakuSuffix    string        `json:"customDanmakuSuffix"`
	EmbedDanmaku           bool          `json:"embedDanmaku"`
	DeleteDanmakuAfter     bool          `json:"deleteDanmakuAfter"`
	DanmakuStyle           DanmakuStyle  `json:"danmakuStyle"`
	DownloadSubtitle       bool          `json:"downloadSubtitle"`
	SubtitleType           string        `json:"subtitleType"` // "srt", "lrc", "txt", "ass", "json"
	SubtitleLanguages      []string      `json:"subtitleLanguages"`
	SubtitleFilterEnabled  bool          `json:"subtitleFilterEnabled"`
	EmbedSubtitle          bool          `json:"embedSubtitle"`
	DeleteSubtitleAfter    bool          `json:"deleteSubtitleAfter"`
	SubtitleStyle          SubtitleStyle `json:"subtitleStyle"`
	DownloadCover          bool          `json:"downloadCover"`
	CoverType              string        `json:"coverType"` // "jpg", "png", "webp", "avif"
	AttachCover            bool          `json:"attachCover"`
	DeleteCoverAfterAttach bool          `json:"deleteCoverAfterAttach"`
	DownloadChapter        bool          `json:"downloadChapter"`
	DownloadMetadata       bool          `json:"downloadMetadata"`
	MetadataType           string        `json:"metadataType"` // "nfo", "json"

	// Naming
	NumberingType    int          `json:"numberingType"` // 0=from_specified, 1=parse_list, 2=continuous
	GlobalStartNum   int          `json:"globalStartNum"`
	NamingRules      []NamingRule `json:"namingRules"`

	// Network & FFmpeg
	ProxyMode       ProxyMode   `json:"proxyMode"`
	ProxyServer     string      `json:"proxyServer"`
	ProxyPort       int         `json:"proxyPort"`
	ProxyUsername   string      `json:"proxyUsername"`
	ProxyPassword   string      `json:"proxyPassword"`
	UserAgent       string      `json:"userAgent"`
	PreferCustomCDN bool        `json:"preferCustomCdn"`
	CDNServers      []CDNServer `json:"cdnServers"`
	FFmpegPath      string      `json:"ffmpegPath"`

	// Auth credentials (secret fields optionally stored in OS keychain)
	Auth AuthCredentials `json:"auth"`
}

// DefaultCDNServers matches Bili23-Downloader v2.22.1 domestic-first + overseas fallback order.
func DefaultCDNServers() []CDNServer {
	return []CDNServer{
		{Host: "upos-sz-mirror08c.bilivideo.com", Provider: "HUAWEI"},
		{Host: "upos-sz-mirrorhw.bilivideo.com", Provider: "HUAWEI"},
		{Host: "upos-sz-mirrorhwb.bilivideo.com", Provider: "HUAWEI"},
		{Host: "upos-sz-mirrorcos.bilivideo.com", Provider: "TENCENT"},
		{Host: "upos-sz-mirrorcosb.bilivideo.com", Provider: "TENCENT"},
		{Host: "upos-sz-mirrorcoso1.bilivideo.com", Provider: "TENCENT"},
		{Host: "upos-sz-mirrorali.bilivideo.com", Provider: "ALIYUN"},
		{Host: "upos-sz-mirroralib.bilivideo.com", Provider: "ALIYUN"},
		{Host: "upos-sz-mirroraliov.bilivideo.com", Provider: "ALIYUN"},
		{Host: "upos-sz-mirrorcosov.bilivideo.com", Provider: "TENCENT"},
	}
}

// DefaultNamingRules matches Bili23-Downloader's 12 default rules across all convention types.
func DefaultNamingRules() []NamingRule {
	return []NamingRule{
		{ID: "default-normal", Name: "投稿视频（单P）", Type: 11, Rule: "{leaf_title}", Default: true},
		{ID: "default-part", Name: "投稿视频（多P）", Type: 12, Rule: "{parent_title}/P{p}-{leaf_title}", Default: true},
		{ID: "default-collection", Name: "视频合集", Type: 13, Rule: "{collection_title}/{section_title}/{parent_title}/{leaf_title}", Default: true},
		{ID: "default-interactive", Name: "互动视频", Type: 14, Rule: "{parent_title}/{leaf_title}", Default: true},
		{ID: "default-bangumi", Name: "番剧 / 影视", Type: 20, Rule: "{season_title}/{episode_title}", Default: true},
		{ID: "default-cheese", Name: "课程 / 会员购课程", Type: 30, Rule: "{series_title}/{episode_title}", Default: true},
		{ID: "default-favorite", Name: "收藏夹", Type: 40, Rule: "{favorites_owner_id}_{favorites_owner}/{favorites_name}/{parent_title}/<P{p:02d}->{leaf_title}", Default: true},
		{ID: "default-space", Name: "UP 主空间", Type: 50, Rule: "{space_owner_id}_{space_owner}/{parent_title}/<P{p:02d}->{leaf_title}", Default: true},
		{ID: "default-history", Name: "历史记录", Type: 60, Rule: "{source_title}/{parent_title}/<P{p:02d}->{leaf_title}", Default: true},
		{ID: "default-watch-later", Name: "稍后再看", Type: 70, Rule: "{source_title}/{parent_title}/<P{p:02d}->{leaf_title}", Default: true},
		{ID: "default-weekly", Name: "每周必看", Type: 80, Rule: "{source_title}/{leaf_title}", Default: true},
		{ID: "default-audio", Name: "音乐", Type: 90, Rule: "{source_title}/{uploader} - {leaf_title}", Default: true},
	}
}

func defaultDownloadDir() string {
	if dir, err := mygo.App.Path(mygo.PathDownloads); err == nil && dir != "" {
		return filepath.Join(dir, "Bili23 MyGo")
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return "downloads"
	}
	return filepath.Join(home, "Downloads", "Bili23 MyGo")
}

// Default returns a Config populated with production defaults.
func Default() *Config {
	return &Config{
		mu:                  &sync.RWMutex{},
		Appearance:          "system",
		MonitorClipboard:    false,
		ShowNotification:    true,
		MarkDownloaded:      true,
		SaveParseHistory:    true,
		WarnWithoutLogin:    true,
		DuplicateResolution: DuplicateAsk,
		FileConflictMode:    ConflictAutoRename,
		PreallocateSpace:    true,

		DownloadPath:      defaultDownloadDir(),
		DownloadThread:    4,
		DownloadParallel:  2,
		MergeParallel:     1,
		SpeedLimitEnabled: false,
		SpeedLimitMBps:    10.0,
		AutoRetryEnabled:  true,
		AutoRetryMaxCount: 5,
		AutoParseInterval: 2.0,

		DefaultVideoQuality: 200,
		DefaultAudioQuality: 30300,
		DefaultVideoCodec:   20,
		VideoContainer:      "mp4",
		MergeVideoAudio:     true,
		KeepOriginalFiles:   false,
		M4AToMP3:            false,
		VideoQualityPrio:    []int{127, 126, 125, 122, 120, 116, 112, 100, 80, 64, 32, 16},
		AudioQualityPrio:    []int{30251, 30250, 30280, 30232, 30216},
		VideoCodecPrio:      []int{7, 12, 13},

		DanmakuType:       "xml",
		DanmakuSuffixMode: "default",
		DanmakuStyle: DanmakuStyle{
			FontName:       "黑体",
			FontSize:       36,
			Border:         1.0,
			Shadow:         0,
			DisplayArea:    60,
			Opacity:        80,
			ScrollDuration: 10,
			StaticDuration: 5,
			MinimumGap:     100,
			Width:          1280,
			Height:         720,
		},
		SubtitleType: "srt",
		SubtitleStyle: SubtitleStyle{
			FontName:       "黑体",
			FontSize:       36,
			Border:         1.0,
			Shadow:         0,
			PrimaryColor:   "&H00FFFFFF",
			SecondaryColor: "&H000000FF",
			BorderColor:    "&H00000000",
			ShadowColor:    "&H00000000",
			MarginLeft:     10,
			MarginRight:    10,
			MarginVertical: 20,
			Width:          1280,
			Height:         720,
			Alignment:      2,
		},
		CoverType:      "jpg",
		MetadataType:   "nfo",
		NumberingType:  2,
		GlobalStartNum: 1,
		NamingRules:    DefaultNamingRules(),

		ProxyMode:   ProxySystem,
		ProxyPort:   7890,
		UserAgent:   DefaultUA,
		CDNServers:  DefaultCDNServers(),
	}
}

// DataDir returns the application data directory (isolated from legacy Python Bili23 Downloader).
func DataDir() string {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		if filepath.Base(dir) == "Bili23 Downloader" {
			return filepath.Join(dir, "mygo")
		}
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".bili23-mygo")
}

// Load reads config.json from dir (or DataDir() if empty). Missing files return defaults.
func Load(dir string) *Config {
	cfg := Default()
	if dir == "" {
		dir = DataDir()
	}
	cfg.path = filepath.Join(dir, "config.json")

	if data, err := os.ReadFile(cfg.path); err == nil {
		_ = json.Unmarshal(data, cfg)
	}
	cfg.ensureDefaults()
	cfg.loadSecretsFromKeychain()
	return cfg
}

func (c *Config) ensureDefaults() {
	if c.DownloadPath == "" {
		c.DownloadPath = defaultDownloadDir()
	}
	if c.DownloadThread < 1 || c.DownloadThread > 10 {
		c.DownloadThread = 4
	}
	if c.DownloadParallel < 1 || c.DownloadParallel > 10 {
		c.DownloadParallel = 2
	}
	if c.MergeParallel < 1 || c.MergeParallel > 4 {
		c.MergeParallel = 1
	}
	if c.AutoRetryMaxCount < 1 || c.AutoRetryMaxCount > 20 {
		c.AutoRetryMaxCount = 5
	}
	if c.UserAgent == "" {
		c.UserAgent = DefaultUA
	}
	if c.VideoContainer != "mp4" && c.VideoContainer != "mkv" {
		c.VideoContainer = "mp4"
	}
	if len(c.VideoQualityPrio) == 0 {
		c.VideoQualityPrio = []int{127, 126, 125, 122, 120, 116, 112, 100, 80, 64, 32, 16}
	}
	if len(c.AudioQualityPrio) == 0 {
		c.AudioQualityPrio = []int{30251, 30250, 30280, 30232, 30216}
	}
	if len(c.VideoCodecPrio) == 0 {
		c.VideoCodecPrio = []int{7, 12, 13}
	}
	if len(c.CDNServers) == 0 {
		c.CDNServers = DefaultCDNServers()
	}
	if len(c.NamingRules) == 0 {
		c.NamingRules = DefaultNamingRules()
	}
	if c.ProxyMode == "" {
		c.ProxyMode = ProxySystem
	}
	if c.Appearance == "" {
		c.Appearance = "system"
	}
	if c.DanmakuType == "" {
		c.DanmakuType = "xml"
	}
	if c.SubtitleType == "" {
		c.SubtitleType = "srt"
	}
	if c.CoverType == "" {
		c.CoverType = "jpg"
	}
	if c.MetadataType == "" {
		c.MetadataType = "nfo"
	}
	if c.DanmakuStyle.Width <= 0 {
		c.DanmakuStyle.Width = 1280
		c.DanmakuStyle.Height = 720
	}
	if c.SubtitleStyle.Width <= 0 {
		c.SubtitleStyle.Width = 1280
		c.SubtitleStyle.Height = 720
	}
}

// Snapshot returns a deep-enough copy of Config safe for concurrent reads without holding locks.
func (c *Config) Snapshot() Config {
	if c.mu != nil {
		c.mu.RLock()
		defer c.mu.RUnlock()
	}
	cp := *c
	cp.mu = nil
	cp.VideoQualityPrio = append([]int(nil), c.VideoQualityPrio...)
	cp.AudioQualityPrio = append([]int(nil), c.AudioQualityPrio...)
	cp.VideoCodecPrio = append([]int(nil), c.VideoCodecPrio...)
	cp.CDNServers = append([]CDNServer(nil), c.CDNServers...)
	cp.NamingRules = append([]NamingRule(nil), c.NamingRules...)
	cp.SubtitleLanguages = append([]string(nil), c.SubtitleLanguages...)
	return cp
}

// Update mutates the config safely under lock and persists it.
func (c *Config) Update(fn func(cfg *Config)) error {
	if c.mu != nil {
		c.mu.Lock()
	}
	fn(c)
	c.ensureDefaults()
	if c.mu != nil {
		c.mu.Unlock()
	}
	return c.Save()
}

// Save atomically persists config.json with 0600 permissions.
func (c *Config) Save() error {
	if c.mu != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	if c.path == "" {
		return nil
	}

	toWrite := *c
	toWrite.mu = nil

	data, err := json.MarshalIndent(toWrite, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func (c *Config) loadSecretsFromKeychain() {
	if c.Auth.SESSDATA != "keyring:v1" &&
		c.Auth.BiliJCT != "keyring:v1" &&
		c.Auth.DedeUserID != "keyring:v1" &&
		c.Auth.DedeUserIDCkMd5 != "keyring:v1" {
		return
	}
	svc := mygo.Secrets.Service(secretService)
	load := func(key string, dst *string) {
		if *dst == "keyring:v1" {
			if b, err := svc.Get(key); err == nil && len(b) > 0 {
				*dst = string(b)
			} else {
				*dst = ""
			}
		}
	}
	load("SESSDATA", &c.Auth.SESSDATA)
	load("bili_jct", &c.Auth.BiliJCT)
	load("DedeUserID", &c.Auth.DedeUserID)
	load("DedeUserID__ckMd5", &c.Auth.DedeUserIDCkMd5)
}

// NextGlobalNumber atomically returns and increments the global continuous counter.
func (c *Config) NextGlobalNumber() int {
	if c.mu != nil {
		c.mu.Lock()
	}
	n := c.GlobalStartNum
	if n <= 0 {
		n = 1
	}
	c.GlobalStartNum = n + 1
	if c.mu != nil {
		c.mu.Unlock()
	}
	_ = c.Save()
	return n
}

// ApplyAppearance applies the configured light/dark/system theme to MyGo.
func (c *Config) ApplyAppearance() {
	snap := c.Snapshot()
	switch snap.Appearance {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}
