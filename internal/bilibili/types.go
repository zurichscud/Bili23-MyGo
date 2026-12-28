package bilibili

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Attribute bitflags mirror Bili23-Downloader's Attribute IntFlag verbatim.
type Attribute uint32

const (
	AttrVideo                    Attribute = 1 << 0
	AttrBangumi                  Attribute = 1 << 1
	AttrCheese                   Attribute = 1 << 2
	AttrWeekly                   Attribute = 1 << 3
	AttrCollectionList           Attribute = 1 << 4
	AttrSpace                    Attribute = 1 << 5
	AttrFavlist                  Attribute = 1 << 6
	AttrNeedParse                Attribute = 1 << 7
	AttrNormal                   Attribute = 1 << 8
	AttrPart                     Attribute = 1 << 9
	AttrCollection               Attribute = 1 << 10
	AttrInteractive              Attribute = 1 << 11
	AttrDownloadAsSingleVideo    Attribute = 1 << 12
	AttrWatchLater               Attribute = 1 << 13
	AttrHistory                  Attribute = 1 << 14
	AttrTreeNode                 Attribute = 1 << 15
	AttrAudio                    Attribute = 1 << 16
	AttrFavoriteMultiPart        Attribute = 1 << 17
	AttrLesson                   Attribute = 1 << 18
)

func (a Attribute) Has(flag Attribute) bool {
	return a&flag != 0
}

// MediaType mirrors Bili23-Downloader's MediaType enum.
type MediaType int

const (
	MediaUnknown MediaType = 0
	MediaDASH    MediaType = 1
	MediaMP4     MediaType = 2
	MediaFLV     MediaType = 3
	MediaM4A     MediaType = 4
)

func (m MediaType) String() string {
	switch m {
	case MediaDASH:
		return "DASH"
	case MediaMP4:
		return "MP4"
	case MediaFLV:
		return "FLV"
	case MediaM4A:
		return "M4A"
	default:
		return "UNKNOWN"
	}
}

// Quality & codec ID constants matching Bilibili / Bili23-Downloader.
const (
	VideoQualityAuto        = 200
	VideoQuality8K          = 127
	VideoQualityDolbyVision = 126
	VideoQualityHDR         = 125
	VideoQuality4KSDR       = 122
	VideoQuality4K          = 120
	VideoQuality1080P60     = 116
	VideoQuality1080PPlus   = 112
	VideoQualityAI          = 100
	VideoQuality1080P       = 80
	VideoQuality720P        = 64
	VideoQuality480P        = 32
	VideoQuality360P        = 16

	AudioQualityAuto       = 30300
	AudioQualityHiRes      = 30251
	AudioQualityDolbyAtmos = 30250
	AudioQualityDolbyAlt   = 30255
	AudioQuality192K       = 30280
	AudioQuality132K       = 30232
	AudioQuality64K        = 30216

	VideoCodecAuto = 20
	VideoCodecAVC  = 7
	VideoCodecHEVC = 12
	VideoCodecAV1  = 13
)

// QualityOption pairs an ID with its human-readable label.
type QualityOption struct {
	ID    int
	Label string
}

var AllVideoQualities = []QualityOption{
	{VideoQualityAuto, "自动（最高可用）"},
	{VideoQuality8K, "8K 超高清"},
	{VideoQualityDolbyVision, "杜比视界"},
	{VideoQualityHDR, "HDR 真彩"},
	{VideoQuality4KSDR, "4K SDR 增强"},
	{VideoQuality4K, "4K 超清"},
	{VideoQuality1080P60, "1080P 60帧"},
	{VideoQuality1080PPlus, "1080P 高码率"},
	{VideoQualityAI, "智能修复"},
	{VideoQuality1080P, "1080P 高清"},
	{VideoQuality720P, "720P 高清"},
	{VideoQuality480P, "480P 清晰"},
	{VideoQuality360P, "360P 流畅"},
}

var AllAudioQualities = []QualityOption{
	{AudioQualityAuto, "自动（最高可用）"},
	{AudioQualityHiRes, "Hi-Res 无损"},
	{AudioQualityDolbyAtmos, "杜比全景声"},
	{AudioQuality192K, "192K 高品质"},
	{AudioQuality132K, "132K 标准"},
	{AudioQuality64K, "64K 省流"},
}

