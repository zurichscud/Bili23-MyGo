package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reAVID      = regexp.MustCompile(`(?i)av([0-9]+)`)
	reBVID      = regexp.MustCompile(`(?i)(BV[a-zA-Z0-9]{10})`)
	rePageParam = regexp.MustCompile(`[?&]p=(\d+)`)
	reEPID      = regexp.MustCompile(`ep([0-9]+)`)
	reSSID      = regexp.MustCompile(`ss([0-9]+)`)
	reMDID      = regexp.MustCompile(`md([0-9]+)`)
	reAUID      = regexp.MustCompile(`au([0-9]+)`)
	reAMID      = regexp.MustCompile(`am([0-9]+)`)
	rePathNum   = regexp.MustCompile(`/([0-9]+)`)
	reFID       = regexp.MustCompile(`fid=(\d+)`)
	reMLID      = regexp.MustCompile(`ml(\d+)`)
	reSID       = regexp.MustCompile(`sid=([0-9]+)`)
	reOID       = regexp.MustCompile(`oid=([0-9]+)`)
	reListType  = regexp.MustCompile(`type=(season|series)`)
	reSeasonPath = regexp.MustCompile(`/([0-9]+)\?type=season`)
	reSeriesPath = regexp.MustCompile(`/([0-9]+)\?type=series`)
	reWeeklyNum = regexp.MustCompile(`num=([0-9]+)`)
	reBVIDQuery = regexp.MustCompile(`(?i)bvid=(BV[0-9A-Za-z]+)`)
	reRelDate   = regexp.MustCompile(`"release_date"\s*:\s*(\d+)`)
)

// ParseURL parses any supported Bilibili link or bare ID into a structured ParseResult.
func (c *Client) ParseURL(ctx context.Context, rawURL string, page int) (*ParseResult, error) {
	if page < 1 {
		page = 1
	}
	target := strings.TrimSpace(rawURL)
	parserType, err := MatchParserType(target)
	if err != nil {
		return nil, err
	}

	// Follow b23 / festival redirectors up to 3 hops.
	for range 3 {
		if parserType != "b23" && parserType != "festival" {
			break
		}
		next, rerr := c.ResolveRedirectURL(ctx, target, parserType)
		if rerr != nil {
			return nil, rerr
		}
		target = next
		parserType, err = MatchParserType(target)
		if err != nil {
			return nil, err
		}
	}

	switch parserType {
	case "video":
		return c.parseVideo(ctx, target, "")
	case "bangumi":
		return c.parseBangumi(ctx, target, 0)
	case "cheese":
		return c.parseCheese(ctx, target)
	case "lesson":
		return c.parseLesson(ctx, target)
	case "audio":
		return c.parseAudio(ctx, target)
	case "space":
		return c.parseSpace(ctx, target, page)
	case "favlist":
		return c.parseFavlist(ctx, target, page)
	case "list":
		return c.parseList(ctx, target, page)
	case "popular":
		return c.parsePopular(ctx, target)
	case "watch_later":
		return c.parseWatchLater(ctx, target, page)
	case "history":
		return c.parseHistory(ctx, target, page)
	default:
		return nil, fmt.Errorf("暂不支持的解析类型: %s", parserType)
	}
}

// ParseBatch parses multiple URLs sequentially, deduplicating by single-video target where appropriate.
func (c *Client) ParseBatch(ctx context.Context, lines []string, onProgress func(done, total int)) (*ParseResult, error) {
	var cleaned []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	if len(cleaned) == 0 {
		return nil, errors.New("请至少输入一条有效链接")
	}

	res := &ParseResult{
		Title:      fmt.Sprintf("批量解析 (%d 条链接)", len(cleaned)),
		Category:   "批量解析",
		ParserType: "batch",
		SourceURL:  cleaned[0],
	}
	var errs []string
	for i, line := range cleaned {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sub, err := c.ParseURL(ctx, line, 1)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", line, err))
		} else if sub != nil {
			// If a batch video link had a specific ?p=N or bvid in a collection, keep targeted or all items.
			for _, ep := range sub.Episodes {
				ep.Number = strconv.Itoa(len(res.Episodes) + 1)
				res.Episodes = append(res.Episodes, ep)
			}
		}
		if onProgress != nil {
			onProgress(i+1, len(cleaned))
		}
		if i < len(cleaned)-1 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(350 * time.Millisecond):
			}
		}
	}
	if len(res.Episodes) == 0 && len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "\n"))
	}
	return res, nil
}

// ReparseEpisode performs secondary parsing for AttrNeedParse items (space/favlist/list/watch_later/history),
// preserving source metadata and expanding multi-part videos into individual concrete Episode records.
func (c *Client) ReparseEpisode(ctx context.Context, ep *Episode) ([]*Episode, error) {
	if !ep.Attribute.Has(AttrNeedParse) {
		return []*Episode{ep}, nil
	}
	baseAttr := ep.Attribute &^ AttrNeedParse

	var parsed *ParseResult
	var err error
	switch {
	case ep.Attribute.Has(AttrBangumi):
		targetURL := fmt.Sprintf("https://www.bilibili.com/bangumi/play/ep%d", ep.EPID)
		parsed, err = c.parseBangumi(ctx, targetURL, ep.EPID)
	case ep.Attribute.Has(AttrCheese):
		targetURL := fmt.Sprintf("https://www.bilibili.com/cheese/play/ss%d", ep.EPID)
		parsed, err = c.parseCheese(ctx, targetURL)
	default:
		targetURL := ep.URL
		if ep.BVID != "" {
			targetURL = "https://www.bilibili.com/video/" + ep.BVID
		}
		parsed, err = c.parseVideo(ctx, targetURL, ep.BVID)
	}
	if err != nil {
		return nil, err
	}

	out := make([]*Episode, 0, len(parsed.Episodes))
	for _, child := range parsed.Episodes {
		// Preserve source flags & metadata from parent list entry.
		child.Attribute |= baseAttr & (AttrSpace | AttrFavlist | AttrCollectionList | AttrWatchLater | AttrHistory | AttrWeekly | AttrDownloadAsSingleVideo)
		if ep.FavoritesName != "" {
			child.FavoritesName = ep.FavoritesName
			child.FavoritesID = ep.FavoritesID
			child.FavoritesOwner = ep.FavoritesOwner
			child.FavoritesOwnerID = ep.FavoritesOwnerID
		}
		if ep.SpaceOwner != "" {
			child.SpaceOwner = ep.SpaceOwner
			child.SpaceOwnerID = ep.SpaceOwnerID
		}
		if ep.SourceTitle != "" && child.SourceTitle == "" {
			child.SourceTitle = ep.SourceTitle
		}
		if ep.CollectionTitle != "" && child.CollectionTitle == "" {
			child.CollectionTitle = ep.CollectionTitle
		}
		if ep.FavTime > 0 && child.FavTime == 0 {
			child.FavTime = ep.FavTime
		}
		if ep.ViewTime > 0 && child.ViewTime == 0 {
			child.ViewTime = ep.ViewTime
		}
		out = append(out, child)
	}
	return out, nil
}

// --- 1. Video & Interactive Video ---

func extractBVID(rawURL string) (string, error) {
	if m := reBVID.FindStringSubmatch(rawURL); len(m) == 2 {
		bvid := m[1]
		if strings.HasPrefix(bvid, "bv") {
			bvid = "BV" + bvid[2:]
		}
		return bvid, nil
	}
	if m := reAVID.FindStringSubmatch(rawURL); len(m) == 2 {
		aid, err := strconv.ParseInt(m[1], 10, 64)
		if err == nil && aid > 0 {
			return AidToBvid(aid), nil
		}
	}
	return "", fmt.Errorf("无法从链接中提取 BV 或 av 号: %s", rawURL)
}

