package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// audioReorderWeight defines display/selection ordering of DASH audio tracks.
var audioReorderWeight = map[int]int{
	AudioQualityDolbyAlt:   0,
	AudioQualityHiRes:      1,
	AudioQualityDolbyAtmos: 2,
	AudioQuality192K:       3,
	AudioQuality132K:       4,
	AudioQuality64K:        5,
}

type rawDashStream struct {
	ID         int      `json:"id"`
	CodecID    int      `json:"codecid"`
	Codecs     string   `json:"codecs"`
	Width      int      `json:"width"`
	Height     int      `json:"height"`
	FrameRate  string   `json:"frameRate"`
	FrameRate2 string   `json:"frame_rate"`
	Bandwidth  int64    `json:"bandwidth"`
	BaseURL    string   `json:"baseUrl"`
	BaseURL2   string   `json:"base_url"`
	BackupURL  []string `json:"backupUrl"`
	BackupURL2 []string `json:"backup_url"`
	URL        string   `json:"url"`
}

func (r rawDashStream) urls() []string {
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(r.BaseURL)
	add(r.BaseURL2)
	for _, u := range r.BackupURL {
		add(u)
	}
	for _, u := range r.BackupURL2 {
		add(u)
	}
	add(r.URL)
	return out
}

func (r rawDashStream) fps() string {
	if r.FrameRate != "" {
		return r.FrameRate
	}
	return r.FrameRate2
}

type rawPlayData struct {
	Format        string `json:"format"`
	Quality       int    `json:"quality"`
	AcceptQuality []int  `json:"accept_quality"`
	TimeLength    int64  `json:"timelength"`
	IsDRM         bool   `json:"is_drm"`
	SupportFormat []struct {
		Quality int      `json:"quality"`
		Codecs  []string `json:"codecs"`
	} `json:"support_formats"`
	Dash *struct {
		Video []rawDashStream `json:"video"`
		Audio []rawDashStream `json:"audio"`
		Dolby *struct {
			Audio []rawDashStream `json:"audio"`
		} `json:"dolby"`
		Flac *struct {
			Audio *rawDashStream `json:"audio"`
		} `json:"flac"`
	} `json:"dash"`
	DURL []struct {
		Order      int      `json:"order"`
		Length     int64    `json:"length"`
		Size       int64    `json:"size"`
		URL        string   `json:"url"`
		BackupURL  []string `json:"backup_url"`
		BackupURL2 []string `json:"backupUrl"`
	} `json:"durl"`
}

// CanPreviewEpisode reports whether an episode can be queried directly for stream preview.
func CanPreviewEpisode(ep *Episode) bool {
	if ep == nil || ep.Expired {
		return false
	}
	if ep.Attribute&(AttrSpace|AttrFavlist|AttrCollectionList|AttrWatchLater|AttrHistory|AttrNeedParse) != 0 {
		return false
	}
	return ep.IsIdentifiable()
}

// FetchPlayInfo retrieves stream metadata for any concrete episode (Video, Bangumi, Cheese, Lesson, Audio).
func (c *Client) FetchPlayInfo(ctx context.Context, ep *Episode, reqQuality int) (*PlayInfo, error) {
	if ep == nil {
		return nil, errors.New("空的剧集条目")
	}

	switch {
	case ep.Attribute.Has(AttrAudio):
		return c.fetchAudioPlayInfo(ctx, ep)
	case ep.Attribute.Has(AttrLesson):
		return c.fetchLessonPlayInfo(ctx, ep)
	case ep.Attribute.Has(AttrBangumi):
		return c.fetchBangumiPlayInfo(ctx, ep, reqQuality)
	case ep.Attribute.Has(AttrCheese):
		return c.fetchCheesePlayInfo(ctx, ep, reqQuality)
	default:
		return c.fetchVideoPlayInfo(ctx, ep, reqQuality)
	}
}

