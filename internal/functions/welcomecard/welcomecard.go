package welcomecard

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	_ "golang.org/x/image/webp"
)

// Theme controls the welcome card palette. The zero value is filled from
// DefaultTheme, which follows the SONICOS brand identity.
type Theme struct {
	Background string
	Text       string
	Accent     string
	Secondary  string
}

func DefaultTheme() Theme {
	return Theme{
		Background: "#131311",
		Text:       "#FFFFFF",
		Accent:     "#FF3D2E",
		Secondary:  "#A1A1AA",
	}
}

// Options configures a single welcome card render.
type Options struct {
	Width         int
	Height        int
	Scale         int
	Eyebrow       string
	GroupName     string
	MemberName    string
	AvatarImage   image.Image
	AvatarBytes   []byte
	Theme         Theme
	FontRegular   []byte
	FontBold      []byte
	HTTPClient    *http.Client
	OnAvatarError func(err error)
}

const (
	baseW       = 1000.0
	baseH       = 1080.0
	supersample = 2
)

func GeneratePNG(o Options) ([]byte, error) {
	img, err := Generate(o)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

func Generate(o Options) (image.Image, error) {
	o = withDefaults(o)
	if o.Width < 120 || o.Height < 120 || o.Width > 4000 || o.Height > 4000 {
		return nil, fmt.Errorf("unsupported canvas size %dx%d", o.Width, o.Height)
	}

	fonts, err := loadFonts(o.FontRegular, o.FontBold)
	if err != nil {
		return nil, err
	}
	avatar := resolveAvatar(o)

	S := float64(o.Scale * supersample)
	W := float64(o.Width) * S
	H := float64(o.Height) * S
	dc := gg.NewContext(int(W), int(H))

	dc.SetHexColor(o.Theme.Background)
	dc.Clear()

	u := math.Min(W/baseW, H/baseH)
	offY := (H - baseH*u) / 2
	cx := W / 2

	textCol := o.Theme.Text
	maxTextW := W * 0.82

	// 1. Eyebrow — "WELCOME TO"
	eyebrow := strings.ToUpper(strings.TrimSpace(o.Eyebrow))
	if eyebrow != "" {
		px := 30 * u
		face := newFace(fonts.regular, px)
		dc.SetFontFace(face)
		dc.SetHexColor(o.Theme.Secondary)
		drawTracked(dc, eyebrow, cx, offY+130*u, 9*u)
	}

	// 2. Group name — prominent, up to two lines.
	groupLines, groupPx := fitLines(dc, fonts.bold, o.GroupName, maxTextW, 64*u, 30*u, 2)
	groupTop := offY + 225*u
	lineH := groupPx * 1.18
	dc.SetHexColor(textCol)
	for i, ln := range groupLines {
		face := newFace(fonts.bold, groupPx)
		dc.SetFontFace(face)
		w, _ := dc.MeasureString(ln)
		dc.DrawString(ln, cx-w/2, groupTop+float64(i)*lineH)
	}

	// Subtle accent rule under the group name.
	ruleY := groupTop + float64(len(groupLines))*lineH + 16*u
	dc.SetHexColor(o.Theme.Accent)
	dc.DrawRectangle(cx-30*u, ruleY, 60*u, 4*u)
	dc.Fill()

	// 3. Member profile picture — centered, circular, accent ring.
	avatarR := 170 * u
	ringW := 6 * u
	avatarCY := offY + 560*u
	drawAvatar(dc, avatar, cx, avatarCY, avatarR, ringW, o.Theme)

	// 4. Member name — beneath the profile picture.
	memberLines, memberPx := fitLines(dc, fonts.bold, o.MemberName, maxTextW, 48*u, 26*u, 1)
	memberTop := avatarCY + avatarR + 64*u
	dc.SetHexColor(textCol)
	for i, ln := range memberLines {
		face := newFace(fonts.bold, memberPx)
		dc.SetFontFace(face)
		w, _ := dc.MeasureString(ln)
		dc.DrawString(ln, cx-w/2, memberTop+float64(i)*memberPx*1.18)
	}

	// 5. SONICOS wordmark at the bottom.
	drawWordmark(dc, fonts.bold, cx, offY+1010*u, u, o.Theme)

	out := image.NewRGBA(image.Rect(0, 0, o.Width*o.Scale, o.Height*o.Scale))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return out, nil
}

func drawWordmark(dc *gg.Context, f *truetype.Font, cx, baseline, u float64, t Theme) {
	const word = "SONICOS"
	px := 34 * u
	tracking := 6 * u
	square := 26 * u
	gap := 16 * u

	face := newFace(f, px)
	dc.SetFontFace(face)
	wordW := measureTracked(dc, word, tracking)
	total := square + gap + wordW
	x := cx - total/2

	dc.SetHexColor(t.Accent)
	dc.DrawRectangle(x, baseline-px*0.72, square, square)
	dc.Fill()

	dc.SetHexColor(t.Text)
	drawTrackedAt(dc, word, x+square+gap, baseline, tracking)
}

func resolveAvatar(o Options) image.Image {
	report := func(err error) {
		if err != nil && o.OnAvatarError != nil {
			o.OnAvatarError(err)
		}
	}
	if o.AvatarImage != nil {
		return o.AvatarImage
	}
	if len(o.AvatarBytes) > 0 {
		img, _, err := image.Decode(bytes.NewReader(o.AvatarBytes))
		if err == nil {
			return img
		}
		report(fmt.Errorf("decode avatar bytes: %w", err))
	}
	return defaultAvatar()
}

func defaultAvatar() image.Image {
	const n = 512
	dc := gg.NewContext(n, n)
	dc.SetHexColor("#1E1E1B")
	dc.Clear()
	dc.SetHexColor("#3A3A36")
	dc.DrawCircle(n/2, n*0.38, n*0.16)
	dc.Fill()
	dc.DrawEllipse(n/2, n*0.92, n*0.30, n*0.34)
	dc.Fill()
	return dc.Image()
}

func drawAvatar(dc *gg.Context, src image.Image, cx, cy, r, ringW float64, t Theme) {
	d := int(math.Round(2 * r))
	if d < 2 {
		d = 2
	}
	b := src.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	crop := image.Rect(
		b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2,
		b.Min.X+(b.Dx()-side)/2+side, b.Min.Y+(b.Dy()-side)/2+side,
	)
	scaled := image.NewRGBA(image.Rect(0, 0, d, d))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, crop, xdraw.Src, nil)

	left := int(math.Round(cx)) - d/2
	top := int(math.Round(cy)) - d/2
	ccx, ccy, cr := float64(left)+float64(d)/2, float64(top)+float64(d)/2, float64(d)/2

	if hasTransparency(scaled) {
		dc.SetHexColor("#1E1E1B")
		dc.DrawCircle(ccx, ccy, cr)
		dc.Fill()
	}

	dc.Push()
	dc.DrawCircle(ccx, ccy, cr)
	dc.Clip()
	dc.DrawImage(scaled, left, top)
	dc.ResetClip()
	dc.Pop()

	dc.SetHexColor(t.Accent)
	dc.SetLineWidth(ringW)
	dc.DrawCircle(ccx, ccy, cr+ringW/2)
	dc.Stroke()
}

