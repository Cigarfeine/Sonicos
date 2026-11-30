package welcomecard

import (
	"bytes"
	"image"
	_ "image/png"
	"os"
	"testing"

	"github.com/fogleman/gg"
)

func sampleAvatar() image.Image {
	av := gg.NewContext(512, 512)
	av.SetHexColor("#3366CC")
	av.Clear()
	av.SetHexColor("#FFCC00")
	av.DrawCircle(256, 200, 90)
	av.Fill()
	return av.Image()
}

func TestPixelContrast(t *testing.T) {
	os.MkdirAll("/tmp/sonicos_preview2", 0o755)

	data, err := GeneratePNG(Options{GroupName: "Sonicos Developers", MemberName: "Safwan Ganz", AvatarImage: sampleAvatar()})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile("/tmp/sonicos_preview2/01_normal.png", data, 0o644)

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	t.Logf("image %dx%d", b.Dx(), b.Dy())
	t.Logf("bg(10,10) = %v", img.At(10, 10))

	countBand := func(y0, y1 int) (white, black, total int) {
		for y := y0; y < y1; y++ {
			for x := 0; x < b.Dx(); x++ {
				r, g, bl, _ := img.At(x, y).RGBA()
				r8, g8, b8 := r>>8, g>>8, bl>>8
				total++
				if r8 > 200 && g8 > 200 && b8 > 200 {
					white++
				}
				if r8 < 40 && g8 < 40 && b8 < 40 {
					black++
				}
			}
		}
		return
	}

	w, bl, tot := countBand(205, 255)
	t.Logf("group band: white=%d black=%d total=%d", w, bl, tot)
	if w == 0 {
		t.Errorf("NO near-white pixels in group-name band — text not visible")
	}

	w2, bl2, tot2 := countBand(780, 815)
	t.Logf("member band: white=%d black=%d total=%d", w2, bl2, tot2)
	if w2 == 0 {
		t.Errorf("NO near-white pixels in member-name band")
	}

	w3, bl3, tot3 := countBand(975, 1020)
	t.Logf("wordmark band: white=%d black=%d total=%d", w3, bl3, tot3)
	if w3 == 0 {
		t.Errorf("NO near-white pixels in wordmark band")
	}

	// Avatar region (center 560, r170): must contain the synthetic blue/yellow,
	// proving the real avatar rendered rather than the fallback silhouette.
	blue, yellow := 0, 0
	for y := 400; y < 720; y++ {
		for x := b.Dx()/2 - 170; x < b.Dx()/2+170; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := r>>8, g>>8, bl>>8
			if b8 > 150 && r8 < 120 && g8 < 160 {
				blue++
			}
			if r8 > 200 && g8 > 160 && b8 < 120 {
				yellow++
			}
		}
	}
	t.Logf("avatar region: blue=%d yellow=%d", blue, yellow)
	if blue == 0 || yellow == 0 {
		t.Errorf("avatar colors not found — real avatar not rendered")
	}

	// Eyebrow band (~y 105..140): supporting grey #A1A1AA must be visible.
	grey := 0
	for y := 105; y < 140; y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := r>>8, g>>8, bl>>8
			if r8 > 140 && r8 < 190 && g8 > 140 && g8 < 190 && b8 > 140 && b8 < 200 {
				grey++
			}
		}
	}
	t.Logf("eyebrow band: grey=%d", grey)
	if grey == 0 {
		t.Errorf("NO grey eyebrow pixels — supporting text not visible")
	}

	// Accent rule (~y 320..345): orange-red #FF3D2E must be present.
	accent := 0
	for y := 315; y < 350; y++ {
		for x := b.Dx()/2 - 40; x < b.Dx()/2+40; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := r>>8, g>>8, bl>>8
			if r8 > 200 && g8 < 120 && b8 < 120 {
				accent++
			}
		}
	}
	t.Logf("accent rule: orange-red=%d", accent)
	if accent == 0 {
		t.Errorf("NO accent-rule pixels — brand accent not visible")
	}
}

func TestFallbackAvatarAndLongNames(t *testing.T) {
	fb, err := GeneratePNG(Options{GroupName: "Design Lounge", MemberName: "New Member"})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile("/tmp/sonicos_preview2/02_fallback.png", fb, 0o644)

	long, err := GeneratePNG(Options{GroupName: "Super Long Group Name That Should Wrap Across Two Lines Nicely", MemberName: "A Very Long Member Display Name Indeed", AvatarImage: sampleAvatar()})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile("/tmp/sonicos_preview2/03_long.png", long, 0o644)

	img, _, _ := image.Decode(bytes.NewReader(fb))
	// Fallback avatar region must NOT contain the synthetic blue.
	blue := 0
	for y := 400; y < 720; y++ {
		for x := img.Bounds().Dx()/2 - 170; x < img.Bounds().Dx()/2+170; x++ {
			r, g, b8, _ := img.At(x, y).RGBA()
			if b8>>8 > 150 && r>>8 < 120 && g>>8 < 160 {
				blue++
			}
		}
	}
	if blue != 0 {
		t.Errorf("fallback card unexpectedly contains avatar blue=%d", blue)
	}
}