func (c *Client) fetchVideoPlayInfo(ctx context.Context, ep *Episode, reqQuality int) (*PlayInfo, error) {
	qn := reqQuality
	if qn <= 0 || qn == VideoQualityAuto {
		qn = VideoQuality8K
	}
	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/player/wbi/playurl", map[string]string{
		"bvid":  ep.BVID,
		"cid":   strconv.FormatInt(ep.CID, 10),
		"qn":    strconv.Itoa(qn),
		"fnver": "0",
		"fnval": "4048",
		"fourk": "1",
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code    int         `json:"code"`
		Message string      `json:"message"`
		Data    rawPlayData `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	return parseRawPlayData(&resp.Data, "video", ep.BVID, ep.CID)
}

func (c *Client) fetchBangumiPlayInfo(ctx context.Context, ep *Episode, reqQuality int) (*PlayInfo, error) {
	qn := reqQuality
	if qn <= 0 || qn == VideoQualityAuto {
		qn = VideoQuality1080P
	}
	q := url.Values{}
	q.Set("bvid", ep.BVID)
	q.Set("cid", strconv.FormatInt(ep.CID, 10))
	q.Set("qn", strconv.Itoa(qn))
	q.Set("fnver", "0")
	q.Set("fnval", "143312")
	q.Set("fourk", "1")

	var resp struct {
		Code    int         `json:"code"`
		Message string      `json:"message"`
		Result  rawPlayData `json:"result"`
	}
	if err := c.GetJSON(ctx, "https://api.bilibili.com/pgc/player/web/playurl?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	return parseRawPlayData(&resp.Result, "bangumi", ep.BVID, ep.CID)
}

func (c *Client) fetchCheesePlayInfo(ctx context.Context, ep *Episode, reqQuality int) (*PlayInfo, error) {
	qn := reqQuality
	if qn <= 0 || qn == VideoQualityAuto {
		qn = 0
	}
	q := url.Values{}
	q.Set("avid", strconv.FormatInt(ep.AID, 10))
	q.Set("cid", strconv.FormatInt(ep.CID, 10))
	q.Set("qn", strconv.Itoa(qn))
	q.Set("fnver", "0")
	q.Set("fnval", "16")
	q.Set("fourk", "1")
	q.Set("ep_id", strconv.FormatInt(ep.EPID, 10))

	var resp struct {
		Code    int         `json:"code"`
		Message string      `json:"message"`
		Data    rawPlayData `json:"data"`
	}
	if err := c.GetJSON(ctx, "https://api.bilibili.com/pugv/player/web/playurl?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	return parseRawPlayData(&resp.Data, "cheese", ep.BVID, ep.CID)
}

func (c *Client) fetchLessonPlayInfo(ctx context.Context, ep *Episode) (*PlayInfo, error) {
	payload, _ := json.Marshal(map[string]int64{
		"courseId":  ep.CourseID,
		"lessonId":  ep.LessonID,
		"itemId":    ep.ItemID,
		"sectionId": ep.SectionID,
	})
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			VideoURL  string `json:"videoUrl"`
			VideoTime int64  `json:"videoTime"`
		} `json:"data"`
	}
	if err := c.PostRawJSON(ctx, "https://mall.bilibili.com/mall-search-items/items/course/section/play/detail", payload, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	if resp.Data.VideoURL == "" {
		return nil, errors.New("会员购课程视频地址为空（可能需要购买课程）")
	}
	info := &PlayInfo{
		MediaType:          MediaMP4,
		ParserType:         "lesson",
		AvailableQualities: []int{VideoQuality1080P},
		VideoStreams: map[int]map[int]*VideoStream{
			VideoQuality1080P: {
				VideoCodecAVC: {
					QualityID: VideoQuality1080P,
					CodecID:   VideoCodecAVC,
					Codecs:    "avc1",
					URLs:      []string{resp.Data.VideoURL},
				},
			},
		},
		AudioStreams: map[int]*AudioStream{},
		DURLParts: []DURLPart{{
			Order:  1,
			Length: resp.Data.VideoTime * 1000,
			URLs:   []string{resp.Data.VideoURL},
		}},
	}
	return info, nil
}

func (c *Client) fetchAudioPlayInfo(ctx context.Context, ep *Episode) (*PlayInfo, error) {
	q := url.Values{}
	q.Set("sid", strconv.FormatInt(ep.SID, 10))
	q.Set("privilege", "2")
	q.Set("quality", "2")

	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Size int64    `json:"size"`
			CDNs []string `json:"cdns"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "https://www.bilibili.com/audio/music-service-c/web/url?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Msg}
	}
	if len(resp.Data.CDNs) == 0 {
		return nil, errors.New("音频下载地址为空")
	}
	as := &AudioStream{
		QualityID: AudioQuality192K,
		Codecs:    "mp4a.40.2",
		Bandwidth: 192000,
		Size:      resp.Data.Size,
		Ext:       "m4a",
		URLs:      resp.Data.CDNs,
	}
	return &PlayInfo{
		MediaType:    MediaM4A,
		ParserType:   "audio",
		VideoStreams: map[int]map[int]*VideoStream{},
		AudioStreams: map[int]*AudioStream{AudioQuality192K: as},
		AudioOrder:   []int{AudioQuality192K},
		M4AURLs:      resp.Data.CDNs,
	}, nil
}