func hasTransparency(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] < 250 {
			return true
		}
	}
	return false
}

type fontSet struct{ regular, bold *truetype.Font }

func loadFonts(reg, bold []byte) (*fontSet, error) {
	if len(reg) == 0 {
		reg = goregular.TTF
	}
	if len(bold) == 0 {
		bold = gobold.TTF
	}
	r, err := truetype.Parse(reg)
	if err != nil {
		return nil, fmt.Errorf("parse regular font: %w", err)
	}
	b, err := truetype.Parse(bold)
	if err != nil {
		return nil, fmt.Errorf("parse bold font: %w", err)
	}
	return &fontSet{regular: r, bold: b}, nil
}

func newFace(f *truetype.Font, px float64) font.Face {
	return truetype.NewFace(f, &truetype.Options{Size: px, DPI: 72, Hinting: font.HintingNone})
}

// fitLines wraps text into at most maxLines lines, shrinking the font size
// until every line fits within maxW (down to minPx). Overflow is ellipsized.
func fitLines(dc *gg.Context, f *truetype.Font, text string, maxW, startPx, minPx float64, maxLines int) ([]string, float64) {
	text = sanitize(text)
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil, startPx
	}
	if maxLines < 1 {
		maxLines = 1
	}
	px := startPx
	for {
		face := newFace(f, px)
		dc.SetFontFace(face)
		lines := wrapWords(dc, words, maxW, maxLines)
		if linesFit(dc, lines, maxW) || px <= minPx {
			return ellipsize(dc, lines, maxW, maxLines), px
		}
		px = math.Max(minPx, px*0.95)
	}
}

