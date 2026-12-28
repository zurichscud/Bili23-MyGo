package naming

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
)

// ConventionType mirrors Bili23-Downloader's ConventionType enum.
const (
	ConvNormal      = 11
	ConvPart        = 12
	ConvCollection  = 13
	ConvInteractive = 14
	ConvBangumi     = 20
	ConvCheese      = 30
	ConvFavorite    = 40
	ConvSpace       = 50
	ConvHistory     = 60
	ConvWatchLater  = 70
	ConvWeekly      = 80
	ConvAudio       = 90
)

const FallbackRule = "{leaf_title}"

var illegalCharRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// SanitizeComponent replaces filesystem-illegal characters with underscores.
func SanitizeComponent(s string) string {
	return illegalCharRe.ReplaceAllString(s, "_")
}

// ConventionTypeFromAttribute resolves the naming rule type using Bili23's exact 3-tier precedence.
func ConventionTypeFromAttribute(attr bilibili.Attribute) int {
	switch {
	// Tier 1: Media forms (Bangumi / Cheese / Lesson always use their own templates)
	case attr.Has(bilibili.AttrBangumi):
		return ConvBangumi
	case attr.Has(bilibili.AttrCheese), attr.Has(bilibili.AttrLesson):
		return ConvCheese
	// Tier 2: Source lists
	case attr.Has(bilibili.AttrFavlist):
		return ConvFavorite
	case attr.Has(bilibili.AttrSpace):
		return ConvSpace
	case attr.Has(bilibili.AttrHistory):
		return ConvHistory
	case attr.Has(bilibili.AttrWatchLater):
		return ConvWatchLater
	case attr.Has(bilibili.AttrWeekly):
		return ConvWeekly
	case attr.Has(bilibili.AttrAudio):
		return ConvAudio
	// Tier 3: UGC structure
	case attr.Has(bilibili.AttrCollection):
		return ConvCollection
	case attr.Has(bilibili.AttrNormal):
		return ConvNormal
	case attr.Has(bilibili.AttrPart):
		return ConvPart
	case attr.Has(bilibili.AttrInteractive):
		return ConvInteractive
	case attr.Has(bilibili.AttrVideo):
		return ConvNormal
	default:
		return ConvNormal
	}
}

// ConventionTypeName returns the Chinese label for a ConventionType.
func ConventionTypeName(t int) string {
	switch t {
	case ConvNormal:
		return "投稿视频（单P）"
	case ConvPart:
		return "投稿视频（多P）"
	case ConvCollection:
		return "视频合集"
	case ConvInteractive:
		return "互动视频"
	case ConvBangumi:
		return "番剧 / 影视"
	case ConvCheese:
		return "课程 / 会员购课程"
	case ConvFavorite:
		return "收藏夹"
	case ConvSpace:
		return "UP 主空间"
	case ConvHistory:
		return "历史记录"
	case ConvWatchLater:
		return "稍后再看"
	case ConvWeekly:
		return "每周必看"
	case ConvAudio:
		return "音乐"
	default:
		return "其他"
	}
}

// RuleForAttribute returns the active default rule string for attr from cfg.
func RuleForAttribute(cfg config.Config, attr bilibili.Attribute) (rule string, typeID int) {
	if attr.Has(bilibili.AttrDownloadAsSingleVideo) {
		return FallbackRule, ConvNormal
	}
	typeID = ConventionTypeFromAttribute(attr)
	for _, r := range cfg.NamingRules {
		if r.Type == typeID && r.Default && strings.TrimSpace(r.Rule) != "" {
			return r.Rule, typeID
		}
	}
	for _, r := range cfg.NamingRules {
		if r.Type == typeID && strings.TrimSpace(r.Rule) != "" {
			return r.Rule, typeID
		}
	}
	return FallbackRule, typeID
}

// Variables holds all 38 naming template variables.
type Variables map[string]any