var AllVideoCodecs = []QualityOption{
	{VideoCodecAuto, "自动（按优先级）"},
	{VideoCodecAVC, "AVC / H.264"},
	{VideoCodecHEVC, "HEVC / H.265"},
	{VideoCodecAV1, "AV1"},
}

func VideoQualityLabel(id int) string {
	for _, q := range AllVideoQualities {
		if q.ID == id {
			return q.Label
		}
	}
	return fmt.Sprintf("Q%d", id)
}

func VideoQualityShort(id int) string {
	switch id {
	case VideoQualityAuto:
		return "自动"
	case VideoQuality8K:
		return "8K"
	case VideoQualityDolbyVision:
		return "杜比视界"
	case VideoQualityHDR:
		return "HDR"
	case VideoQuality4KSDR:
		return "4K SDR"
	case VideoQuality4K:
		return "4K"
	case VideoQuality1080P60:
		return "1080P60"
	case VideoQuality1080PPlus:
		return "1080P+"
	case VideoQualityAI:
		return "AI修复"
	case VideoQuality1080P:
		return "1080P"
	case VideoQuality720P:
		return "720P"
	case VideoQuality480P:
		return "480P"
	case VideoQuality360P:
		return "360P"
	default:
		return fmt.Sprintf("%dP", id)
	}
}

func AudioQualityLabel(id int) string {
	for _, q := range AllAudioQualities {
		if q.ID == id {
			return q.Label
		}
	}
	return fmt.Sprintf("A%d", id)
}

func AudioQualityShort(id int) string {
	switch id {
	case AudioQualityAuto:
		return "自动"
	case AudioQualityHiRes:
		return "Hi-Res"
	case AudioQualityDolbyAtmos, AudioQualityDolbyAlt:
		return "杜比全景声"
	case AudioQuality192K:
		return "192K"
	case AudioQuality132K:
		return "132K"
	case AudioQuality64K:
		return "64K"
	default:
		return fmt.Sprintf("%d", id)
	}
}

func VideoCodecShort(id int) string {
	switch id {
	case VideoCodecAVC:
		return "AVC"
	case VideoCodecHEVC:
		return "HEVC"
	case VideoCodecAV1:
		return "AV1"
	case VideoCodecAuto:
		return "自动"
	default:
		return fmt.Sprintf("C%d", id)
	}
}

func VideoCodecLabel(id int) string {
	for _, c := range AllVideoCodecs {
		if c.ID == id {
			return c.Label
		}
	}
	return VideoCodecShort(id)
}

func CodecIDFromPrefix(prefix string) (int, bool) {
	switch prefix {
	case "avc1":
		return VideoCodecAVC, true
	case "hev1", "hvc1", "dvh1":
		return VideoCodecHEVC, true
	case "av01":
		return VideoCodecAV1, true
	default:
		return 0, false
	}
}

// AudioExtForQuality returns the temp/output extension for a DASH audio stream ID.
func AudioExtForQuality(id int) string {
	switch id {
	case AudioQualityHiRes:
		return "flac"
	case AudioQualityDolbyAtmos, AudioQualityDolbyAlt:
		return "ec3"
	default:
		return "m4a"
	}
}

// BangumiTypeName maps PGC season type numbers to display categories.
func BangumiTypeName(t int) string {
	switch t {
	case 1:
		return "番剧"
	case 2:
		return "电影"
	case 3:
		return "纪录片"
	case 4:
		return "国创"
	case 5:
		return "电视剧"
	case 7:
		return "综艺"
	default:
		return "剧集"
	}
}

// UserProfile represents the authenticated Bilibili account.
type UserProfile struct {
	UID       int64  `json:"uid"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatarUrl"`
	VIPStatus int    `json:"vipStatus"`
	VIPType   int    `json:"vipType"`
	VIPLabel  string `json:"vipLabel"`
	Level     int    `json:"level"`
}

