package welcomecard

import (
	"image"
	"image/color"
	"strings"

	"github.com/fogleman/gg"
	xdraw "golang.org/x/image/draw"
)

// HelpCardOptions configures the plain, bold 1600x560 Sonicos logo banner for !help / !menu.
type HelpCardOptions struct {
	Title         string
	Subtitle      string
	Prefix        string
	CommandCount  int
	CategoryCount int
	Uptime        string
	Categories    []string
	RequestedBy   string
	ThemeMode     string
}

// GenerateHelpCardJPEG renders an ultra-minimal 1600x560 banner containing only
// the plain matte dark/light background, the bold orange square emblem, and SONICOS.
func GenerateHelpCardJPEG(o HelpCardOptions) ([]byte, []byte, int, int, error) {
	fonts, err := defaultFontSet()
	if err != nil {
		return nil, nil, 0, 0, err
	}

	const (
		outW = 1600
		outH = 560
		ss   = 2.0
	)
	W := float64(outW) * ss
	H := float64(outH) * ss
	u := ss

	isLight := strings.EqualFold(strings.TrimSpace(o.ThemeMode), "light")

	bgCol := color.NRGBA{0x0d, 0x0d, 0x0e, 255}    // deep matte dark
	fgCol := color.NRGBA{0xff, 0xff, 0xff, 255}    // crisp pure white
	brandCol := color.NRGBA{0xf0, 0x44, 0x19, 255} // vibrant Sonicos orange-red
	if isLight {
		bgCol = color.NRGBA{0xf2, 0xef, 0xe8, 255}
		fgCol = color.NRGBA{0x12, 0x12, 0x14, 255}
		brandCol = color.NRGBA{0xe6, 0x3f, 0x14, 255}
	}

	dc := gg.NewContext(int(W), int(H))
	dc.SetColor(bgCol)
	dc.Clear()

	wordmark := "SONICOS"
	wmFace := newFace(fonts.sansBlack, 168*u)
	dc.SetFontFace(wmFace)
	wmTrack := 6 * u
	wmW := measureTracked(dc, wordmark, wmTrack)

	// Cap height of NotoSans-Black at 168*u is ~122*u; match mark size for crisp optical lockup.
	sqSize := 124 * u
	gap := 48 * u
	totalW := sqSize + gap + wmW

	startX := (W - totalW) / 2
	centerY := H / 2

	// Bold orange-red square mark (subtle crisp architectural corners).
	dc.SetColor(brandCol)
	dc.DrawRoundedRectangle(startX, centerY-sqSize/2, sqSize, sqSize, 8*u)
	dc.Fill()

	// Big, bold SONICOS wordmark optically centered beside the square mark.
	dc.SetFontFace(wmFace)
	dc.SetColor(fgCol)
	drawTrackedAt(dc, wordmark, startX+sqSize+gap, centerY+61*u, wmTrack)

	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.CatmullRom.Scale(out, out.Bounds(), dc.Image(), dc.Image().Bounds(), xdraw.Src, nil)
	return encodeJPEGWithThumb(out)
}
