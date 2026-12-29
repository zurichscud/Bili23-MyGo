package app

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"rsc.io/qr"
)

// palette holds the app's semantic colors modeled after MyGo Music's native
// Apple-inspired neutral surfaces paired with Bili23's signature rose accent.
type palette struct {
	dark        bool
	bg          ui.Color // main content canvas (#ffffff / #141416)
	sidebar     ui.Color // sidebar fallback when vibrancy is unavailable
	surface     ui.Color // subtle card / group fill
	surfaceAlt  ui.Color // secondary chip / recessed field fill
	subtle      ui.Color // hover.Over(bg), for secondary pill buttons
	popoverBg   ui.Color // AppKit-style popover / menu surface
	popoverEdge ui.Color // crisp 0.5px popover border
	text        ui.Color
	muted       ui.Color
	faint       ui.Color
	hairline    ui.Color
	hover       ui.Color
	press       ui.Color
	cardShade   ui.Color
	accent      ui.Color
	accentEnd   ui.Color // secondary stop for subtle Oklab gradients
	accentSoft  ui.Color
	onAccent    ui.Color
	blue        ui.Color
	blueSoft    ui.Color
	green       ui.Color
	greenSoft   ui.Color
	amber       ui.Color
	amberSoft   ui.Color
	red         ui.Color
	redSoft     ui.Color
}

var lightPalette = palette{
	bg:          ui.Hex("#FFFFFF"),
	sidebar:     ui.Hex("#F4F4F6"),
	surface:     ui.Hex("#F7F7F9"),
	surfaceAlt:  ui.Hex("#EFEFF2"),
	subtle:      ui.Hex("#F1F1F4"),
	popoverBg:   ui.Hex("#F6F6F6"),
	popoverEdge: ui.RGBA(0, 0, 0, 0.12),
	text:        ui.Hex("#1D1D1F"),
	muted:       ui.RGBA(60, 60, 67, 0.62),
	faint:       ui.RGBA(60, 60, 67, 0.34),
	hairline:    ui.RGBA(0, 0, 0, 0.07),
	hover:       ui.RGBA(0, 0, 0, 0.04),
	press:       ui.RGBA(0, 0, 0, 0.08),
	cardShade:   ui.RGBA(0, 0, 0, 0.16),
	accent:      ui.Oklch(0.64, 0.195, 358),
	accentEnd:   ui.Oklch(0.62, 0.21, 16),
	accentSoft:  ui.Oklch(0.64, 0.195, 358).Alpha(0.11),
	onAccent:    ui.Hex("#FFFFFF"),
	blue:        ui.Hex("#0A84FF"),
	blueSoft:    ui.RGBA(10, 132, 255, 0.11),
	green:       ui.Hex("#16A34A"),
	greenSoft:   ui.RGBA(22, 163, 74, 0.11),
	amber:       ui.Hex("#D97706"),
	amberSoft:   ui.RGBA(217, 119, 6, 0.12),
	red:         ui.Hex("#E11D48"),
	redSoft:     ui.RGBA(225, 29, 72, 0.11),
}

var darkPalette = palette{
	dark:        true,
	bg:          ui.Hex("#141416"),
	sidebar:     ui.Hex("#1C1C1F"),
	surface:     ui.Hex("#1C1C1F"),
	surfaceAlt:  ui.Hex("#252529"),
	subtle:      ui.Hex("#26262B"),
	popoverBg:   ui.Hex("#2B2B2E"),
	popoverEdge: ui.RGBA(255, 255, 255, 0.14),
	text:        ui.Hex("#F5F5F7"),
	muted:       ui.RGBA(235, 235, 245, 0.56),
	faint:       ui.RGBA(235, 235, 245, 0.30),
	hairline:    ui.RGBA(255, 255, 255, 0.075),
	hover:       ui.RGBA(255, 255, 255, 0.06),
	press:       ui.RGBA(255, 255, 255, 0.11),
	cardShade:   ui.RGBA(0, 0, 0, 0.45),
	accent:      ui.Oklch(0.69, 0.185, 358),
	accentEnd:   ui.Oklch(0.67, 0.20, 16),
	accentSoft:  ui.Oklch(0.69, 0.185, 358).Alpha(0.16),
	onAccent:    ui.Hex("#FFFFFF"),
	blue:        ui.Hex("#38BDF8"),
	blueSoft:    ui.RGBA(56, 189, 248, 0.15),
	green:       ui.Hex("#34D399"),
	greenSoft:   ui.RGBA(52, 211, 153, 0.15),
	amber:       ui.Hex("#FBBF24"),
	amberSoft:   ui.RGBA(251, 191, 36, 0.15),
	red:         ui.Hex("#FB7185"),
	redSoft:     ui.RGBA(251, 113, 133, 0.15),
}