// Episode represents a parsed downloadable leaf item (video, part, bangumi ep, course ep, audio, etc.).
type Episode struct {
	Attribute Attribute `json:"attribute"`

	AID       int64  `json:"aid"`
	BVID      string `json:"bvid"`
	CID       int64  `json:"cid"`
	EPID      int64  `json:"epId"`
	SID       int64  `json:"sid"` // Audio song ID
	SeasonID  int64  `json:"seasonId"`
	MediaID   int64  `json:"mediaId"`
	CourseID  int64  `json:"courseId"`
	LessonID  int64  `json:"lessonId"`
	ItemID    int64  `json:"itemId"`
	SectionID int64  `json:"sectionId"`

	Title           string `json:"title"`
	ParentTitle     string `json:"parentTitle"`
	SourceTitle     string `json:"sourceTitle"`
	SectionTitle    string `json:"sectionTitle"`
	CollectionTitle string `json:"collectionTitle"`
	SeriesTitle     string `json:"seriesTitle"`
	SeasonTitle     string `json:"seasonTitle"`
	EpisodeTitle    string `json:"episodeTitle"`

	Number        string `json:"number"`
	PartNumber    int    `json:"partNumber"`
	EpisodeNumber int    `json:"episodeNumber"`
	SeasonNumber  int    `json:"seasonNumber"`
	PageCount     int    `json:"pageCount"`

	Cover       string   `json:"cover"`
	Poster      string   `json:"poster"`
	Badge       string   `json:"badge"`
	Duration    int      `json:"duration"` // seconds
	PubTime     int64    `json:"pubTime"`
	FavTime     int64    `json:"favTime"`
	ViewTime    int64    `json:"viewTime"`
	Premiered   int64    `json:"premiered"`
	URL         string   `json:"url"`
	Expired     bool     `json:"expired"`
	Description string   `json:"description"`
	EpisodePlot string   `json:"episodePlot"`
	Uploader    string   `json:"uploader"`
	UploaderUID int64    `json:"uploaderUid"`
	UploaderPic string   `json:"uploaderPic"`
	Areas       []string `json:"areas,omitempty"`
	Styles      []string `json:"styles,omitempty"`
	Actors      string   `json:"actors,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	RatingVotes int      `json:"ratingVotes,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Ongoing     bool     `json:"ongoing,omitempty"`

	FavoritesName    string `json:"favoritesName,omitempty"`
	FavoritesID      int64  `json:"favoritesId,omitempty"`
	FavoritesOwner   string `json:"favoritesOwner,omitempty"`
	FavoritesOwnerID int64  `json:"favoritesOwnerId,omitempty"`
	SpaceOwner       string `json:"spaceOwner,omitempty"`
	SpaceOwnerID     int64  `json:"spaceOwnerId,omitempty"`

	// Runtime/UI markers
	SectionGroup      string `json:"sectionGroup,omitempty"`
	InDownloadHistory bool   `json:"-"`
	Selected          bool   `json:"-"`
}

// DynTime returns the context-relevant timestamp for display (favTime, viewTime, or pubTime).
func (e *Episode) DynTime() int64 {
	if e.Attribute.Has(AttrFavlist) || e.Attribute.Has(AttrWatchLater) {
		if e.FavTime > 0 {
			return e.FavTime
		}
	}
	if e.Attribute.Has(AttrHistory) && e.ViewTime > 0 {
		return e.ViewTime
	}
	return e.PubTime
}

// IsIdentifiable reports whether the episode has a deterministic dedup hash key.
func (e *Episode) IsIdentifiable() bool {
	return e.Attribute&(AttrVideo|AttrBangumi|AttrLesson|AttrCheese|AttrAudio) != 0
}

