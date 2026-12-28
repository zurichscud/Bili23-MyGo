package naming

import (
	"path/filepath"
	"testing"

	"bili23-mygo/internal/bilibili"
)

func TestOptionalSegmentCollapsing(t *testing.T) {
	rule := "{space_owner_id}_{space_owner}/{parent_title}/<P{p:02d}->{leaf_title}"

	// Single-P video (p=0, parent_title="") collapses both parent_title dir and <P{p:02d}->
	epSingle := &bilibili.Episode{
		Attribute:    bilibili.AttrVideo | bilibili.AttrSpace,
		Title:        "单P视频:标题?",
		SpaceOwner:   "测试UP",
		SpaceOwnerID: 42,
	}
	varsSingle := BuildVariables(epSingle, "1", 1772841600, "1080P", "192K", "HEVC")
	folder, name := Render(rule, varsSingle)
	if folder != "42_测试UP" || name != "单P视频_标题_" {
		t.Fatalf("single-P render = (%q, %q), want (42_测试UP, 单P视频_标题_)", folder, name)
	}

	// Multi-P video (p=4, parent_title set) retains both directory and P04- prefix
	epMulti := &bilibili.Episode{
		Attribute:    bilibili.AttrVideo | bilibili.AttrSpace | bilibili.AttrPart,
		Title:        "第四集",
		ParentTitle:  "合辑名",
		PartNumber:   4,
		SpaceOwner:   "测试UP",
		SpaceOwnerID: 42,
	}
	varsMulti := BuildVariables(epMulti, "2", 1772841600, "4K", "Hi-Res", "AV1")
	folder2, name2 := Render(rule, varsMulti)
	wantFolder := filepath.Join("42_测试UP", "合辑名")
	if folder2 != wantFolder || name2 != "P04-第四集" {
		t.Fatalf("multi-P render = (%q, %q), want (%q, P04-第四集)", folder2, name2, wantFolder)
	}
}

func TestConventionTypePrecedence(t *testing.T) {
	// Bangumi inside Favlist must still use Bangumi naming type
	if got := ConventionTypeFromAttribute(bilibili.AttrBangumi | bilibili.AttrFavlist); got != ConvBangumi {
		t.Fatalf("got %d, want ConvBangumi", got)
	}
	// Mall Lesson maps to Cheese
	if got := ConventionTypeFromAttribute(bilibili.AttrLesson); got != ConvCheese {
		t.Fatalf("got %d, want ConvCheese", got)
	}
	// Collection inside Video maps to Collection
	if got := ConventionTypeFromAttribute(bilibili.AttrVideo | bilibili.AttrCollection | bilibili.AttrPart); got != ConvCollection {
		t.Fatalf("got %d, want ConvCollection", got)
	}
}

func TestValidateAndPreview(t *testing.T) {
	samples, err := PreviewRule("{favorites_name}/{parent_title}/<P{p:02d}->{leaf_title}", ConvFavorite)
	if err != nil || len(samples) < 2 {
		t.Fatalf("PreviewRule failed: %v, %v", samples, err)
	}
	if _, err := PreviewRule("{unknown_var}", ConvNormal); err == nil {
		t.Fatalf("expected unknown variable validation error")
	}
	if _, err := PreviewRule("<unclosed{leaf_title}", ConvNormal); err == nil {
		t.Fatalf("expected unclosed optional segment error")
	}
}