func paletteFor(t *ui.Theme) palette {
	if t.Dark {
		return darkPalette
	}
	return lightPalette
}

// applyAppTheme harmonizes MyGo's native widgets (Select, Switch, Checkbox,
// TextInput, Scrollbar) with the MyGo Music palette and Oklab accent states.
func applyAppTheme(t *ui.Theme, p palette) {
	black, white := ui.Hex("#000000"), ui.Hex("#FFFFFF")
	t.Background = p.bg
	t.Surface = p.surface
	t.SurfaceHover = p.surfaceAlt
	t.SurfacePressed = p.press.Over(p.bg)
	t.Text = p.text
	t.TextMuted = p.muted
	t.Border = p.hairline
	t.Danger = p.red
	t.Warning = p.amber
	t.Success = p.green
	t.Accent = p.accent
	t.AccentText = p.onAccent
	if p.dark {
		t.AccentHover = p.accent.MixOklab(white, 0.14)
		t.AccentPressed = p.accent.MixOklab(black, 0.14)
	} else {
		t.AccentHover = p.accent.MixOklab(black, 0.09)
		t.AccentPressed = p.accent.MixOklab(black, 0.18)
	}
	t.Selection = p.accent.Alpha(0.28)
	t.Focus = p.accent.Alpha(0.55)
	t.Radius = 8
	t.ScrollbarWidth = 6
	if p.dark {
		t.Scrollbar = ui.RGBA(255, 255, 255, 0.22)
	} else {
		t.Scrollbar = ui.RGBA(0, 0, 0, 0.20)
	}
}

const (
	pagePad       = 36
	topEdgeHeight = 44
)

// pageHeading draws MyGo Music's signature editorial header: small muted eyebrow
// above a crisp, tight-tracked display title.
func pageHeading(c *ui.Context, p palette, title, eyebrow string) {
	ui.Column(c).Gap(3).Children(func() {
		if eyebrow != "" {
			ui.Text(c, eyebrow).FontSize(11.5).FontWeight(600).TextColor(p.muted).LetterSpacing(0.4).SingleLine()
		}
		ui.Text(c, title).FontSize(26).FontWeight(700).TextColor(p.text).LetterSpacing(-0.6).SingleLine()
	})
}

// scrollTopEdge renders macOS 26's frosted scroll-edge overlay along the top of
// a page, fading in smoothly as content scrolls underneath.
func scrollTopEdge(c *ui.Context, p palette, scrollY float32) {
	target := float32(0)
	if scrollY > 0.5 {
		target = 1
	}
	edge := ui.Box(c.Key("top-edge")).Absolute().Top(0).Left(0).Right(0).Height(topEdgeHeight).DragWindow()
	op := edge.AnimateTo("edge-op", target, ui.Animation{Duration: 180 * time.Millisecond})
	edge.Opacity(op).Material(glass.ScrollEdge{Hard: true, Background: p.bg})
}

// scrollBottomEdge renders macOS 26's frosted scroll-edge overlay along the bottom
// dock so scrolling lists melt seamlessly underneath it.
func scrollBottomEdge(c *ui.Context, p palette, height float32, alwaysFrost bool, underBottom bool) {
	target := float32(0)
	if alwaysFrost || underBottom {
		target = 1
	}
	edge := ui.Box(c.Key("bottom-edge")).Absolute().Left(0).Right(0).Bottom(0).Height(height).PassThrough()
	op := edge.AnimateTo("bedge-op", target, ui.Animation{Duration: 180 * time.Millisecond})
	edge.Opacity(op).Material(glass.ScrollEdge{Hard: true, Bottom: true, Background: p.bg})
}

// tagChip renders a compact, whisper-soft capsule badge.
func tagChip(c *ui.Context, text string, bg, fg ui.Color) ui.Element {
	return ui.Box(c).Padding(2.5, 8).Radius(999).Background(bg).Children(func() {
		ui.Text(c, text).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
	})
}