func (c *Client) parseVideo(ctx context.Context, rawURL string, targetBVID string) (*ParseResult, error) {
	bvid, err := extractBVID(rawURL)
	if err != nil {
		return nil, err
	}
	targetPage := 0
	if m := rePageParam.FindStringSubmatch(rawURL); len(m) == 2 {
		targetPage, _ = strconv.Atoi(m[1])
	}

	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/web-interface/wbi/view", map[string]string{
		"bvid": bvid,
	})
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			BVID              string `json:"bvid"`
			AID               int64  `json:"aid"`
			CID               int64  `json:"cid"`
			Title             string `json:"title"`
			Desc              string `json:"desc"`
			Pic               string `json:"pic"`
			Duration          int    `json:"duration"`
			PubDate           int64  `json:"pubdate"`
			RedirectURL       string `json:"redirect_url"`
			IsUpowerExclusive bool   `json:"is_upower_exclusive"`
			Rights            struct {
				IsSteinGate int `json:"is_stein_gate"`
			} `json:"rights"`
			Owner struct {
				Mid  int64  `json:"mid"`
				Name string `json:"name"`
				Face string `json:"face"`
			} `json:"owner"`
			Pages []struct {
				CID      int64  `json:"cid"`
				Page     int    `json:"page"`
				Part     string `json:"part"`
				Duration int    `json:"duration"`
				CTime    int64  `json:"ctime"`
			} `json:"pages"`
			UGCSeason *struct {
				ID       int64  `json:"id"`
				Title    string `json:"title"`
				Sections []struct {
					Title    string `json:"title"`
					Episodes []struct {
						AID       int64  `json:"aid"`
						BVID      string `json:"bvid"`
						CID       int64  `json:"cid"`
						Title     string `json:"title"`
						Attribute int    `json:"attribute"`
						Arc       struct {
							Pic      string `json:"pic"`
							Duration int    `json:"duration"`
							PubDate  int64  `json:"pubdate"`
						} `json:"arc"`
						Pages []struct {
							CID      int64  `json:"cid"`
							Page     int    `json:"page"`
							Part     string `json:"part"`
							Duration int    `json:"duration"`
						} `json:"pages"`
					} `json:"episodes"`
				} `json:"sections"`
			} `json:"ugc_season"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	d := resp.Data

	// Redirect to Bangumi if redirect_url is present.
	if d.RedirectURL != "" {
		return c.ParseURL(ctx, d.RedirectURL, 1)
	}

	// Interactive video graph traversal.
	if d.Rights.IsSteinGate == 1 {
		return c.parseInteractiveVideo(ctx, d.AID, d.BVID, d.CID, d.Title, d.Desc, normalizeURLScheme(d.Pic), d.PubDate, d.IsUpowerExclusive, d.Owner.Name, d.Owner.Mid, normalizeURLScheme(d.Owner.Face))
	}

	res := &ParseResult{
		Title:      d.Title,
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/" + d.BVID,
	}

	targetCID := d.CID
	if targetPage > 0 {
		for _, p := range d.Pages {
			if p.Page == targetPage {
				targetCID = p.CID
				break
			}
		}
	}

	defaultBadge := ""
	if d.IsUpowerExclusive {
		defaultBadge = "充电专属"
	}

	// Case 1: UGC Collection (unless targetBVID restricts or multi-section exists).
	if d.UGCSeason != nil && len(d.UGCSeason.Sections) > 0 {
		res.Title = d.UGCSeason.Title
		res.Category = "视频合集"
		multiSec := len(d.UGCSeason.Sections) > 1
		idx := 0
		for _, sec := range d.UGCSeason.Sections {
			secTitle := ""
			if multiSec {
				secTitle = sec.Title
			}
			for _, ep := range sec.Episodes {
				if targetBVID != "" && !strings.EqualFold(ep.BVID, targetBVID) {
					continue
				}
				badge := ""
				if ep.Attribute&(1<<3) != 0 {
					badge = "充电专属"
				}
				if len(ep.Pages) > 1 {
					for _, pg := range ep.Pages {
						idx++
						item := &Episode{
							Attribute:       AttrVideo | AttrCollection,
							AID:             ep.AID,
							BVID:            ep.BVID,
							CID:             pg.CID,
							Title:           pg.Part,
							ParentTitle:     ep.Title,
							CollectionTitle: d.UGCSeason.Title,
							SectionTitle:    secTitle,
							SectionGroup:    secTitle,
							Number:          strconv.Itoa(idx),
							PartNumber:      pg.Page,
							Cover:           normalizeURLScheme(ep.Arc.Pic),
							Badge:           badge,
							Duration:        pg.Duration,
							PubTime:         ep.Arc.PubDate,
							URL:             fmt.Sprintf("https://www.bilibili.com/video/%s?p=%d", ep.BVID, pg.Page),
							Description:     d.Desc,
							Uploader:        d.Owner.Name,
							UploaderUID:     d.Owner.Mid,
							UploaderPic:     normalizeURLScheme(d.Owner.Face),
						}
						if pg.CID == targetCID {
							res.HighlightIdx = len(res.Episodes)
						}
						res.Episodes = append(res.Episodes, item)
					}
				} else {
					idx++
					item := &Episode{
						Attribute:       AttrVideo | AttrCollection,
						AID:             ep.AID,
						BVID:            ep.BVID,
						CID:             ep.CID,
						Title:           ep.Title,
						CollectionTitle: d.UGCSeason.Title,
						SectionTitle:    secTitle,
						SectionGroup:    secTitle,
						Number:          strconv.Itoa(idx),
						Cover:           normalizeURLScheme(ep.Arc.Pic),
						Badge:           badge,
						Duration:        ep.Arc.Duration,
						PubTime:         ep.Arc.PubDate,
						URL:             fmt.Sprintf("https://www.bilibili.com/video/%s", ep.BVID),
						Description:     d.Desc,
						Uploader:        d.Owner.Name,
						UploaderUID:     d.Owner.Mid,
						UploaderPic:     normalizeURLScheme(d.Owner.Face),
					}
					if ep.CID == targetCID {
						res.HighlightIdx = len(res.Episodes)
					}
					res.Episodes = append(res.Episodes, item)
				}
			}
		}
		if len(res.Episodes) > 0 {
			return res, nil
		}
	}

	// Case 2: Multi-part video.
	if len(d.Pages) > 1 {
		res.Category = "分P视频"
		for i, pg := range d.Pages {
			pub := pg.CTime
			if pub == 0 {
				pub = d.PubDate
			}
			item := &Episode{
				Attribute:   AttrVideo | AttrPart,
				AID:         d.AID,
				BVID:        d.BVID,
				CID:         pg.CID,
				Title:       pg.Part,
				ParentTitle: d.Title,
				Number:      strconv.Itoa(i + 1),
				PartNumber:  pg.Page,
				Cover:       normalizeURLScheme(d.Pic),
				Badge:       defaultBadge,
				Duration:    pg.Duration,
				PubTime:     pub,
				URL:         fmt.Sprintf("https://www.bilibili.com/video/%s?p=%d", d.BVID, pg.Page),
				Description: d.Desc,
				Uploader:    d.Owner.Name,
				UploaderUID: d.Owner.Mid,
				UploaderPic: normalizeURLScheme(d.Owner.Face),
			}
			if pg.CID == targetCID {
				res.HighlightIdx = len(res.Episodes)
			}
			res.Episodes = append(res.Episodes, item)
		}
		return res, nil
	}

	// Case 3: Single video.
	res.Episodes = []*Episode{{
		Attribute:   AttrVideo | AttrNormal,
		AID:         d.AID,
		BVID:        d.BVID,
		CID:         d.CID,
		Title:       d.Title,
		Number:      "1",
		Cover:       normalizeURLScheme(d.Pic),
		Badge:       defaultBadge,
		Duration:    d.Duration,
		PubTime:     d.PubDate,
		URL:         "https://www.bilibili.com/video/" + d.BVID,
		Description: d.Desc,
		Uploader:    d.Owner.Name,
		UploaderUID: d.Owner.Mid,
		UploaderPic: normalizeURLScheme(d.Owner.Face),
	}}
	return res, nil
}

func (c *Client) parseInteractiveVideo(ctx context.Context, aid int64, bvid string, rootCID int64, title, desc, pic string, pubdate int64, upower bool, ownerName string, ownerMid int64, ownerFace string) (*ParseResult, error) {
	playerURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/player/wbi/v2", map[string]string{
		"aid":              strconv.FormatInt(aid, 10),
		"cid":              strconv.FormatInt(rootCID, 10),
		"isGaiaAvoided":    "false",
		"web_location":     "1315873",
		"dm_img_list":      "[]",
		"dm_img_str":       "V2ViR0wgMS4wIChPcGVuR0wgRVMgMi4wIENocm9taXVtKQ",
		"dm_cover_img_str": "QU5HTEUgKE5WSURJQSwgTlZJRElBIEdlRm9yY2UgUlRYIDQwNjAgTGFwdG9wIEdQVSAoMHgwMDAwMjhFMCkgRGlyZWN0M0QxMSB2c181XzAgcHNfNV8wLCBEM0QxMSlHb29nbGUgSW5jLiAoTlZJRElBKQ",
		"dm_img_inter":     `{"ds":[],"wh":[5073,6031,29],"of":[206,412,206]}`,
	})
	if err != nil {
		return nil, err
	}
	var pv2 struct {
		Code int `json:"code"`
		Data struct {
			Interaction struct {
				GraphVersion int64 `json:"graph_version"`
			} `json:"interaction"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, playerURL, &pv2); err != nil {
		return nil, err
	}
	graphVer := pv2.Data.Interaction.GraphVersion
	if graphVer == 0 {
		return nil, errors.New("无法获取互动视频分支图版本号")
	}

	type queueItem struct {
		cid    int64
		edgeID int64
	}
	queue := []queueItem{{cid: rootCID, edgeID: 0}}
	visitedStates := map[queueItem]bool{}
	seenCIDs := map[int64]bool{}

	badge := ""
	if upower {
		badge = "充电专属"
	}
	res := &ParseResult{
		Title:         title,
		Category:      "互动视频",
		ParserType:    "video",
		SourceURL:     "https://www.bilibili.com/video/" + bvid,
		IsInteractive: true,
	}

	// Cap BFS at 60 nodes to stay safe against huge graphs.
	for len(queue) > 0 && len(res.Episodes) < 60 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		cur := queue[0]
		queue = queue[1:]
		if visitedStates[cur] {
			continue
		}
		visitedStates[cur] = true

		edgeURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/stein/edgeinfo_v2", map[string]string{
			"bvid":          bvid,
			"graph_version": strconv.FormatInt(graphVer, 10),
			"edge_id":       strconv.FormatInt(cur.edgeID, 10),
		})
		if err != nil {
			continue
		}
		var edgeResp struct {
			Code int `json:"code"`
			Data struct {
				Title     string `json:"title"`
				StoryList []struct {
					Title string `json:"title"`
				} `json:"story_list"`
				Edges struct {
					Questions []struct {
						Choices []struct {
							ID     int64  `json:"id"`
							CID    int64  `json:"cid"`
							Option string `json:"option"`
						} `json:"choices"`
					} `json:"questions"`
				} `json:"edges"`
			} `json:"data"`
		}
		if err := c.GetJSON(ctx, edgeURL, &edgeResp); err != nil || edgeResp.Code != 0 {
			continue
		}
		nodeTitle := edgeResp.Data.Title
		if nodeTitle == "" && len(edgeResp.Data.StoryList) > 0 {
			nodeTitle = edgeResp.Data.StoryList[0].Title
		}
		if nodeTitle == "" {
			nodeTitle = fmt.Sprintf("分支 %d", len(res.Episodes)+1)
		}
		if !seenCIDs[cur.cid] {
			seenCIDs[cur.cid] = true
			res.Episodes = append(res.Episodes, &Episode{
				Attribute:       AttrVideo | AttrInteractive,
				AID:             aid,
				BVID:            bvid,
				CID:             cur.cid,
				Title:           nodeTitle,
				ParentTitle:     title,
				CollectionTitle: title,
				Number:          strconv.Itoa(len(res.Episodes) + 1),
				Cover:           pic,
				Badge:           badge,
				PubTime:         pubdate,
				URL:             "https://www.bilibili.com/video/" + bvid,
				Description:     desc,
				Uploader:        ownerName,
				UploaderUID:     ownerMid,
				UploaderPic:     ownerFace,
			})
		}
		for _, q := range edgeResp.Data.Edges.Questions {
			for _, ch := range q.Choices {
				if ch.CID > 0 {
					nxt := queueItem{cid: ch.CID, edgeID: ch.ID}
					if !visitedStates[nxt] {
						queue = append(queue, nxt)
					}
				}
			}
		}
	}
	return res, nil
}