// BuildVariables builds the complete 38-key variable map from an Episode and media/runtime fields.
func BuildVariables(ep *bilibili.Episode, number string, createdAt int64, videoQuality, audioQuality, videoCodec string) Variables {
	var numVal any = number
	if n, err := strconv.Atoi(strings.TrimSpace(number)); err == nil {
		numVal = n
	}
	epTitle := ep.EpisodeTitle
	if epTitle == "" && (ep.Attribute.Has(bilibili.AttrBangumi) || ep.Attribute.Has(bilibili.AttrCheese) || ep.Attribute.Has(bilibili.AttrLesson)) {
		epTitle = ep.Title
	}
	return Variables{
		"pub_time":          fromTimestamp(ep.PubTime),
		"pub_ts":            ep.PubTime,
		"create_time":       fromTimestamp(createdAt),
		"create_ts":         createdAt,
		"fav_time":          fromTimestamp(ep.FavTime),
		"fav_ts":            ep.FavTime,
		"last_watched_time": fromTimestamp(ep.ViewTime),
		"last_watched_ts":   ep.ViewTime,
		"number":            numVal,
		"uploader":          ep.Uploader,
		"uploader_uid":      ep.UploaderUID,
		"video_quality":     videoQuality,
		"audio_quality":     audioQuality,
		"video_codec":       videoCodec,

		"aid":       ep.AID,
		"bvid":      ep.BVID,
		"cid":       ep.CID,
		"ep_id":     ep.EPID,
		"season_id": ep.SeasonID,

		"course_id":  ep.CourseID,
		"lesson_id":  ep.LessonID,
		"item_id":    ep.ItemID,
		"section_id": ep.SectionID,

		"leaf_title":       ep.Title,
		"parent_title":     ep.ParentTitle,
		"source_title":     ep.SourceTitle,
		"section_title":    ep.SectionTitle,
		"collection_title": ep.CollectionTitle,
		"series_title":     ep.SeriesTitle,
		"season_title":     ep.SeasonTitle,
		"episode_title":    epTitle,

		"season_number":  ep.SeasonNumber,
		"episode_number": ep.EpisodeNumber,
		"p":              ep.PartNumber,

		"favorites_name":     ep.FavoritesName,
		"favorites_id":       ep.FavoritesID,
		"favorites_owner":    ep.FavoritesOwner,
		"favorites_owner_id": ep.FavoritesOwnerID,
		"space_owner":        ep.SpaceOwner,
		"space_owner_id":     ep.SpaceOwnerID,
	}
}

func fromTimestamp(ts int64) time.Time {
	if ts <= 0 {
		return time.Time{}
	}
	if ts >= 10_000_000_000 {
		ts /= 1000
	}
	return time.Unix(ts, 0).In(time.Local)
}

// --- Template AST Parser & Evaluator with <...> Optional Segments ---

type nodeKind int

const (
	nodeText nodeKind = iota
	nodeField
	nodeOptional
)

type astNode struct {
	kind     nodeKind
	text     string
	field    string
	spec     string
	children []astNode
}

const maxOptionalDepth = 8

func parseTemplate(tmpl string, strict bool) ([]astNode, error) {
	nodes, pos, err := parseNodes(tmpl, 0, 0, strict)
	if err != nil {
		return nil, err
	}
	if pos < len(tmpl) && strict {
		return nil, fmt.Errorf("第 %d 列出现多余的 '>'", pos+1)
	}
	return nodes, nil
}

func parseNodes(s string, pos int, depth int, strict bool) ([]astNode, int, error) {
	var out []astNode
	var buf strings.Builder
	flushText := func() {
		if buf.Len() > 0 {
			out = append(out, astNode{kind: nodeText, text: buf.String()})
			buf.Reset()
		}
	}

	for pos < len(s) {
		ch := s[pos]
		switch ch {
		case '{':
			if pos+1 < len(s) && s[pos+1] == '{' {
				buf.WriteByte('{')
				pos += 2
				continue
			}
			flushText()
			end := strings.IndexByte(s[pos+1:], '}')
			if end < 0 {
				if strict {
					return nil, pos, fmt.Errorf("第 %d 列缺少闭合的 '}'", pos+1)
				}
				buf.WriteByte('{')
				pos++
				continue
			}
			expr := s[pos+1 : pos+1+end]
			name, spec, _ := strings.Cut(expr, ":")
			name = strings.TrimSpace(name)
			if name == "" || strings.ContainsAny(name, ".[") {
				if strict {
					return nil, pos, fmt.Errorf("无效的变量名: {%s}", expr)
				}
				pos += end + 2
				continue
			}
			out = append(out, astNode{kind: nodeField, field: name, spec: spec})
			pos += end + 2

		case '}':
			if pos+1 < len(s) && s[pos+1] == '}' {
				buf.WriteByte('}')
				pos += 2
				continue
			}
			if strict {
				return nil, pos, fmt.Errorf("第 %d 列出现未匹配的 '}'", pos+1)
			}
			buf.WriteByte('}')
			pos++

		case '<':
			flushText()
			if depth+1 > maxOptionalDepth {
				if strict {
					return nil, pos, fmt.Errorf("可选段嵌套超过最大深度 %d", maxOptionalDepth)
				}
				pos++
				continue
			}
			children, nextPos, err := parseNodes(s, pos+1, depth+1, strict)
			if err != nil {
				return nil, pos, err
			}
			if nextPos >= len(s) || s[nextPos] != '>' {
				if strict {
					return nil, pos, fmt.Errorf("第 %d 列缺少闭合的 '>'", pos+1)
				}
				// Loose mode: flatten children as plain nodes.
				out = append(out, children...)
				pos = nextPos
				continue
			}
			out = append(out, astNode{kind: nodeOptional, children: children})
			pos = nextPos + 1

		case '>':
			if depth > 0 {
				flushText()
				return out, pos, nil
			}
			if strict {
				return nil, pos, fmt.Errorf("第 %d 列出现多余的 '>'", pos+1)
			}
			pos++

		default:
			buf.WriteByte(ch)
			pos++
		}
	}
	flushText()
	return out, pos, nil
}