// CalcHashID computes the canonical dedup hash_id matching Bili23-Downloader's hash_id.py.
func (e *Episode) CalcHashID(fallbackTaskID string) string {
	var payload any
	switch {
	case e.Attribute.Has(AttrVideo):
		payload = struct {
			AID  int64  `json:"aid"`
			BVID string `json:"bvid"`
			CID  int64  `json:"cid"`
		}{AID: e.AID, BVID: e.BVID, CID: e.CID}
	case e.Attribute.Has(AttrBangumi):
		payload = struct {
			AID  int64  `json:"aid"`
			BVID string `json:"bvid"`
			CID  int64  `json:"cid"`
			EPID int64  `json:"ep_id"`
		}{AID: e.AID, BVID: e.BVID, CID: e.CID, EPID: e.EPID}
	case e.Attribute.Has(AttrLesson):
		payload = struct {
			CourseID  int64 `json:"course_id"`
			ItemID    int64 `json:"item_id"`
			LessonID  int64 `json:"lesson_id"`
			SectionID int64 `json:"section_id"`
		}{CourseID: e.CourseID, ItemID: e.ItemID, LessonID: e.LessonID, SectionID: e.SectionID}
	case e.Attribute.Has(AttrCheese):
		payload = struct {
			AID  int64 `json:"aid"`
			CID  int64 `json:"cid"`
			EPID int64 `json:"ep_id"`
		}{AID: e.AID, CID: e.CID, EPID: e.EPID}
	case e.Attribute.Has(AttrAudio):
		payload = struct {
			SID int64 `json:"sid"`
		}{SID: e.SID}
	default:
		payload = struct {
			AID    int64  `json:"aid"`
			BVID   string `json:"bvid"`
			CID    int64  `json:"cid"`
			EPID   int64  `json:"ep_id"`
			SID    int64  `json:"sid"`
			TaskID string `json:"task_id"`
		}{AID: e.AID, BVID: e.BVID, CID: e.CID, EPID: e.EPID, SID: e.SID, TaskID: fallbackTaskID}
	}
	b, _ := json.Marshal(payload)
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

// SeasonLink links to sibling seasons of a Bangumi series.
type SeasonLink struct {
	Title    string
	SeasonID int64
	URL      string
	Current  bool
}

// ParseResult holds the structured output of parsing any Bilibili URL.
type ParseResult struct {
	Title         string
	Category      string
	ParserType    string
	SourceURL     string
	Episodes      []*Episode
	HighlightIdx  int
	Pagination    bool
	CurrentPage   int
	TotalPages    int
	TotalItems    int
	ServerSearch  bool
	SearchKeyword string
	Seasons       []SeasonLink
	IsInteractive bool
}

// FavoriteEntry represents a user's favorite folder, subscribed collection, or followed bangumi.
type FavoriteEntry struct {
	Title    string
	URL      string
	Count    int
	Cover    string
	Meta     string
	Progress string
	Desc     string
}

// VideoStream represents a single downloadable DASH/MP4/FLV video stream candidate.
type VideoStream struct {
	QualityID int
	CodecID   int
	Codecs    string
	Width     int
	Height    int
	FrameRate string
	Bandwidth int64
	Size      int64
	URLs      []string
}

// AudioStream represents a single downloadable DASH/M4A audio stream candidate.
type AudioStream struct {
	QualityID int
	Codecs    string
	Bandwidth int64
	Size      int64
	Ext       string
	URLs      []string
}

// PlayInfo holds all resolved streams for an Episode.
type PlayInfo struct {
	MediaType          MediaType
	IsDRM              bool
	ParserType         string
	BVID               string
	CID                int64
	TimeLengthMS       int64
	AvailableQualities []int
	DeclaredCodecs     map[int][]int
	VideoStreams       map[int]map[int]*VideoStream // qualityID -> codecID -> stream
	AudioStreams       map[int]*AudioStream         // qualityID -> stream
	AudioOrder         []int
	DURLParts          []DURLPart // For MP4 / FLV multi-part streams
	M4AURLs            []string   // For Audio M4A
}

// DURLPart represents a segment in FLV or MP4 durl responses.
type DURLPart struct {
	Order  int
	Length int64 // ms
	Size   int64
	URLs   []string
}

// ResolvedSelection describes the exact video/audio stream chosen for a given user preference.
type ResolvedSelection struct {
	MediaType          MediaType
	RequestedQualityID int
	ActualQualityID    int
	RequestedCodecID   int
	ActualCodecID      int
	CodecFallback      bool // true when user requested a specific codec that wasn't available
	RequestedAudioID   int
	ActualAudioID      int
	Video              *VideoStream
	Audio              *AudioStream
	DURLParts          []DURLPart
	M4AURLs            []string
	EstimatedVideoSize int64
	EstimatedAudioSize int64
}