// animKey scopes an element animation key to the current light/dark theme so
// switching appearances snaps immediately instead of flashing old theme colors.
func animKey(base string, dark bool) string {
	if dark {
		return base + "-d"
	}
	return base + "-l"
}

// iconBtn is MyGo Music's borderless circular icon button: a soft circle under
// the pointer and a tactile scale-down spring when pressed.
func iconBtn(c *ui.Context, icon *ui.SVG, size float32, color ui.Color, label string) ui.Element {
	dark := c.Theme().Dark
	b := ui.ButtonBase(c).Size(size+16, size+16).Center().Radius(999).
		Label(label).TextColor(color).Tooltip(label).FocusRing(false)
	bg := ui.Transparent
	if b.Hovered() {
		bg = ui.RGBA(128, 128, 128, 0.14)
	}
	b.Background(b.AnimateColor(animKey("bg", dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))
	sc := float32(1)
	if b.Pressed() {
		sc = 0.88
	}
	b.AnimatePose(ui.Pose{Scale: sc}, ui.Snappy)
	b.Children(func() {
		ui.Icon(c, icon).Size(size, size)
	})
	return b
}

// actionPill is MyGo Music's signature capsule button (Radius 999) with smooth
// hover lighting and spring press feedback.
func actionPill(c *ui.Context, icon *ui.SVG, label string, bg, fg ui.Color) ui.Element {
	dark := c.Theme().Dark
	b := ui.ButtonBase(c).Height(34).PaddingX(16).Gap(7).Radius(999).
		AlignItems(ui.Center).Justify(ui.Center).TextColor(fg).Label(label).FocusRing(false)
	fill := bg
	if b.Hovered() {
		fill = bg.Mix(ui.RGB(255, 255, 255), 0.13)
	}
	b.Background(b.AnimateColor(animKey("bg", dark), fill, ui.Animation{Duration: 110 * time.Millisecond}))
	sc := float32(1)
	if b.Pressed() {
		sc = 0.96
	}
	b.AnimatePose(ui.Pose{Scale: sc}, ui.Snappy)
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(14, 14)
		}
		ui.Text(c, label).FontSize(13).FontWeight(600).SingleLine()
	})
	return b
}

// subtlePill renders a secondary MyGo Music capsule button with neutral fill.
func subtlePill(c *ui.Context, p palette, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Height(32).PaddingX(14).Gap(6).Radius(999).
		AlignItems(ui.Center).Justify(ui.Center).TextColor(p.text).Label(label).FocusRing(false)
	fill := p.subtle
	if b.Hovered() {
		fill = p.press.Over(p.bg)
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), fill, ui.Animation{Duration: 110 * time.Millisecond}))
	sc := float32(1)
	if b.Pressed() {
		sc = 0.96
	}
	b.AnimatePose(ui.Pose{Scale: sc}, ui.Snappy)
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(13.5, 13.5).TextColor(p.muted)
		}
		ui.Text(c, label).FontSize(12.5).FontWeight(500).SingleLine()
	})
	return b
}

// softChipBtn is a refined capsule filter/toggle chip.
func softChipBtn(c *ui.Context, p palette, label string, active bool) ui.Element {
	b := ui.ButtonBase(c).Height(28).PaddingX(12).Radius(999).
		AlignItems(ui.Center).Justify(ui.Center).Label(label).FocusRing(false)
	bg, fg := p.hover, p.muted
	if active {
		bg, fg = p.accentSoft, p.accent
	} else if b.Hovered() {
		bg, fg = p.press, p.text
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond})).TextColor(fg)
	b.Children(func() {
		w := 500
		if active {
			w = 600
		}
		ui.Text(c, label).FontSize(12).FontWeight(w).SingleLine()
	})
	return b
}