func parseRawPlayData(raw *rawPlayData, parserType, bvid string, cid int64) (*PlayInfo, error) {
	if raw.IsDRM {
		return nil, errors.New("不支持下载受 DRM 保护的媒体")
	}
	info := &PlayInfo{
		ParserType:   parserType,
		BVID:         bvid,
		CID:          cid,
		TimeLengthMS: raw.TimeLength,
		VideoStreams: map[int]map[int]*VideoStream{},
		AudioStreams: map[int]*AudioStream{},
	}

	switch {
	case raw.Dash != nil && (len(raw.Dash.Video) > 0 || len(raw.Dash.Audio) > 0):
		info.MediaType = MediaDASH
		highestQ := 0
		for _, v := range raw.Dash.Video {
			if v.ID > highestQ {
				highestQ = v.ID
			}
			if info.VideoStreams[v.ID] == nil {
				info.VideoStreams[v.ID] = map[int]*VideoStream{}
			}
			info.VideoStreams[v.ID][v.CodecID] = &VideoStream{
				QualityID: v.ID,
				CodecID:   v.CodecID,
				Codecs:    v.Codecs,
				Width:     v.Width,
				Height:    v.Height,
				FrameRate: v.fps(),
				Bandwidth: v.Bandwidth,
				URLs:      v.urls(),
			}
		}

		// Parse support_formats declared quality map for UGC videos (handles legacy split streams).
		if parserType == "video" && len(raw.SupportFormat) > 0 && highestQ > 0 {
			declared := map[int][]int{}
			for _, sf := range raw.SupportFormat {
				if sf.Quality <= 0 || sf.Quality > highestQ {
					continue
				}
				var codecs []int
				for _, cstr := range sf.Codecs {
					prefix := strings.Split(cstr, ".")[0]
					if cid, ok := CodecIDFromPrefix(prefix); ok && !slices.Contains(codecs, cid) {
						codecs = append(codecs, cid)
					}
				}
				declared[sf.Quality] = codecs
			}
			if len(declared) > 0 {
				info.DeclaredCodecs = declared
				for qid := range declared {
					info.AvailableQualities = append(info.AvailableQualities, qid)
				}
			}
		}
		if len(info.AvailableQualities) == 0 {
			for qid := range info.VideoStreams {
				info.AvailableQualities = append(info.AvailableQualities, qid)
			}
		}
		sort.Slice(info.AvailableQualities, func(i, j int) bool {
			return info.AvailableQualities[i] > info.AvailableQualities[j]
		})

		// Extract audio streams: Hi-Res FLAC (30251), Dolby Atmos (30250/30255 -> 30250), and standard AAC.
		addAudio := func(qid int, s rawDashStream) {
			if _, exists := info.AudioStreams[qid]; exists {
				return
			}
			urls := s.urls()
			if len(urls) == 0 {
				return
			}
			info.AudioStreams[qid] = &AudioStream{
				QualityID: qid,
				Codecs:    s.Codecs,
				Bandwidth: s.Bandwidth,
				Ext:       AudioExtForQuality(qid),
				URLs:      urls,
			}
			info.AudioOrder = append(info.AudioOrder, qid)
		}
		if raw.Dash.Flac != nil && raw.Dash.Flac.Audio != nil {
			addAudio(AudioQualityHiRes, *raw.Dash.Flac.Audio)
		}
		if raw.Dash.Dolby != nil && len(raw.Dash.Dolby.Audio) > 0 {
			addAudio(AudioQualityDolbyAtmos, raw.Dash.Dolby.Audio[0])
		}
		for _, a := range raw.Dash.Audio {
			qid := a.ID
			if qid == AudioQualityDolbyAlt {
				qid = AudioQualityDolbyAtmos
			}
			addAudio(qid, a)
		}
		sort.Slice(info.AudioOrder, func(i, j int) bool {
			wi, ok1 := audioReorderWeight[info.AudioOrder[i]]
			wj, ok2 := audioReorderWeight[info.AudioOrder[j]]
			if !ok1 {
				wi = 99
			}
			if !ok2 {
				wj = 99
			}
			return wi < wj
		})

	case strings.HasPrefix(raw.Format, "mp4"), strings.HasPrefix(raw.Format, "flv"), len(raw.DURL) > 0:
		if strings.HasPrefix(raw.Format, "flv") {
			info.MediaType = MediaFLV
		} else {
			info.MediaType = MediaMP4
		}
		info.AvailableQualities = append([]int(nil), raw.AcceptQuality...)
		if len(info.AvailableQualities) == 0 && raw.Quality > 0 {
			info.AvailableQualities = []int{raw.Quality}
		}
		for _, qid := range info.AvailableQualities {
			info.VideoStreams[qid] = map[int]*VideoStream{
				VideoCodecAVC: {QualityID: qid, CodecID: VideoCodecAVC, Codecs: "avc1"},
			}
		}
		for _, d := range raw.DURL {
			urls := []string{}
			if d.URL != "" {
				urls = append(urls, d.URL)
			}
			urls = append(urls, d.BackupURL...)
			urls = append(urls, d.BackupURL2...)
			info.DURLParts = append(info.DURLParts, DURLPart{
				Order:  d.Order,
				Length: d.Length,
				Size:   d.Size,
				URLs:   urls,
			})
		}

	default:
		return nil, errors.New("未找到可下载的音视频流")
	}

	return info, nil
}