// --- 2. Bangumi / Movie / Documentary ---

func (c *Client) parseBangumi(ctx context.Context, rawURL string, filterEPID int64) (*ParseResult, error) {
	var param string
	var currentEPID int64
	if m := reEPID.FindStringSubmatch(rawURL); len(m) == 2 {
		param = "ep_id=" + m[1]
		currentEPID, _ = strconv.ParseInt(m[1], 10, 64)
	} else if m := reSSID.FindStringSubmatch(rawURL); len(m) == 2 {
		param = "season_id=" + m[1]
	} else if m := reMDID.FindStringSubmatch(rawURL); len(m) == 2 {
		var mdResp struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Result  struct {
				Media struct {
					SeasonID int64 `json:"season_id"`
				} `json:"media"`
			} `json:"result"`
		}
		if err := c.GetJSON(ctx, "https://api.bilibili.com/pgc/review/user?media_id="+m[1], &mdResp); err != nil {
			return nil, err
		}
		if mdResp.Code != 0 {
			return nil, &APIError{Code: mdResp.Code, Message: mdResp.Message}
		}
		param = fmt.Sprintf("season_id=%d", mdResp.Result.Media.SeasonID)
	} else {
		return nil, fmt.Errorf("无法从番剧链接提取 ep/ss/md 编号: %s", rawURL)
	}

	type pgcEp struct {
		AID       int64  `json:"aid"`
		BVID      string `json:"bvid"`
		CID       int64  `json:"cid"`
		EPID      int64  `json:"ep_id"`
		Title     string `json:"title"`
		ShowTitle string `json:"show_title"`
		LongTitle string `json:"long_title"`
		Cover     string `json:"cover"`
		Badge     string `json:"badge"`
		Duration  int    `json:"duration"` // ms
		PubTime   int64  `json:"pub_time"`
		Link      string `json:"link"`
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Result  struct {
			Type        int      `json:"type"`
			SeasonID    int64    `json:"season_id"`
			MediaID     int64    `json:"media_id"`
			SeasonTitle string   `json:"season_title"`
			Title       string   `json:"title"`
			Evaluate    string   `json:"evaluate"`
			Cover       string   `json:"cover"`
			Actors      string   `json:"actors"`
			Styles      []string `json:"styles"`
			Areas       []struct {
				Name string `json:"name"`
			} `json:"areas"`
			Publish struct {
				PubTime string `json:"pub_time"`
			} `json:"publish"`
			Rating *struct {
				Score float64 `json:"score"`
				Count int     `json:"count"`
			} `json:"rating"`
			NewEp struct {
				IsNew int `json:"is_new"`
			} `json:"new_ep"`
			Series struct {
				SeriesTitle string `json:"series_title"`
			} `json:"series"`
			UpInfo *struct {
				Mid    int64  `json:"mid"`
				Uname  string `json:"uname"`
				Avatar string `json:"avatar"`
			} `json:"up_info"`
			Seasons []struct {
				SeasonID    int64  `json:"season_id"`
				SeasonTitle string `json:"season_title"`
			} `json:"seasons"`
			Episodes []pgcEp `json:"episodes"`
			Section  []struct {
				Title    string  `json:"title"`
				Episodes []pgcEp `json:"episodes"`
			} `json:"section"`
		} `json:"result"`
	}
	if err := c.GetJSON(ctx, "https://api.bilibili.com/pgc/view/web/season?"+param, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	r := resp.Result
	cat := BangumiTypeName(r.Type)
	seasonTitle := r.SeasonTitle
	if seasonTitle == "" {
		seasonTitle = r.Title
	}

	var areas []string
	for _, a := range r.Areas {
		if a.Name != "" {
			areas = append(areas, a.Name)
		}
	}
	styles := append([]string(nil), r.Styles...)
	styles = append(styles, "Bilibili "+cat)

	var premiered int64
	if r.Publish.PubTime != "" {
		if t, perr := time.ParseInLocation("2006-01-02 15:04:05", r.Publish.PubTime, time.Local); perr == nil {
			premiered = t.Unix()
		}
	}
	seasonNum := 1
	var seasons []SeasonLink
	for i, s := range r.Seasons {
		if s.SeasonID == r.SeasonID {
			seasonNum = i + 1
		}
		seasons = append(seasons, SeasonLink{
			Title:    s.SeasonTitle,
			SeasonID: s.SeasonID,
			URL:      fmt.Sprintf("https://www.bilibili.com/bangumi/play/ss%d", s.SeasonID),
			Current:  s.SeasonID == r.SeasonID,
		})
	}

	var uploader, uploaderPic string
	var uploaderUID int64
	if r.UpInfo != nil {
		uploader = r.UpInfo.Uname
		uploaderUID = r.UpInfo.Mid
		uploaderPic = normalizeURLScheme(r.UpInfo.Avatar)
	}
	var rating float64
	var ratingVotes int
	if r.Rating != nil {
		rating = r.Rating.Score
		ratingVotes = r.Rating.Count
	}

	epNumMap := map[int64]int{}
	epCounter := 0
	for _, ep := range r.Episodes {
		if ep.Badge != "预告" {
			epCounter++
			epNumMap[ep.CID] = epCounter
		}
	}

	type secBlock struct {
		title string
		eps   []pgcEp
	}
	blocks := []secBlock{{title: "正片", eps: r.Episodes}}
	for _, sec := range r.Section {
		valid := true
		for _, ep := range sec.Episodes {
			if ep.BVID == "" || ep.CID == 0 {
				valid = false
				break
			}
		}
		if valid && len(sec.Episodes) > 0 {
			blocks = append(blocks, secBlock{title: sec.Title, eps: sec.Episodes})
		}
	}

	res := &ParseResult{
		Title:      seasonTitle,
		Category:   cat,
		ParserType: "bangumi",
		SourceURL:  fmt.Sprintf("https://www.bilibili.com/bangumi/play/ss%d", r.SeasonID),
		Seasons:    seasons,
	}

	idx := 0
	for _, blk := range blocks {
		for _, ep := range blk.eps {
			if filterEPID > 0 && ep.EPID != filterEPID {
				continue
			}
			idx++
			t := ep.ShowTitle
			if t == "" {
				t = ep.Title
				if ep.LongTitle != "" {
					t = t + " " + ep.LongTitle
				}
			}
			item := &Episode{
				Attribute:     AttrBangumi,
				AID:           ep.AID,
				BVID:          ep.BVID,
				CID:           ep.CID,
				EPID:          ep.EPID,
				SeasonID:      r.SeasonID,
				MediaID:       r.MediaID,
				Title:         t,
				EpisodeTitle:  t,
				SeriesTitle:   r.Series.SeriesTitle,
				SeasonTitle:   seasonTitle,
				SectionTitle:  blk.title,
				SectionGroup:  blk.title,
				Number:        strconv.Itoa(idx),
				EpisodeNumber: epNumMap[ep.CID],
				SeasonNumber:  seasonNum,
				Cover:         normalizeURLScheme(ep.Cover),
				Poster:        normalizeURLScheme(r.Cover),
				Badge:         ep.Badge,
				Duration:      ep.Duration / 1000,
				PubTime:       ep.PubTime,
				Premiered:     premiered,
				URL:           ep.Link,
				Description:   r.Evaluate,
				EpisodePlot:   fmt.Sprintf("《%s》%s", seasonTitle, t),
				Uploader:      uploader,
				UploaderUID:   uploaderUID,
				UploaderPic:   uploaderPic,
				Areas:         areas,
				Styles:        styles,
				Actors:        r.Actors,
				Rating:        rating,
				RatingVotes:   ratingVotes,
				Ongoing:       r.NewEp.IsNew != 0,
			}
			if currentEPID > 0 && ep.EPID == currentEPID {
				res.HighlightIdx = len(res.Episodes)
			}
			res.Episodes = append(res.Episodes, item)
		}
	}
	return res, nil
}