// segmentedControl renders MyGo Music's AppKit-style sliding segmented control:
// equal-width segments in a soft gray track, separated by subtle hairlines,
// with a spring-animated floating capsule behind the selected segment.
func segmentedControl(c *ui.Context, p palette, selected *int, labels ...string) ui.Element {
	const height, inset, radius = float32(28), float32(2.5), float32(8)
	n := len(labels)
	if n == 0 {
		return ui.Box(c)
	}
	width := float32(0)
	for _, l := range labels {
		w, _ := ui.ShapeText(l, ui.Font{Size: 12.5, Weight: 500}, 0).Size()
		if w+26 > width {
			width = w + 26
		}
	}

	trackBg := ui.RGBA(0, 0, 0, 0.055)
	capsuleBg := ui.RGB(255, 255, 255)
	dividerBg := ui.RGBA(0, 0, 0, 0.12)
	if p.dark {
		trackBg = ui.RGBA(255, 255, 255, 0.08)
		capsuleBg = ui.RGBA(255, 255, 255, 0.18)
		dividerBg = ui.RGBA(255, 255, 255, 0.12)
	}

	parts := ui.SegmentedBase(c, selected, n)
	track := parts.Track.Height(height).Padding(inset).Radius(radius).Background(trackBg).AlignItems(ui.Center)
	pos := track.AnimateTo("seg-pos", float32(*selected), ui.Animation{
		Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.08},
	})
	dark := p.dark
	track.Draw(func(pt *ui.Painter, r ui.Rect) {
		for i := 1; i < n; i++ {
			if d := float32(i) - pos; d > -1 && d < 2 {
				continue
			}
			x := r.X + inset + float32(i)*width
			pt.Fill(ui.Rect{X: x - 0.5, Y: r.Y + 7, W: 1, H: r.H - 14}, dividerBg, 0)
		}
		pill := ui.Rect{X: r.X + inset + pos*width, Y: r.Y + inset, W: width, H: r.H - 2*inset}
		if !dark {
			pt.Shadow(pill, radius-2, 0, 0.5, 1.5, 0, ui.RGBA(0, 0, 0, 0.18))
			pt.Shadow(pill, radius-2, 0, 1.5, 4, 0, ui.RGBA(0, 0, 0, 0.06))
		}
		pt.Fill(pill, capsuleBg, radius-2)
	}).Children(func() {
		for i, l := range labels {
			active := i == *selected
			seg := parts.Segment(i).Width(width).Height(height - 2*inset).Radius(radius - 2).FocusRing(false).Label(l)
			fg := p.muted
			w := 500
			if active {
				fg = p.text
				w = 600
			} else if seg.Hovered() {
				fg = p.text
			}
			seg.Children(func() {
				ui.Text(c, l).FontSize(12.5).FontWeight(w).TextColor(fg).SingleLine()
			})
		}
	})
	return track
}

// searchInput renders MyGo Music's clean focus-glowing search / URL field.
func searchInput(c *ui.Context, p palette, value *string, icon *ui.SVG, placeholder, label string, height float32, handle *ui.Handle) ui.Element {
	if icon == nil {
		icon = iconSearch
	}
	field := ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Height(height).Radius(height / 3.4).AlignItems(ui.Stretch)
	var inp ui.Element
	focused := false
	if handle != nil {
		focused = c.Focused(*handle)
	}
	if focused {
		field.Background(p.bg).Border(1, p.accent).Shadow(0, 0, 0, 3, p.accent.Alpha(0.22))
	} else {
		field.Background(p.hover).Border(1, p.hairline)
	}
	field.Children(func() {
		padRight := float32(10)
		if *value != "" {
			padRight = 30
		}
		inp = ui.TextInputBase(c.Key("in"), value).
			Placeholder(placeholder).Label(label).
			Grow(1).MinWidth(0).PaddingStart(34).PaddingEnd(padRight).FontSize(13).FocusRing(false)
		if handle != nil {
			inp.Bind(handle)
		}
		ui.Icon(c, icon).Size(14, 14).TextColor(p.muted).
			Absolute().Left(11).Top((height - 14) / 2).PassThrough()
		if *value != "" {
			clr := ui.ButtonBase(c.Key("clr")).Absolute().Right(6).Top((height-20)/2).
				Size(20, 20).Radius(999).Center().FocusRing(false).Label("清除")
			if clr.Hovered() {
				clr.Background(p.press)
			}
			clr.Children(func() {
				ui.Icon(c, iconClose).Size(11, 11).TextColor(p.muted)
			})
			if clr.Clicked() {
				*value = ""
			}
		}
	})
	return inp
}