// SupplementVideoQuality fetches missing DASH video streams for legacy split-stream UGC videos.
func (c *Client) SupplementVideoQuality(ctx context.Context, info *PlayInfo, qualityID int) error {
	if info == nil || info.ParserType != "video" || info.BVID == "" || info.CID == 0 {
		return nil
	}
	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/player/wbi/playurl", map[string]string{
		"bvid":  info.BVID,
		"cid":   strconv.FormatInt(info.CID, 10),
		"qn":    strconv.Itoa(qualityID),
		"fnver": "0",
		"fnval": "4048",
		"fourk": "1",
	})
	if err != nil {
		return err
	}
	var resp struct {
		Code int         `json:"code"`
		Data rawPlayData `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil || resp.Code != 0 || resp.Data.Dash == nil {
		return err
	}
	for _, v := range resp.Data.Dash.Video {
		if info.VideoStreams[v.ID] == nil {
			info.VideoStreams[v.ID] = map[int]*VideoStream{}
		}
		if info.VideoStreams[v.ID][v.CodecID] == nil {
			info.VideoStreams[v.ID][v.CodecID] = &VideoStream{
				QualityID: v.ID,
				CodecID:   v.CodecID,
				Codecs:    v.Codecs,
				Width:     v.Width,
				Height:    v.Height,
				FrameRate: v.fps(),
				Bandwidth: v.Bandwidth,
				URLs:      v.urls(),
			}
		}
	}
	return nil
}

// ResolveSelection resolves the exact video/audio streams from PlayInfo given user preferences,
// handling priority fallbacks, split-stream backfill, codec fallback warning, and optional size probing.
func (c *Client) ResolveSelection(ctx context.Context, info *PlayInfo, reqQuality, reqCodec, reqAudio int, probeSize bool) (*ResolvedSelection, error) {
	if info == nil {
		return nil, errors.New("媒体流信息为空")
	}
	snap := c.cfg.Snapshot()
	sel := &ResolvedSelection{
		MediaType:          info.MediaType,
		RequestedQualityID: reqQuality,
		RequestedCodecID:   reqCodec,
		RequestedAudioID:   reqAudio,
	}

	if info.MediaType == MediaM4A {
		sel.ActualAudioID = AudioQuality192K
		sel.Audio = info.AudioStreams[AudioQuality192K]
		sel.M4AURLs = info.M4AURLs
		if sel.Audio != nil {
			sel.EstimatedAudioSize = sel.Audio.Size
			if probeSize && sel.EstimatedAudioSize <= 0 && len(sel.Audio.URLs) > 0 {
				if pr, err := c.ProbeDownloadURL(ctx, sel.Audio.URLs, 1024); err == nil {
					sel.EstimatedAudioSize = pr.Size
					sel.Audio.Size = pr.Size
				}
			}
		}
		return sel, nil
	}

	// 1. Resolve video quality
	if len(info.AvailableQualities) > 0 {
		chosenQ := 0
		if reqQuality == VideoQualityAuto || reqQuality == 0 {
			for _, pq := range snap.VideoQualityPrio {
				if slices.Contains(info.AvailableQualities, pq) {
					chosenQ = pq
					break
				}
			}
			if chosenQ == 0 {
				chosenQ = info.AvailableQualities[0]
			}
		} else if slices.Contains(info.AvailableQualities, reqQuality) {
			chosenQ = reqQuality
		} else {
			// Fall back to highest available below or equal, else highest available.
			for _, q := range info.AvailableQualities {
				if q <= reqQuality {
					chosenQ = q
					break
				}
			}
			if chosenQ == 0 {
				chosenQ = info.AvailableQualities[0]
			}
		}
		sel.ActualQualityID = chosenQ

		// 2. Resolve video codec (for DASH)
		if info.MediaType == MediaDASH {
			availCodecs := make([]int, 0, 3)
			if m := info.VideoStreams[chosenQ]; len(m) > 0 {
				for cid := range m {
					availCodecs = append(availCodecs, cid)
				}
			} else if info.DeclaredCodecs != nil {
				availCodecs = append(availCodecs, info.DeclaredCodecs[chosenQ]...)
			}
			chosenC := 0
			if reqCodec != VideoCodecAuto && reqCodec != 0 && slices.Contains(availCodecs, reqCodec) {
				chosenC = reqCodec
			} else {
				for _, pc := range snap.VideoCodecPrio {
					if slices.Contains(availCodecs, pc) {
						chosenC = pc
						break
					}
				}
				if chosenC == 0 && len(availCodecs) > 0 {
					chosenC = availCodecs[0]
				}
				if reqCodec != VideoCodecAuto && reqCodec != 0 && chosenC != 0 && chosenC != reqCodec {
					sel.CodecFallback = true
				}
			}
			sel.ActualCodecID = chosenC

			// Supplement split stream if absent from initial qn=127 response.
			if info.VideoStreams[chosenQ] == nil || info.VideoStreams[chosenQ][chosenC] == nil {
				_ = c.SupplementVideoQuality(ctx, info, chosenQ)
			}
			if info.VideoStreams[chosenQ] != nil {
				sel.Video = info.VideoStreams[chosenQ][chosenC]
			}
			// Fallback to any available stream for chosenQ if supplement didn't return chosenC.
			if sel.Video == nil && info.VideoStreams[chosenQ] != nil {
				for cid, vs := range info.VideoStreams[chosenQ] {
					sel.Video = vs
					sel.ActualCodecID = cid
					if reqCodec != VideoCodecAuto && reqCodec != 0 && cid != reqCodec {
						sel.CodecFallback = true
					}
					break
				}
			}
			if sel.Video != nil {
				if sel.Video.Size > 0 {
					sel.EstimatedVideoSize = sel.Video.Size
				} else if probeSize && len(sel.Video.URLs) > 0 {
					if pr, err := c.ProbeDownloadURL(ctx, sel.Video.URLs, 1024); err == nil {
						sel.Video.Size = pr.Size
						sel.EstimatedVideoSize = pr.Size
					}
				} else if info.TimeLengthMS > 0 && sel.Video.Bandwidth > 0 {
					sel.EstimatedVideoSize = sel.Video.Bandwidth * (info.TimeLengthMS / 1000) / 8
				}
			}
		} else {
			sel.ActualCodecID = VideoCodecAVC
			sel.DURLParts = info.DURLParts
			var total int64
			for _, p := range info.DURLParts {
				total += p.Size
			}
			sel.EstimatedVideoSize = total
		}
	}

	// 3. Resolve audio quality (DASH)
	if info.MediaType == MediaDASH && len(info.AudioStreams) > 0 {
		chosenA := 0
		if reqAudio != AudioQualityAuto && reqAudio != 0 {
			if _, ok := info.AudioStreams[reqAudio]; ok {
				chosenA = reqAudio
			}
		}
		if chosenA == 0 {
			for _, pa := range snap.AudioQualityPrio {
				if _, ok := info.AudioStreams[pa]; ok {
					chosenA = pa
					break
				}
			}
		}
		if chosenA == 0 && len(info.AudioOrder) > 0 {
			chosenA = info.AudioOrder[0]
		}
		sel.ActualAudioID = chosenA
		sel.Audio = info.AudioStreams[chosenA]
		if sel.Audio != nil {
			if sel.Audio.Size > 0 {
				sel.EstimatedAudioSize = sel.Audio.Size
			} else if probeSize && len(sel.Audio.URLs) > 0 {
				if pr, err := c.ProbeDownloadURL(ctx, sel.Audio.URLs, 1024); err == nil {
					sel.Audio.Size = pr.Size
					sel.EstimatedAudioSize = pr.Size
				}
			} else if info.TimeLengthMS > 0 && sel.Audio.Bandwidth > 0 {
				sel.EstimatedAudioSize = sel.Audio.Bandwidth * (info.TimeLengthMS / 1000) / 8
			}
		}
	}

	return sel, nil
}