func wrapWords(dc *gg.Context, words []string, maxW float64, maxLines int) []string {
	var lines []string
	var cur string
	for _, w := range words {
		cand := w
		if cur != "" {
			cand = cur + " " + w
		}
		if cw, _ := dc.MeasureString(cand); cw <= maxW || cur == "" {
			cur = cand
			continue
		}
		lines = append(lines, cur)
		cur = w
		if len(lines) == maxLines {
			break
		}
	}
	if cur != "" && len(lines) < maxLines {
		lines = append(lines, cur)
	}
	// If words remain beyond maxLines, merge the tail into the last line.
	if len(lines) == maxLines {
		consumed := 0
		for _, ln := range lines {
			consumed += len(strings.Fields(ln))
		}
		if consumed < len(words) {
			lines[maxLines-1] = lines[maxLines-1] + " " + strings.Join(words[consumed:], " ")
		}
	}
	return lines
}

func linesFit(dc *gg.Context, lines []string, maxW float64) bool {
	for _, ln := range lines {
		if w, _ := dc.MeasureString(ln); w > maxW {
			return false
		}
	}
	return true
}

func ellipsize(dc *gg.Context, lines []string, maxW float64, maxLines int) []string {
	if len(lines) == 0 {
		return lines
	}
	last := lines[len(lines)-1]
	if w, _ := dc.MeasureString(last); w <= maxW {
		return lines
	}
	runes := []rune(last)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		cand := strings.TrimRightFunc(string(runes), unicode.IsSpace) + "\u2026"
		if cw, _ := dc.MeasureString(cand); cw <= maxW {
			lines[len(lines)-1] = cand
			break
		}
	}
	return lines
}

func measureTracked(dc *gg.Context, text string, tracking float64) float64 {
	if text == "" {
		return 0
	}
	w := 0.0
	for _, r := range text {
		rw, _ := dc.MeasureString(string(r))
		w += rw + tracking
	}
	return w - tracking
}

func drawTracked(dc *gg.Context, text string, cx, baseline, tracking float64) {
	total := measureTracked(dc, text, tracking)
	drawTrackedAt(dc, text, cx-total/2, baseline, tracking)
}

func drawTrackedAt(dc *gg.Context, text string, x, baseline, tracking float64) {
	for _, r := range text {
		dc.DrawString(string(r), x, baseline)
		rw, _ := dc.MeasureString(string(r))
		x += rw + tracking
	}
}

func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func withDefaults(o Options) Options {
	if o.Width == 0 {
		o.Width = int(baseW)
	}
	if o.Height == 0 {
		o.Height = int(baseH)
	}
	if o.Scale < 1 {
		o.Scale = 1
	}
	if strings.TrimSpace(o.Eyebrow) == "" {
		o.Eyebrow = "Welcome To"
	}
	if strings.TrimSpace(o.GroupName) == "" {
		o.GroupName = "the group"
	}
	if strings.TrimSpace(o.MemberName) == "" {
		o.MemberName = "New Member"
	}
	d := DefaultTheme()
	if o.Theme.Background == "" {
		o.Theme.Background = d.Background
	}
	if o.Theme.Text == "" {
		o.Theme.Text = d.Text
	}
	if o.Theme.Accent == "" {
		o.Theme.Accent = d.Accent
	}
	if o.Theme.Secondary == "" {
		o.Theme.Secondary = d.Secondary
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	return o
}