// --- 3. Cheese / Course ---

func (c *Client) parseCheese(ctx context.Context, rawURL string) (*ParseResult, error) {
	var param string
	var currentEPID int64
	if m := reEPID.FindStringSubmatch(rawURL); len(m) == 2 {
		param = "ep_id=" + m[1]
		currentEPID, _ = strconv.ParseInt(m[1], 10, 64)
	} else if m := reSSID.FindStringSubmatch(rawURL); len(m) == 2 {
		param = "season_id=" + m[1]
	} else {
		return nil, fmt.Errorf("无法从课程链接提取 ep/ss 编号: %s", rawURL)
	}

	rawBytes, err := c.GetBytes(ctx, "https://api.bilibili.com/pugv/view/web/season/v2?"+param)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			SeasonID int64  `json:"season_id"`
			Title    string `json:"title"`
			Subtitle string `json:"subtitle"`
			Cover    string `json:"cover"`
			UpInfo   struct {
				Mid    int64  `json:"mid"`
				Uname  string `json:"uname"`
				Avatar string `json:"avatar"`
			} `json:"up_info"`
			Sections []struct {
				Title    string `json:"title"`
				Episodes []struct {
					ID              int64  `json:"id"`
					AID             int64  `json:"aid"`
					CID             int64  `json:"cid"`
					Title           string `json:"title"`
					Subtitle        string `json:"subtitle"`
					PlayWaySubtitle string `json:"play_way_subtitle"`
					Cover           string `json:"cover"`
					Duration        int    `json:"duration"`
					ReleaseDate     int64  `json:"release_date"`
					Status          int    `json:"status"`
					Label           string `json:"label"`
				} `json:"episodes"`
			} `json:"sections"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBytes, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	d := resp.Data

	var premiered int64
	if m := reRelDate.FindSubmatch(rawBytes); len(m) == 2 {
		premiered, _ = strconv.ParseInt(string(m[1]), 10, 64)
	}

	res := &ParseResult{
		Title:      d.Title,
		Category:   "课程",
		ParserType: "cheese",
		SourceURL:  fmt.Sprintf("https://www.bilibili.com/cheese/play/ss%d", d.SeasonID),
	}

	idx := 0
	for _, sec := range d.Sections {
		for _, ep := range sec.Episodes {
			idx++
			badge := ep.Label
			if badge == "" {
				switch ep.Status {
				case 1:
					badge = "全集试看"
				case 2:
					badge = "付费"
				case 3:
					badge = "部分试看"
				}
			}
			plot := ep.Subtitle
			if ep.PlayWaySubtitle != "" && ep.Subtitle != "" {
				plot = ep.PlayWaySubtitle + " · " + ep.Subtitle
			}
			item := &Episode{
				Attribute:     AttrCheese,
				AID:           ep.AID,
				CID:           ep.CID,
				EPID:          ep.ID,
				SeasonID:      d.SeasonID,
				Title:         ep.Title,
				EpisodeTitle:  ep.Title,
				SeriesTitle:   d.Title,
				SeasonTitle:   d.Title,
				SectionTitle:  sec.Title,
				SectionGroup:  sec.Title,
				Number:        strconv.Itoa(idx),
				EpisodeNumber: idx,
				Cover:         normalizeURLScheme(ep.Cover),
				Poster:        normalizeURLScheme(d.Cover),
				Badge:         badge,
				Duration:      ep.Duration,
				PubTime:       ep.ReleaseDate,
				Premiered:     premiered,
				URL:           fmt.Sprintf("https://www.bilibili.com/cheese/play/ep%d", ep.ID),
				Description:   d.Subtitle,
				EpisodePlot:   plot,
				Uploader:      d.UpInfo.Uname,
				UploaderUID:   d.UpInfo.Mid,
				UploaderPic:   normalizeURLScheme(d.UpInfo.Avatar),
				Styles:        []string{"Bilibili 课堂"},
			}
			if currentEPID > 0 && ep.ID == currentEPID {
				res.HighlightIdx = len(res.Episodes)
			}
			res.Episodes = append(res.Episodes, item)
		}
	}
	return res, nil
}

// --- 4. Mall Lesson Course ---

func (c *Client) parseLesson(ctx context.Context, rawURL string) (*ParseResult, error) {
	if err := c.EnsureLoggedIn(); err != nil {
		return nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	courseID, err1 := strconv.ParseInt(q.Get("courseId"), 10, 64)
	lessonID, err2 := strconv.ParseInt(q.Get("lessonId"), 10, 64)
	itemID, err3 := strconv.ParseInt(q.Get("itemId"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, errors.New("会员购课程链接缺少有效的 courseId/lessonId/itemId 参数")
	}

	payload, _ := json.Marshal(map[string]int64{
		"courseId": courseID,
		"lessonId": lessonID,
		"itemId":   itemID,
	})
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			LessonName   string `json:"lessonName"`
			ItemsName    string `json:"itemsName"`
			LocationInfo struct {
				SectionID int64 `json:"sectionId"`
			} `json:"locationInfo"`
			ChapterList []struct {
				ChapterName string `json:"chapterName"`
				SectionList []struct {
					SectionID     int64  `json:"sectionId"`
					LessonID      int64  `json:"lessonId"`
					SectionIndex  int    `json:"sectionIndex"`
					SectionName   string `json:"sectionName"`
					VideoTime     int    `json:"videoTime"` // ms
					HasWatchRight bool   `json:"hasWatchRight"`
					CouldPreview  bool   `json:"couldPreview"`
				} `json:"sectionList"`
			} `json:"chapterList"`
		} `json:"data"`
	}
	if err := c.PostRawJSON(ctx, "https://mall.bilibili.com/mall-search-items/items/course/h5/detail", payload, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	d := resp.Data
	courseTitle := d.LessonName
	if courseTitle == "" {
		courseTitle = d.ItemsName
	}

	res := &ParseResult{
		Title:      courseTitle,
		Category:   "会员购课程",
		ParserType: "lesson",
		SourceURL:  rawURL,
	}

	idx := 0
	for _, ch := range d.ChapterList {
		chapTitle := strings.TrimSpace(ch.ChapterName)
		for _, sec := range ch.SectionList {
			if sec.SectionID == 0 || sec.VideoTime == 0 {
				continue
			}
			idx++
			secLessonID := sec.LessonID
			if secLessonID == 0 {
				secLessonID = lessonID
			}
			epNum := sec.SectionIndex
			if epNum == 0 {
				epNum = idx
			}
			badge := ""
			if !sec.HasWatchRight {
				if sec.CouldPreview {
					badge = "试看"
				} else {
					badge = "付费"
				}
			}
			secTitle := chapTitle
			if secTitle == "" {
				secTitle = courseTitle
			}
			item := &Episode{
				Attribute:     AttrLesson,
				CourseID:      courseID,
				LessonID:      secLessonID,
				ItemID:        itemID,
				SectionID:     sec.SectionID,
				SeasonID:      lessonID,
				Title:         sec.SectionName,
				EpisodeTitle:  sec.SectionName,
				SeriesTitle:   courseTitle,
				SeasonTitle:   courseTitle,
				SectionTitle:  secTitle,
				SectionGroup:  chapTitle,
				Number:        strconv.Itoa(epNum),
				EpisodeNumber: epNum,
				Badge:         badge,
				Duration:      sec.VideoTime / 1000,
				EpisodePlot:   chapTitle,
				URL:           fmt.Sprintf("https://mall.bilibili.com/lesson/play?courseId=%d&lessonId=%d&itemId=%d", courseID, secLessonID, itemID),
				Styles:        []string{"Bilibili 课堂"},
			}
			if sec.SectionID == d.LocationInfo.SectionID {
				res.HighlightIdx = len(res.Episodes)
			}
			res.Episodes = append(res.Episodes, item)
		}
	}
	return res, nil
}

// --- 5. Audio (au / am) ---

func (c *Client) parseAudio(ctx context.Context, rawURL string) (*ParseResult, error) {
	cleaned := strings.ReplaceAll(rawURL, "audio", "")
	type songItem struct {
		ID        int64  `json:"id"`
		Title     string `json:"title"`
		Author    string `json:"author"`
		Cover     string `json:"cover"`
		Duration  int    `json:"duration"`
		PassTime  int64  `json:"passtime"`
		Statistic struct {
			SID int64 `json:"sid"`
		} `json:"statistic"`
	}

	if m := reAMID.FindStringSubmatch(cleaned); len(m) == 2 {
		sid := m[1]
		var listResp struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				Data []songItem `json:"data"`
			} `json:"data"`
		}
		if err := c.GetJSON(ctx, "https://www.bilibili.com/audio/music-service-c/web/song/of-menu?sid="+sid+"&pn=1&ps=100", &listResp); err != nil {
			return nil, err
		}
		if listResp.Code != 0 {
			return nil, &APIError{Code: listResp.Code, Message: listResp.Msg}
		}
		var infoResp struct {
			Data struct {
				Title string `json:"title"`
			} `json:"data"`
		}
		_ = c.GetJSON(ctx, "https://www.bilibili.com/audio/music-service-c/web/menu/info?sid="+sid, &infoResp)
		menuTitle := infoResp.Data.Title
		if menuTitle == "" {
			menuTitle = "歌单 am" + sid
		}
		res := &ParseResult{
			Title:      menuTitle,
			Category:   "音乐歌单",
			ParserType: "audio",
			SourceURL:  "https://www.bilibili.com/audio/am" + sid,
		}
		for i, s := range listResp.Data.Data {
			songID := s.Statistic.SID
			if songID == 0 {
				songID = s.ID
			}
			res.Episodes = append(res.Episodes, &Episode{
				Attribute:   AttrAudio,
				SID:         songID,
				Title:       s.Title,
				SourceTitle: menuTitle,
				Uploader:    s.Author,
				Cover:       normalizeURLScheme(s.Cover),
				Duration:    s.Duration,
				PubTime:     s.PassTime,
				Number:      strconv.Itoa(i + 1),
				URL:         fmt.Sprintf("https://www.bilibili.com/audio/au%d", songID),
			})
		}
		return res, nil
	}

	if m := reAUID.FindStringSubmatch(cleaned); len(m) == 2 {
		sid := m[1]
		var songResp struct {
			Code int      `json:"code"`
			Msg  string   `json:"msg"`
			Data songItem `json:"data"`
		}
		if err := c.GetJSON(ctx, "https://www.bilibili.com/audio/music-service-c/web/song/info?sid="+sid, &songResp); err != nil {
			return nil, err
		}
		if songResp.Code != 0 {
			return nil, &APIError{Code: songResp.Code, Message: songResp.Msg}
		}
		s := songResp.Data
		songID := s.Statistic.SID
		if songID == 0 {
			songID, _ = strconv.ParseInt(sid, 10, 64)
		}
		return &ParseResult{
			Title:      s.Title,
			Category:   "音乐",
			ParserType: "audio",
			SourceURL:  fmt.Sprintf("https://www.bilibili.com/audio/au%d", songID),
			Episodes: []*Episode{{
				Attribute: AttrAudio,
				SID:       songID,
				Title:     s.Title,
				Uploader:  s.Author,
				Cover:     normalizeURLScheme(s.Cover),
				Duration:  s.Duration,
				PubTime:   s.PassTime,
				Number:    "1",
				URL:       fmt.Sprintf("https://www.bilibili.com/audio/au%d", songID),
			}},
		}, nil
	}
	return nil, fmt.Errorf("无法从音频链接提取 au/am 编号: %s", rawURL)
}

// --- 6. User Space ---

func (c *Client) fetchUserName(ctx context.Context, mid int64) string {
	c.unameCacheMu.RLock()
	if name, ok := c.unameCache[mid]; ok {
		c.unameCacheMu.RUnlock()
		return name
	}
	c.unameCacheMu.RUnlock()

	var card struct {
		Code int `json:"code"`
		Data struct {
			Card struct {
				Name string `json:"name"`
			} `json:"card"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, fmt.Sprintf("https://api.bilibili.com/x/web-interface/card?mid=%d", mid), &card); err == nil && card.Code == 0 && card.Data.Card.Name != "" {
		c.unameCacheMu.Lock()
		c.unameCache[mid] = card.Data.Card.Name
		c.unameCacheMu.Unlock()
		return card.Data.Card.Name
	}
	return fmt.Sprintf("UID_%d", mid)
}