func isBlankValue(v any) bool {
	if v == nil {
		return true
	}
	switch val := v.(type) {
	case bool:
		return false
	case string:
		return strings.Trim(val, " .") == ""
	case int:
		return val == 0
	case int64:
		return val == 0
	case float64:
		return val == 0
	case time.Time:
		return val.IsZero()
	default:
		return false
	}
}

func formatValue(v any, spec string) string {
	switch val := v.(type) {
	case nil:
		return ""
	case time.Time:
		if val.IsZero() {
			return ""
		}
		if spec == "" {
			return val.Format("2006-01-02_15-04-05")
		}
		return formatStrftime(val, spec)
	case int:
		return formatInt(int64(val), spec)
	case int64:
		return formatInt(val, spec)
	case string:
		return val
	default:
		return fmt.Sprint(val)
	}
}

func formatInt(n int64, spec string) string {
	if spec == "" {
		return strconv.FormatInt(n, 10)
	}
	// Support Python zero-pad specs like 02d, 03d, 04d, d.
	if strings.HasSuffix(spec, "d") {
		widthStr := strings.TrimSuffix(spec, "d")
		padZero := strings.HasPrefix(widthStr, "0")
		w, err := strconv.Atoi(widthStr)
		if err == nil && w > 0 {
			if padZero {
				return fmt.Sprintf("%0*d", w, n)
			}
			return fmt.Sprintf("%*d", w, n)
		}
	}
	return strconv.FormatInt(n, 10)
}

func formatStrftime(t time.Time, spec string) string {
	repl := strings.NewReplacer(
		"%Y", t.Format("2006"),
		"%y", t.Format("06"),
		"%m", t.Format("01"),
		"%d", t.Format("02"),
		"%H", t.Format("15"),
		"%M", t.Format("04"),
		"%S", t.Format("05"),
	)
	return repl.Replace(spec)
}

func evalNodes(nodes []astNode, vars Variables, strict bool) (rendered string, fieldCount int, blankHit bool, nestedTotal int, nestedKept int, err error) {
	var sb strings.Builder
	for _, n := range nodes {
		switch n.kind {
		case nodeText:
			sb.WriteString(n.text)
		case nodeField:
			fieldCount++
			val, ok := vars[n.field]
			if !ok {
				if strict {
					return "", 0, false, 0, 0, fmt.Errorf("未知变量: {%s}", n.field)
				}
				blankHit = true
				continue
			}
			if isBlankValue(val) {
				blankHit = true
			}
			sb.WriteString(SanitizeComponent(formatValue(val, n.spec)))
		case nodeOptional:
			nestedTotal++
			sub, subFields, subBlank, subNestedTotal, subNestedKept, subErr := evalNodes(n.children, vars, strict)
			if subErr != nil {
				return "", 0, false, 0, 0, subErr
			}
			drop := subBlank || (subFields == 0 && subNestedTotal > 0 && subNestedKept == 0)
			if !drop {
				nestedKept++
				sb.WriteString(sub)
			}
		}
	}
	return sb.String(), fieldCount, blankHit, nestedTotal, nestedKept, nil
}

// Render evaluates a naming rule template into normalized (folder, filename) components.
func Render(rule string, vars Variables) (folder string, fileName string) {
	if strings.TrimSpace(rule) == "" {
		rule = FallbackRule
	}
	nodes, err := parseTemplate(rule, false)
	if err != nil {
		return "", "_"
	}
	raw, _, _, _, _, err := evalNodes(nodes, vars, false)
	if err != nil {
		return "", "_"
	}
	return normalizeRenderedPath(raw)
}

