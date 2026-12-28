package additional

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bili23-mygo/internal/bilibili"
)

// DownloadCover downloads the episode cover image with Bilibili's @.{ext} transcode suffix (3 retries).
func DownloadCover(ctx context.Context, client *bilibili.Client, dir, baseName, coverURL, format string) (string, error) {
	if strings.TrimSpace(coverURL) == "" {
		return "", nil
	}
	ext := strings.ToLower(format)
	if ext == "" {
		ext = "jpg"
	}
	targetURL := coverURL
	if !strings.Contains(targetURL, "@.") {
		targetURL = fmt.Sprintf("%s@.%s", coverURL, ext)
	}
	var data []byte
	var err error
	for range 3 {
		data, err = client.GetBytes(ctx, targetURL)
		if err == nil && len(data) > 0 {
			break
		}
	}
	if err != nil {
		// Fallback to original URL without transcode suffix.
		data, err = client.GetBytes(ctx, coverURL)
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	outPath := filepath.Join(dir, fmt.Sprintf("%s.%s", baseName, ext))
	return outPath, os.WriteFile(outPath, data, 0o644)
}

// WriteChaptersMetadata generates an FFmpeg ;FFMETADATA1 chapter file from player v2 view_points.
func WriteChaptersMetadata(dir, taskID string, points []ViewPoint, durationSec int) (string, error) {
	if len(points) == 0 {
		return "", nil
	}
	var sb strings.Builder
	sb.WriteString(";FFMETADATA1\n\n")
	written := 0
	for i, vp := range points {
		start := vp.From
		end := vp.To
		if end <= start {
			if i+1 < len(points) && points[i+1].From > start {
				end = points[i+1].From
			} else if durationSec > start {
				end = durationSec
			} else {
				continue
			}
		}
		fmt.Fprintf(&sb, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n\n",
			start*1000, end*1000, escapeFFMetadata(vp.Content))
		written++
	}
	if written == 0 {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	outPath := filepath.Join(dir, fmt.Sprintf("chapter_%s.txt", taskID))
	return outPath, os.WriteFile(outPath, []byte(sb.String()), 0o644)
}

func escapeFFMetadata(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch r {
		case '=', ';', '#', '\\', '\n':
			sb.WriteByte('\\')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// WriteMetadata scrapes tags/desc if needed and writes Kodi/Jellyfin/Emby NFO or JSON metadata.
func WriteMetadata(ctx context.Context, client *bilibili.Client, dir, baseName string, ep *bilibili.Episode, format string) ([]string, error) {
	if ep == nil {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	// Pre-enrich tags for UGC videos.
	if ep.Attribute.Has(bilibili.AttrVideo) && ep.BVID != "" && len(ep.Tags) == 0 {
		var tagResp struct {
			Code int `json:"code"`
			Data []struct {
				TagName string `json:"tag_name"`
			} `json:"data"`
		}
		if err := client.GetJSON(ctx, "https://api.bilibili.com/x/web-interface/view/detail/tag?bvid="+ep.BVID, &tagResp); err == nil && tagResp.Code == 0 {
			for _, t := range tagResp.Data {
				if t.TagName != "" {
					ep.Tags = append(ep.Tags, t.TagName)
				}
			}
		}
	}

	if strings.ToLower(format) == "json" {
		data, err := json.MarshalIndent(ep, "", "  ")
		if err != nil {
			return nil, err
		}
		p := filepath.Join(dir, baseName+".元数据.json")
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return nil, err
		}
		return []string{p}, nil
	}

	var written []string
	// Download poster.jpg if present and missing.
	if ep.Poster != "" {
		posterPath := filepath.Join(dir, "poster.jpg")
		if _, err := os.Stat(posterPath); os.IsNotExist(err) {
			if data, derr := client.GetBytes(ctx, ep.Poster+"@.jpg"); derr == nil && len(data) > 0 {
				if os.WriteFile(posterPath, data, 0o644) == nil {
					written = append(written, posterPath)
				}
			}
		}
	}

	if ep.Attribute.Has(bilibili.AttrBangumi) || ep.Attribute.Has(bilibili.AttrCheese) || ep.Attribute.Has(bilibili.AttrLesson) {
		tvPath := filepath.Join(dir, "tvshow.nfo")
		if _, err := os.Stat(tvPath); os.IsNotExist(err) {
			if err := os.WriteFile(tvPath, []byte(FormatTVShowNFO(ep)), 0o644); err == nil {
				written = append(written, tvPath)
			}
		}
		epPath := filepath.Join(dir, baseName+".nfo")
		if err := os.WriteFile(epPath, []byte(FormatEpisodeNFO(ep)), 0o644); err != nil {
			return written, err
		}
		written = append(written, epPath)
		return written, nil
	}

	moviePath := filepath.Join(dir, baseName+".nfo")
	if err := os.WriteFile(moviePath, []byte(FormatMovieNFO(ep)), 0o644); err != nil {
		return written, err
	}
	written = append(written, moviePath)
	return written, nil
}

// FormatMovieNFO renders Kodi/Jellyfin/Emby <movie> NFO XML for UGC videos.
func FormatMovieNFO(ep *bilibili.Episode) string {
	var sb strings.Builder
	sb.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<movie>\n")
	fmt.Fprintf(&sb, "    <title>%s</title>\n", escapeXMLText(ep.Title))
	if ep.Description != "" {
		fmt.Fprintf(&sb, "    <plot>%s</plot>\n", escapeXMLText(ep.Description))
	}
	if ep.Duration > 0 {
		fmt.Fprintf(&sb, "    <runtime>%d</runtime>\n", int(math.Ceil(float64(ep.Duration)/60.0)))
	}
	if ep.PubTime > 0 {
		t := time.Unix(ep.PubTime, 0).In(time.Local)
		fmt.Fprintf(&sb, "    <premiered>%s</premiered>\n    <year>%d</year>\n", t.Format("2006-01-02"), t.Year())
	}
	if ep.Uploader != "" {
		sb.WriteString("    <actor>\n")
		fmt.Fprintf(&sb, "        <name>%s</name>\n        <role>UP主</role>\n", escapeXMLText(ep.Uploader))
		if ep.UploaderUID > 0 {
			fmt.Fprintf(&sb, "        <profile>https://space.bilibili.com/%d</profile>\n", ep.UploaderUID)
		}
		if ep.UploaderPic != "" {
			fmt.Fprintf(&sb, "        <thumb>%s</thumb>\n", escapeXMLText(ep.UploaderPic))
		}
		sb.WriteString("    </actor>\n")
	}
	for _, tag := range ep.Tags {
		fmt.Fprintf(&sb, "    <tag>%s</tag>\n", escapeXMLText(tag))
	}
	if ep.Cover != "" {
		fmt.Fprintf(&sb, "    <thumb>%s</thumb>\n", escapeXMLText(ep.Cover))
	}
	if ep.BVID != "" {
		fmt.Fprintf(&sb, "    <uniqueid type=\"bvid\">%s</uniqueid>\n", escapeXMLText(ep.BVID))
	}
	sb.WriteString("</movie>\n")
	return sb.String()
}

// FormatTVShowNFO renders Kodi/Jellyfin/Emby <tvshow> NFO XML for Bangumi/Cheese/Lesson.
func FormatTVShowNFO(ep *bilibili.Episode) string {
	var sb strings.Builder
	title := ep.SeasonTitle
	if title == "" {
		title = ep.SeriesTitle
	}
	sb.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<tvshow>\n")
	fmt.Fprintf(&sb, "    <title>%s</title>\n", escapeXMLText(title))
	if ep.Description != "" {
		fmt.Fprintf(&sb, "    <plot>%s</plot>\n", escapeXMLText(ep.Description))
	}
	if ep.Premiered > 0 {
		t := time.Unix(ep.Premiered, 0).In(time.Local)
		fmt.Fprintf(&sb, "    <premiered>%s</premiered>\n    <year>%d</year>\n", t.Format("2006-01-02"), t.Year())
	}
	sb.WriteString("    <studio>Bilibili</studio>\n")
	if ep.Uploader != "" {
		fmt.Fprintf(&sb, "    <director>%s</director>\n", escapeXMLText(ep.Uploader))
	}
	for _, st := range ep.Styles {
		fmt.Fprintf(&sb, "    <genre>%s</genre>\n", escapeXMLText(st))
	}
	for _, area := range ep.Areas {
		fmt.Fprintf(&sb, "    <country>%s</country>\n", escapeXMLText(area))
	}
	if ep.Rating > 0 {
		fmt.Fprintf(&sb, "    <ratings>\n        <rating default=\"true\" max=\"10\" name=\"Bilibili\">\n            <value>%.1f</value>\n            <votes>%d</votes>\n        </rating>\n    </ratings>\n    <rating>%.1f</rating>\n",
			ep.Rating, ep.RatingVotes, ep.Rating)
	}
	status := "Ended"
	if ep.Ongoing {
		status = "Ongoing"
	}
	fmt.Fprintf(&sb, "    <status>%s</status>\n", status)
	if ep.Poster != "" {
		fmt.Fprintf(&sb, "    <thumb aspect=\"poster\">%s</thumb>\n", escapeXMLText(ep.Poster))
	}
	if ep.SeasonID > 0 {
		fmt.Fprintf(&sb, "    <uniqueid type=\"season_id\">%d</uniqueid>\n", ep.SeasonID)
	}
	sb.WriteString("</tvshow>\n")
	return sb.String()
}

// FormatEpisodeNFO renders Kodi/Jellyfin/Emby <episodedetails> NFO XML.
func FormatEpisodeNFO(ep *bilibili.Episode) string {
	var sb strings.Builder
	title := ep.EpisodeTitle
	if title == "" {
		title = ep.Title
	}
	sb.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<episodedetails>\n")
	fmt.Fprintf(&sb, "    <title>%s</title>\n", escapeXMLText(title))
	if ep.EpisodePlot != "" {
		fmt.Fprintf(&sb, "    <plot>%s</plot>\n", escapeXMLText(ep.EpisodePlot))
	}
	if ep.Duration > 0 {
		fmt.Fprintf(&sb, "    <runtime>%d</runtime>\n", int(math.Ceil(float64(ep.Duration)/60.0)))
	}
	if ep.PubTime > 0 {
		t := time.Unix(ep.PubTime, 0).In(time.Local)
		fmt.Fprintf(&sb, "    <premiered>%s</premiered>\n    <year>%d</year>\n", t.Format("2006-01-02"), t.Year())
	}
	sb.WriteString("    <studio>Bilibili</studio>\n")
	if ep.EpisodeNumber > 0 {
		fmt.Fprintf(&sb, "    <episode>%d</episode>\n", ep.EpisodeNumber)
	}
	if ep.Uploader != "" {
		fmt.Fprintf(&sb, "    <director>%s</director>\n", escapeXMLText(ep.Uploader))
	}
	for _, st := range ep.Styles {
		fmt.Fprintf(&sb, "    <genre>%s</genre>\n", escapeXMLText(st))
	}
	for _, area := range ep.Areas {
		fmt.Fprintf(&sb, "    <country>%s</country>\n", escapeXMLText(area))
	}
	if ep.Cover != "" {
		fmt.Fprintf(&sb, "    <thumb>%s</thumb>\n", escapeXMLText(ep.Cover))
	}
	if ep.EPID > 0 {
		fmt.Fprintf(&sb, "    <uniqueid type=\"ep_id\">%d</uniqueid>\n", ep.EPID)
	}
	sb.WriteString("</episodedetails>\n")
	return sb.String()
}