func (c *Client) parseSpace(ctx context.Context, rawURL string, page int) (*ParseResult, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	m := rePathNum.FindStringSubmatch(u.Path)
	if len(m) < 2 {
		return nil, fmt.Errorf("无法从空间链接提取 UID: %s", rawURL)
	}
	mid, _ := strconv.ParseInt(m[1], 10, 64)
	keyword := ExtractSearchKeyword(rawURL, "space")

	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/space/wbi/arc/search", map[string]string{
		"pn":               strconv.Itoa(page),
		"ps":               "40",
		"tid":              "0",
		"special_type":     "",
		"order":            "pubdate",
		"mid":              strconv.FormatInt(mid, 10),
		"index":            "0",
		"keyword":          keyword,
		"order_avoided":    "true",
		"platform":         "web",
		"web_location":     "333.1387",
		"dm_img_list":      "[]",
		"dm_img_str":       "V2ViR0wgMS4wIChPcGVuR0wgRVMgMi4wIENocm9taXVtKQ",
		"dm_cover_img_str": "QU5HTEUgKE5WSURJQSwgTlZJRElBIEdlRm9yY2UgUlRYIDQwNjAgTGFwdG9wIEdQVSAoMHgwMDAwMjhFMCkgRGlyZWN0M0QxMSB2c181XzAgcHNfNV8wLCBEM0QxMSlHb29nbGUgSW5jLiAoTlZJRElBKQ",
		"dm_img_inter":     `{"ds":[],"wh":[3688,4546,12],"of":[119,238,119]}`,
	})
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Page struct {
				Count int `json:"count"`
			} `json:"page"`
			List struct {
				VList []struct {
					AID           int64  `json:"aid"`
					BVID          string `json:"bvid"`
					Title         string `json:"title"`
					Pic           string `json:"pic"`
					Length        string `json:"length"`
					Created       int64  `json:"created"`
					Author        string `json:"author"`
					IsChargingArc bool   `json:"is_charging_arc"`
					IsLessonVideo int    `json:"is_lesson_video"`
					IsUnionVideo  int    `json:"is_union_video"`
					SeasonID      int64  `json:"season_id"`
				} `json:"vlist"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	ownerName := c.fetchUserName(ctx, mid)
	title := ownerName
	if keyword != "" {
		title += " - 搜索: " + keyword
	}
	totalPages := max(1, int(math.Ceil(float64(resp.Data.Page.Count)/40.0)))
	res := &ParseResult{
		Title:         title,
		Category:      "UP主空间",
		ParserType:    "space",
		SourceURL:     rawURL,
		Pagination:    true,
		CurrentPage:   page,
		TotalPages:    totalPages,
		TotalItems:    resp.Data.Page.Count,
		ServerSearch:  true,
		SearchKeyword: keyword,
	}
	for i, ep := range resp.Data.List.VList {
		attr := AttrVideo | AttrSpace | AttrNeedParse
		badge := ""
		if ep.IsChargingArc {
			badge = "充电专属"
		} else if ep.IsLessonVideo != 0 {
			attr = AttrCheese | AttrSpace | AttrNeedParse
			badge = "课程"
		} else if ep.IsUnionVideo != 0 {
			badge = "合作"
		}
		res.Episodes = append(res.Episodes, &Episode{
			Attribute:    attr,
			AID:          ep.AID,
			BVID:         ep.BVID,
			EPID:         ep.SeasonID,
			Title:        ep.Title,
			Number:       strconv.Itoa((page-1)*40 + i + 1),
			Cover:        normalizeURLScheme(ep.Pic),
			Badge:        badge,
			Duration:     ParseDurationString(ep.Length),
			PubTime:      ep.Created,
			URL:          "https://www.bilibili.com/video/" + ep.BVID,
			Uploader:     ep.Author,
			UploaderUID:  mid,
			SpaceOwner:   ownerName,
			SpaceOwnerID: mid,
		})
	}
	return res, nil
}

// --- 7. Favorites Folder ---

func (c *Client) parseFavlist(ctx context.Context, rawURL string, page int) (*ParseResult, error) {
	var mediaID string
	if m := reFID.FindStringSubmatch(rawURL); len(m) == 2 {
		mediaID = m[1]
	} else if m := reMLID.FindStringSubmatch(rawURL); len(m) == 2 {
		mediaID = m[1]
	} else {
		return nil, fmt.Errorf("无法从收藏夹链接提取 fid/ml 编号: %s", rawURL)
	}
	keyword := ExtractSearchKeyword(rawURL, "favlist")

	q := url.Values{}
	q.Set("media_id", mediaID)
	q.Set("pn", strconv.Itoa(page))
	q.Set("ps", "40")
	q.Set("keyword", keyword)
	q.Set("order", "mtime")
	q.Set("type", "0")
	q.Set("tid", "0")
	q.Set("platform", "web")
	q.Set("web_location", "333.1387")

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Info struct {
				ID         int64  `json:"id"`
				Title      string `json:"title"`
				MediaCount int    `json:"media_count"`
				Upper      struct {
					Mid  int64  `json:"mid"`
					Name string `json:"name"`
				} `json:"upper"`
			} `json:"info"`
			Medias []struct {
				ID       int64  `json:"id"`
				BVID     string `json:"bvid"`
				Title    string `json:"title"`
				Intro    string `json:"intro"`
				Cover    string `json:"cover"`
				Duration int    `json:"duration"`
				Page     int    `json:"page"`
				PubTime  int64  `json:"pubtime"`
				FavTime  int64  `json:"fav_time"`
				Upper    struct {
					Mid  int64  `json:"mid"`
					Name string `json:"name"`
				} `json:"upper"`
				OGV *struct {
					TypeName string `json:"type_name"`
				} `json:"ogv"`
			} `json:"medias"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "https://api.bilibili.com/x/v3/fav/resource/list?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	info := resp.Data.Info
	title := info.Title
	if keyword != "" {
		title += " - 搜索: " + keyword
	}
	totalPages := max(1, int(math.Ceil(float64(info.MediaCount)/40.0)))
	res := &ParseResult{
		Title:         title,
		Category:      "收藏夹",
		ParserType:    "favlist",
		SourceURL:     rawURL,
		Pagination:    true,
		CurrentPage:   page,
		TotalPages:    totalPages,
		TotalItems:    info.MediaCount,
		ServerSearch:  true,
		SearchKeyword: keyword,
	}
	for i, ep := range resp.Data.Medias {
		attr := AttrVideo | AttrFavlist | AttrNeedParse
		badge := ""
		epTitle := ep.Title
		if ep.OGV != nil {
			attr = AttrBangumi | AttrFavlist | AttrNeedParse
			badge = ep.OGV.TypeName
			if ep.Intro != "" {
				epTitle = ep.Title + " - " + ep.Intro
			}
		} else if ep.Page > 1 {
			attr |= AttrFavoriteMultiPart
			badge = "分P"
		}
		res.Episodes = append(res.Episodes, &Episode{
			Attribute:        attr,
			BVID:             ep.BVID,
			EPID:             ep.ID,
			Title:            epTitle,
			Number:           strconv.Itoa((page-1)*40 + i + 1),
			PageCount:        ep.Page,
			Cover:            normalizeURLScheme(ep.Cover),
			Badge:            badge,
			Duration:         ep.Duration,
			PubTime:          ep.PubTime,
			FavTime:          ep.FavTime,
			URL:              "https://www.bilibili.com/video/" + ep.BVID,
			Uploader:         ep.Upper.Name,
			UploaderUID:      ep.Upper.Mid,
			FavoritesName:    info.Title,
			FavoritesID:      info.ID,
			FavoritesOwner:   info.Upper.Name,
			FavoritesOwnerID: info.Upper.Mid,
		})
	}
	return res, nil
}