// Validate checks rule syntax and variable names in strict mode, returning a formatted preview path.
func Validate(rule string, vars Variables) (string, error) {
	if strings.TrimSpace(rule) == "" {
		return "", fmt.Errorf("命名规则不能为空")
	}
	nodes, err := parseTemplate(rule, true)
	if err != nil {
		return "", err
	}
	raw, _, _, _, _, err := evalNodes(nodes, vars, true)
	if err != nil {
		return "", err
	}
	folder, name := normalizeRenderedPath(raw)
	if folder == "" {
		return name, nil
	}
	return filepath.ToSlash(filepath.Join(folder, name)), nil
}

func normalizeRenderedPath(raw string) (folder string, fileName string) {
	raw = strings.ReplaceAll(raw, "\\", "/")
	raw = strings.TrimLeft(raw, "/")
	parts := strings.Split(raw, "/")
	var clean []string
	for _, p := range parts {
		p = strings.Trim(p, " .")
		if p != "" && p != "." && p != ".." {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return "", "_"
	}
	if len(clean) == 1 {
		return "", clean[0]
	}
	return filepath.Join(clean[:len(clean)-1]...), clean[len(clean)-1]
}

// PreviewSample represents a multi-shape preview output for settings UI.
type PreviewSample struct {
	Shape  string
	Result string
}

// PreviewRule renders a rule across Single, Multi-P, and Collection sample episodes so users see how <...> behaves.
func PreviewRule(rule string, typeID int) ([]PreviewSample, error) {
	sampleTS := int64(1772841600)
	base := func() Variables {
		return Variables{
			"pub_time":           fromTimestamp(sampleTS),
			"pub_ts":             sampleTS,
			"create_time":        fromTimestamp(sampleTS),
			"create_ts":          sampleTS,
			"fav_time":           fromTimestamp(sampleTS),
			"fav_ts":             sampleTS,
			"last_watched_time":  fromTimestamp(sampleTS),
			"last_watched_ts":    sampleTS,
			"number":             1,
			"uploader":           "示例UP主",
			"uploader_uid":       int64(12345678),
			"video_quality":      "1080P",
			"audio_quality":      "192K",
			"video_codec":        "HEVC",
			"aid":                int64(115056436),
			"bvid":               "BV1sHePzWEbG",
			"cid":                int64(318090798),
			"ep_id":              int64(21296),
			"season_id":          int64(1173),
			"course_id":          int64(1000625147),
			"lesson_id":          int64(1802811906),
			"item_id":            int64(10302975),
			"section_id":         int64(1802811906),
			"leaf_title":         "游戏科学新作《黑神话：钟馗》先导预告",
			"parent_title":       "",
			"source_title":       ConventionTypeName(typeID),
			"section_title":      "",
			"collection_title":   "",
			"series_title":       "轻音少女",
			"season_title":       "轻音少女 第二季",
			"episode_title":      "第18话 主角！",
			"season_number":      2,
			"episode_number":     18,
			"p":                  0,
			"favorites_name":     "默认收藏夹",
			"favorites_id":       int64(12345678),
			"favorites_owner":    "收藏夹主人",
			"favorites_owner_id": int64(12345678),
			"space_owner":        "空间UP主",
			"space_owner_id":     int64(12345678),
		}
	}

	single := base()
	if typeID == ConvCollection {
		single["collection_title"] = "艾尔登法环白金攻略"
	}
	p1, err := Validate(rule, single)
	if err != nil {
		return nil, err
	}

	out := []PreviewSample{{Shape: "单P", Result: p1}}

	if typeID == ConvPart || typeID == ConvFavorite || typeID == ConvSpace || typeID == ConvHistory || typeID == ConvWatchLater {
		multi := base()
		multi["parent_title"] = "【KEY社20周年音乐专辑】Key BEST SELECTION"
		multi["p"] = 4
		multi["leaf_title"] = "04 アルカテイル"
		p2, _ := Validate(rule, multi)
		out = append(out, PreviewSample{Shape: "多P", Result: p2})
	}
	if typeID == ConvCollection || typeID == ConvFavorite || typeID == ConvSpace || typeID == ConvHistory || typeID == ConvWatchLater {
		col := base()
		col["collection_title"] = "艾尔登法环白金攻略"
		col["section_title"] = "DLC黄金树幽影"
		col["parent_title"] = "全收集全流程攻略"
		col["p"] = 3
		col["leaf_title"] = "03 墓地平原"
		p3, _ := Validate(rule, col)
		out = append(out, PreviewSample{Shape: "合集", Result: p3})
	}
	return out, nil
}