// smoothProgress renders a sleek pill progress bar with an Oklab gradient fill
// (and flowing indeterminate wave when value < 0), matching MyGo Music's polish.
func smoothProgress(c *ui.Context, p palette, value float64, fillFrom, fillTo ui.Color, height float32) {
	track := p.press
	el := ui.Box(c).Height(height).Grow(1).MinWidth(0)
	el.Draw(func(pt *ui.Painter, r ui.Rect) {
		rad := r.H / 2
		pt.Fill(r, track, rad)
		if value < 0 {
			// Smooth indeterminate gliding bar
			t := float64(pt.Now().UnixMilli()%1400) / 1400.0
			phase := 0.5 - 0.5*math.Cos(t*math.Pi*2)
			segW := max(r.W*0.32, 36)
			x := r.X + float32(phase)*(r.W-segW)
			pt.FillGradient(ui.Rect{X: x, Y: r.Y, W: segW, H: r.H}, ui.LinearGradient{
				Angle: 90, Oklab: true,
				From: fillFrom.Alpha(0.55), To: fillTo,
			}, rad)
			pt.AnimationFrameRate(30)
			return
		}
		frac := float32(min(1, max(0, value)))
		if frac <= 0.001 {
			return
		}
		w := max(r.H, r.W*frac)
		pt.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, ui.LinearGradient{
			Angle: 90, Oklab: true,
			From: fillFrom, To: fillTo,
		}, rad)
	})
}

func (a *App) thumbBox(c *ui.Context, coverURL string, w, h, radius float32) ui.Element {
	p := a.pal
	box := ui.Box(c).Size(w, h).Radius(radius).Background(p.hover).Center().Shrink(0)
	bmp := a.art.get(coverURL, int(w*2))
	box.Children(func() {
		if bmp != nil {
			ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Radius(radius)
		} else {
			ui.Icon(c, iconFilm).Size(min(w, h)*0.36, min(w, h)*0.36).TextColor(p.faint)
		}
	})
	return box
}

// makeQRBitmap renders a crisp, integer-scaled RGBA bitmap with a standard 4-module white quiet zone.
func makeQRBitmap(code *qr.Code) *ui.Bitmap {
	if code == nil || code.Size <= 0 {
		return nil
	}
	const quiet = 4
	const scale = 8
	n := code.Size
	dim := (n + 2*quiet) * scale
	img := image.NewRGBA(image.Rect(0, 0, dim, dim))
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = white.R
		img.Pix[i+1] = white.G
		img.Pix[i+2] = white.B
		img.Pix[i+3] = white.A
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if !code.Black(x, y) {
				continue
			}
			px0 := (x + quiet) * scale
			py0 := (y + quiet) * scale
			for dy := 0; dy < scale; dy++ {
				row := img.PixOffset(px0, py0+dy)
				for dx := 0; dx < scale; dx++ {
					off := row + dx*4
					img.Pix[off] = black.R
					img.Pix[off+1] = black.G
					img.Pix[off+2] = black.B
					img.Pix[off+3] = black.A
				}
			}
		}
	}
	return ui.NewBitmap(img)
}

func formatBytes(b int64) string {
	if b <= 0 {
		return "0 B"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 3; n /= unit {
		div *= unit
		exp++
	}
	suffix := []string{"KB", "MB", "GB", "TB"}[exp]
	return fmt.Sprintf("%.2f %s", float64(b)/float64(div), suffix)
}

func formatSpeed(bps int64) string {
	if bps <= 0 {
		return "0 KB/s"
	}
	return formatBytes(bps) + "/s"
}

func formatBitrate(bps int64) string {
	if bps <= 0 {
		return ""
	}
	if bps >= 1_000_000 {
		return fmt.Sprintf("%.1f Mbps", float64(bps)/1_000_000)
	}
	return fmt.Sprintf("%d kbps", (bps+500)/1000)
}

func formatDuration(sec int) string {
	if sec <= 0 {
		return "--:--"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatETA(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("剩余 %ds", sec)
	}
	m := sec / 60
	s := sec % 60
	if m < 60 {
		return fmt.Sprintf("剩余 %d:%02d", m, s)
	}
	h := m / 60
	m %= 60
	return fmt.Sprintf("剩余 %d:%02d:%02d", h, m, s)
}

func formatDate(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).In(time.Local).Format("2006-01-02")
}

func formatDateTime(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04")
}