// --- 8. Collection / Series List ---

func (c *Client) parseList(ctx context.Context, rawURL string, page int) (*ParseResult, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	midMatch := rePathNum.FindStringSubmatch(u.Path)
	if len(midMatch) < 2 {
		return nil, fmt.Errorf("无法从合集/列表链接提取 UID: %s", rawURL)
	}
	mid := midMatch[1]

	var seasonID, seriesID, currentBVID, seriesTitle string
	if tm := reListType.FindStringSubmatch(rawURL); len(tm) == 2 {
		if tm[1] == "season" {
			if m := reSeasonPath.FindStringSubmatch(rawURL); len(m) == 2 {
				seasonID = m[1]
			}
		} else {
			if m := reSeriesPath.FindStringSubmatch(rawURL); len(m) == 2 {
				seriesID = m[1]
			}
		}
	} else {
		sid := ""
		if m := reSID.FindStringSubmatch(rawURL); len(m) == 2 {
			sid = m[1]
		}
		bvid := ""
		if m := reBVIDQuery.FindStringSubmatch(rawURL); len(m) == 2 {
			bvid = m[1]
		}
		oid := ""
		if m := reOID.FindStringSubmatch(rawURL); len(m) == 2 {
			oid = m[1]
		}
		if bvid != "" || oid != "" {
			params := map[string]string{}
			if bvid != "" {
				params["bvid"] = bvid
			} else {
				params["aid"] = oid
			}
			if viewURL, verr := c.SignWBIURL(ctx, "https://api.bilibili.com/x/web-interface/wbi/view", params); verr == nil {
				var vr struct {
					Code int `json:"code"`
					Data struct {
						BVID      string `json:"bvid"`
						UGCSeason *struct {
							ID  int64 `json:"id"`
							Mid int64 `json:"mid"`
						} `json:"ugc_season"`
					} `json:"data"`
				}
				if c.GetJSON(ctx, viewURL, &vr) == nil && vr.Code == 0 {
					currentBVID = vr.Data.BVID
					if vr.Data.UGCSeason != nil && (sid == "" || strconv.FormatInt(vr.Data.UGCSeason.ID, 10) == sid) {
						mid = strconv.FormatInt(vr.Data.UGCSeason.Mid, 10)
						seasonID = strconv.FormatInt(vr.Data.UGCSeason.ID, 10)
					}
				}
			}
		}
		if seasonID == "" && sid != "" {
			var probe struct {
				Code int `json:"code"`
				Data struct {
					Meta struct {
						Name string `json:"name"`
					} `json:"meta"`
				} `json:"data"`
			}
			if c.GetJSON(ctx, fmt.Sprintf("https://api.bilibili.com/x/series/series?series_id=%s&web_location=333.1387", sid), &probe) == nil && probe.Code == 0 && probe.Data.Meta.Name != "" {
				seriesID = sid
				seriesTitle = probe.Data.Meta.Name
			} else {
				seasonID = sid
			}
		}
	}

	type arcItem struct {
		AID      int64  `json:"aid"`
		BVID     string `json:"bvid"`
		Title    string `json:"title"`
		Pic      string `json:"pic"`
		Duration int    `json:"duration"`
		PubDate  int64  `json:"pubdate"`
	}
	var archives []arcItem
	var total int
	var colTitle string

	if seasonID != "" {
		q := url.Values{}
		q.Set("mid", mid)
		q.Set("season_id", seasonID)
		q.Set("sort_reverse", "false")
		q.Set("page_size", "30")
		q.Set("page_num", strconv.Itoa(page))
		q.Set("web_location", "333.1387")
		var resp struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				Meta struct {
					Name  string `json:"name"`
					Title string `json:"title"`
				} `json:"meta"`
				Page struct {
					Total int `json:"total"`
				} `json:"page"`
				Archives []arcItem `json:"archives"`
			} `json:"data"`
		}
		if err := c.GetJSON(ctx, "https://api.bilibili.com/x/polymer/web-space/seasons_archives_list?"+q.Encode(), &resp); err != nil {
			return nil, err
		}
		if resp.Code != 0 {
			return nil, &APIError{Code: resp.Code, Message: resp.Message}
		}
		colTitle = resp.Data.Meta.Title
		if colTitle == "" {
			colTitle = resp.Data.Meta.Name
		}
		total = resp.Data.Page.Total
		archives = resp.Data.Archives
	} else if seriesID != "" {
		if seriesTitle == "" {
			var metaResp struct {
				Data struct {
					Meta struct {
						Name string `json:"name"`
					} `json:"meta"`
				} `json:"data"`
			}
			_ = c.GetJSON(ctx, fmt.Sprintf("https://api.bilibili.com/x/series/series?series_id=%s&web_location=333.1387", seriesID), &metaResp)
			seriesTitle = metaResp.Data.Meta.Name
		}
		q := url.Values{}
		q.Set("mid", mid)
		q.Set("current_mid", "0")
		q.Set("series_id", seriesID)
		q.Set("only_normal", "true")
		q.Set("sort", "desc")
		q.Set("ps", "30")
		q.Set("pn", strconv.Itoa(page))
		q.Set("web_location", "333.1387")
		var resp struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				Page struct {
					Total int `json:"total"`
				} `json:"page"`
				Archives []arcItem `json:"archives"`
			} `json:"data"`
		}
		if err := c.GetJSON(ctx, "https://api.bilibili.com/x/series/archives?"+q.Encode(), &resp); err != nil {
			return nil, err
		}
		if resp.Code != 0 {
			return nil, &APIError{Code: resp.Code, Message: resp.Message}
		}
		colTitle = seriesTitle
		total = resp.Data.Page.Total
		archives = resp.Data.Archives
	} else {
		return nil, errors.New("无效的合集或播放列表链接")
	}

	totalPages := max(1, int(math.Ceil(float64(total)/30.0)))
	res := &ParseResult{
		Title:       colTitle,
		Category:    "合集列表",
		ParserType:  "list",
		SourceURL:   rawURL,
		Pagination:  true,
		CurrentPage: page,
		TotalPages:  totalPages,
		TotalItems:  total,
	}
	for i, ep := range archives {
		item := &Episode{
			Attribute:       AttrCollectionList | AttrCollection | AttrVideo | AttrNeedParse,
			AID:             ep.AID,
			BVID:            ep.BVID,
			Title:           ep.Title,
			CollectionTitle: colTitle,
			Number:          strconv.Itoa((page-1)*30 + i + 1),
			Cover:           normalizeURLScheme(ep.Pic),
			Duration:        ep.Duration,
			PubTime:         ep.PubDate,
			URL:             "https://www.bilibili.com/video/" + ep.BVID,
		}
		if currentBVID != "" && strings.EqualFold(ep.BVID, currentBVID) {
			res.HighlightIdx = len(res.Episodes)
		}
		res.Episodes = append(res.Episodes, item)
	}
	return res, nil
}

// --- 9. Popular / Weekly ---

func (c *Client) parsePopular(ctx context.Context, rawURL string) (*ParseResult, error) {
	num := ""
	if m := reWeeklyNum.FindStringSubmatch(rawURL); len(m) == 2 {
		num = m[1]
	} else {
		// Fetch latest weekly number when not specified in URL.
		var listResp struct {
			Code int `json:"code"`
			Data struct {
				List []struct {
					Number int `json:"number"`
				} `json:"list"`
			} `json:"data"`
		}
		if err := c.GetJSON(ctx, "https://api.bilibili.com/x/web-interface/popular/series/list", &listResp); err == nil && listResp.Code == 0 && len(listResp.Data.List) > 0 {
			num = strconv.Itoa(listResp.Data.List[0].Number)
		}
	}
	if num == "" {
		return nil, errors.New("无法确定每周必看期数")
	}
	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/web-interface/popular/series/one", map[string]string{
		"number":       num,
		"web_location": "333.934",
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Config struct {
				Label string `json:"label"`
			} `json:"config"`
			List []struct {
				AID      int64  `json:"aid"`
				BVID     string `json:"bvid"`
				CID      int64  `json:"cid"`
				Title    string `json:"title"`
				Pic      string `json:"pic"`
				Duration int    `json:"duration"`
				PubDate  int64  `json:"pubdate"`
				Owner    struct {
					Mid  int64  `json:"mid"`
					Name string `json:"name"`
					Face string `json:"face"`
				} `json:"owner"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	label := resp.Data.Config.Label
	res := &ParseResult{
		Title:      label,
		Category:   "每周必看",
		ParserType: "popular",
		SourceURL:  "https://www.bilibili.com/v/popular/weekly?num=" + num,
	}
	for i, ep := range resp.Data.List {
		res.Episodes = append(res.Episodes, &Episode{
			Attribute:   AttrVideo | AttrWeekly,
			AID:         ep.AID,
			BVID:        ep.BVID,
			CID:         ep.CID,
			Title:       ep.Title,
			SourceTitle: label,
			Number:      strconv.Itoa(i + 1),
			Cover:       normalizeURLScheme(ep.Pic),
			Duration:    ep.Duration,
			PubTime:     ep.PubDate,
			URL:         "https://www.bilibili.com/video/" + ep.BVID,
			Uploader:    ep.Owner.Name,
			UploaderUID: ep.Owner.Mid,
			UploaderPic: normalizeURLScheme(ep.Owner.Face),
		})
	}
	return res, nil
}

// --- 10. Watch Later ---

func (c *Client) parseWatchLater(ctx context.Context, rawURL string, page int) (*ParseResult, error) {
	if err := c.EnsureLoggedIn(); err != nil {
		return nil, err
	}
	keyword := ExtractSearchKeyword(rawURL, "watch_later")
	currentBVID := ""
	if m := reBVIDQuery.FindStringSubmatch(rawURL); len(m) == 2 {
		currentBVID = m[1]
	}

	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/v2/history/toview/web", map[string]string{
		"pn":           strconv.Itoa(page),
		"ps":           "20",
		"viewed":       "0",
		"key":          keyword,
		"asc":          "false",
		"need_split":   "true",
		"web_location": "333.881",
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Count int `json:"count"`
			List  []struct {
				AID      int64  `json:"aid"`
				BVID     string `json:"bvid"`
				CID      int64  `json:"cid"`
				Title    string `json:"title"`
				Pic      string `json:"pic"`
				Duration int    `json:"duration"`
				PubDate  int64  `json:"pubdate"`
				AddAt    int64  `json:"add_at"`
				PGCLabel string `json:"pgc_label"`
				Owner    struct {
					Mid  int64  `json:"mid"`
					Name string `json:"name"`
				} `json:"owner"`
				Bangumi *struct {
					EPID int64 `json:"ep_id"`
				} `json:"bangumi"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	title := "稍后再看"
	if keyword != "" {
		title += " - 搜索: " + keyword
	}
	totalPages := max(1, int(math.Ceil(float64(resp.Data.Count)/20.0)))
	res := &ParseResult{
		Title:         title,
		Category:      "稍后再看",
		ParserType:    "watch_later",
		SourceURL:     rawURL,
		Pagination:    true,
		CurrentPage:   page,
		TotalPages:    totalPages,
		TotalItems:    resp.Data.Count,
		ServerSearch:  true,
		SearchKeyword: keyword,
	}
	for i, ep := range resp.Data.List {
		attr := AttrVideo | AttrWatchLater | AttrNeedParse
		badge := ""
		var epID int64
		if ep.Bangumi != nil {
			attr = AttrBangumi | AttrWatchLater | AttrNeedParse
			badge = ep.PGCLabel
			epID = ep.Bangumi.EPID
		}
		item := &Episode{
			Attribute:   attr,
			AID:         ep.AID,
			BVID:        ep.BVID,
			CID:         ep.CID,
			EPID:        epID,
			Title:       ep.Title,
			SourceTitle: "稍后再看",
			Number:      strconv.Itoa((page-1)*20 + i + 1),
			Cover:       normalizeURLScheme(ep.Pic),
			Badge:       badge,
			Duration:    ep.Duration,
			PubTime:     ep.PubDate,
			FavTime:     ep.AddAt,
			URL:         "https://www.bilibili.com/video/" + ep.BVID,
			Uploader:    ep.Owner.Name,
			UploaderUID: ep.Owner.Mid,
		}
		if currentBVID != "" && strings.EqualFold(ep.BVID, currentBVID) {
			res.HighlightIdx = len(res.Episodes)
		}
		res.Episodes = append(res.Episodes, item)
	}
	return res, nil
}

// --- 11. History ---

func (c *Client) parseHistory(ctx context.Context, rawURL string, page int) (*ParseResult, error) {
	if err := c.EnsureLoggedIn(); err != nil {
		return nil, err
	}
	keyword := ExtractSearchKeyword(rawURL, "history")

	q := url.Values{}
	q.Set("pn", strconv.Itoa(page))
	q.Set("keyword", keyword)
	q.Set("business", "archive")
	q.Set("add_time_start", "0")
	q.Set("add_time_end", "0")
	q.Set("arc_max_duration", "0")
	q.Set("arc_min_duration", "0")
	q.Set("device_type", "0")
	q.Set("web_location", "333.1391")

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Page struct {
				Total int `json:"total"`
			} `json:"page"`
			List []struct {
				Title      string `json:"title"`
				ShowTitle  string `json:"show_title"`
				Cover      string `json:"cover"`
				Badge      string `json:"badge"`
				Duration   int    `json:"duration"`
				ViewAt     int64  `json:"view_at"`
				URI        string `json:"uri"`
				AuthorName string `json:"author_name"`
				AuthorMid  int64  `json:"author_mid"`
				History    struct {
					BVID     string `json:"bvid"`
					CID      int64  `json:"cid"`
					EPID     int64  `json:"epid"`
					Business string `json:"business"`
				} `json:"history"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "https://api.bilibili.com/x/web-interface/history/search?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	title := "历史记录"
	if keyword != "" {
		title += " - 搜索: " + keyword
	}
	totalPages := max(1, int(math.Ceil(float64(resp.Data.Page.Total)/20.0)))
	res := &ParseResult{
		Title:         title,
		Category:      "历史记录",
		ParserType:    "history",
		SourceURL:     rawURL,
		Pagination:    true,
		CurrentPage:   page,
		TotalPages:    totalPages,
		TotalItems:    resp.Data.Page.Total,
		ServerSearch:  true,
		SearchKeyword: keyword,
	}
	for i, ep := range resp.Data.List {
		var attr Attribute
		switch ep.History.Business {
		case "pgc":
			attr = AttrBangumi
		case "cheese":
			attr = AttrCheese
		default:
			attr = AttrVideo
		}
		attr |= AttrHistory | AttrNeedParse

		epTitle := ep.Title
		if ep.History.Business == "pgc" && ep.ShowTitle != "" {
			epTitle = ep.Title + " - " + ep.ShowTitle
		}
		badge := ep.Badge
		expired := ep.Duration == 0
		if expired {
			badge = "已失效"
		}
		u := ep.URI
		if u == "" && ep.History.BVID != "" {
			u = "https://www.bilibili.com/video/" + ep.History.BVID
		}
		res.Episodes = append(res.Episodes, &Episode{
			Attribute:   attr,
			BVID:        ep.History.BVID,
			CID:         ep.History.CID,
			EPID:        ep.History.EPID,
			Title:       epTitle,
			SourceTitle: "历史记录",
			Number:      strconv.Itoa((page-1)*20 + i + 1),
			Cover:       normalizeURLScheme(ep.Cover),
			Badge:       badge,
			Duration:    ep.Duration,
			ViewTime:    ep.ViewAt,
			URL:         u,
			Expired:     expired,
			Uploader:    ep.AuthorName,
			UploaderUID: ep.AuthorMid,
		})
	}
	return res, nil
}

// --- 12. User Favorites, Subscriptions & Followed Bangumi ---

// FetchUserFavorites lists the user's created favorite folders.
func (c *Client) FetchUserFavorites(ctx context.Context, uid int64) ([]FavoriteEntry, error) {
	if err := c.EnsureLoggedIn(); err != nil {
		return nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List []struct {
				ID         int64  `json:"id"`
				Mid        int64  `json:"mid"`
				Title      string `json:"title"`
				MediaCount int    `json:"media_count"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, fmt.Sprintf("https://api.bilibili.com/x/v3/fav/folder/created/list-all?up_mid=%d", uid), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	out := make([]FavoriteEntry, 0, len(resp.Data.List))
	for _, it := range resp.Data.List {
		out = append(out, FavoriteEntry{
			Title: it.Title,
			URL:   fmt.Sprintf("https://space.bilibili.com/%d/favlist?fid=%d", it.Mid, it.ID),
			Count: it.MediaCount,
			Meta:  fmt.Sprintf("%d 个内容", it.MediaCount),
		})
	}
	return out, nil
}

// FetchUserSubscriptions lists the user's collected/subscribed collections.
func (c *Client) FetchUserSubscriptions(ctx context.Context, uid int64) ([]FavoriteEntry, error) {
	if err := c.EnsureLoggedIn(); err != nil {
		return nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List []struct {
				ID         int64  `json:"id"`
				Mid        int64  `json:"mid"`
				Title      string `json:"title"`
				Cover      string `json:"cover"`
				MediaCount int    `json:"media_count"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, fmt.Sprintf("https://api.bilibili.com/x/v3/fav/folder/collected/list?pn=1&ps=50&up_mid=%d&platform=web&web_location=333.1387", uid), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, &APIError{Code: resp.Code, Message: resp.Message}
	}
	out := make([]FavoriteEntry, 0, len(resp.Data.List))
	for _, it := range resp.Data.List {
		out = append(out, FavoriteEntry{
			Title: it.Title,
			URL:   fmt.Sprintf("https://space.bilibili.com/%d/lists/%d?type=season", it.Mid, it.ID),
			Count: it.MediaCount,
			Cover: normalizeURLScheme(it.Cover),
			Meta:  fmt.Sprintf("%d 个视频", it.MediaCount),
		})
	}
	return out, nil
}

// FetchUserFollows lists the user's followed bangumi (followType=1) or cinema (followType=2).
func (c *Client) FetchUserFollows(ctx context.Context, uid int64, followType, page int) ([]FavoriteEntry, int, error) {
	if err := c.EnsureLoggedIn(); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	signedURL, err := c.SignWBIURL(ctx, "https://api.bilibili.com/x/space/bangumi/follow/list", map[string]string{
		"vmid":          strconv.FormatInt(uid, 10),
		"type":          strconv.Itoa(followType),
		"pn":            strconv.Itoa(page),
		"ps":            "24",
		"playform":      "web",
		"follow_status": "0",
		"web_location":  "333.1387",
	})
	if err != nil {
		return nil, 0, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Total int `json:"total"`
			List  []struct {
				SeasonID       int64  `json:"season_id"`
				Title          string `json:"title"`
				Cover          string `json:"cover"`
				Evaluate       string `json:"evaluate"`
				Progress       string `json:"progress"`
				SeasonTypeName string `json:"season_type_name"`
				Areas          []struct {
					Name string `json:"name"`
				} `json:"areas"`
				NewEp struct {
					IndexShow string `json:"index_show"`
				} `json:"new_ep"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, signedURL, &resp); err != nil {
		return nil, 0, err
	}
	if resp.Code != 0 {
		return nil, 0, &APIError{Code: resp.Code, Message: resp.Message}
	}
	out := make([]FavoriteEntry, 0, len(resp.Data.List))
	for _, it := range resp.Data.List {
		meta := it.SeasonTypeName
		if len(it.Areas) > 0 && it.Areas[0].Name != "" {
			meta += " · " + it.Areas[0].Name
		}
		if it.NewEp.IndexShow != "" {
			meta += " · " + it.NewEp.IndexShow
		}
		out = append(out, FavoriteEntry{
			Title:    it.Title,
			URL:      fmt.Sprintf("https://www.bilibili.com/bangumi/play/ss%d", it.SeasonID),
			Cover:    normalizeURLScheme(it.Cover),
			Meta:     meta,
			Progress: it.Progress,
			Desc:     it.Evaluate,
		})
	}
	return out, resp.Data.Total, nil
}
