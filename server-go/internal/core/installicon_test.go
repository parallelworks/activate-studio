package core

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// drawn is an n-pixel PNG, transparent where at answers no color.
func drawn(t *testing.T, n int, at func(x, y float64) color.Color) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			// From -1 to 1 across the image.
			if c := at((float64(x)+0.5)*2/float64(n)-1, (float64(y)+0.5)*2/float64(n)-1); c != nil {
				m.Set(x, y, c)
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// ring is a logo on nothing: a ring in one color.
func ring(c color.Color) func(x, y float64) color.Color {
	return func(x, y float64) color.Color {
		if d := math.Hypot(x, y); d > 0.6 && d < 0.8 {
			return c
		}
		return nil
	}
}

var (
	navy  = color.NRGBA{0x0b, 0x1d, 0x36, 0xff}
	white = color.NRGBA{0xff, 0xff, 0xff, 0xff}
)

// An installed app's icon has a ground on every desktop: a logo on nothing is
// listed as two icons drawn on one, and an image with its own as it is.
func TestInstallIconGround(t *testing.T) {
	disc := func(x, y float64) color.Color {
		if math.Hypot(x, y) < 0.95 {
			return navy
		}
		return nil
	}
	tile := func(x, y float64) color.Color {
		qx, qy := max(math.Abs(x)-0.5, 0), max(math.Abs(y)-0.5, 0)
		if math.Hypot(qx, qy) < 0.4 {
			return navy
		}
		return nil
	}
	for _, c := range []struct {
		name   string
		body   []byte
		ground color.NRGBA // zero where the image is listed as it is
	}{
		{"a dark logo", drawn(t, 256, ring(navy)), white},
		{"a light logo", drawn(t, 256, ring(white)), installDark},
		{"a large logo", drawn(t, 1500, ring(navy)), white},
		{"a white word beside a blue shape", drawn(t, 256, func(x, y float64) color.Color {
			if math.Abs(y) > 0.2 || math.Abs(x) > 0.9 {
				return nil
			}
			if x < -0.6 {
				return color.NRGBA{0x2a, 0x7d, 0xd6, 0xff}
			}
			return white
		}), installDark},
		{"a disc", drawn(t, 256, disc), color.NRGBA{}},
		{"a rounded tile", drawn(t, 256, tile), color.NRGBA{}},
		{"a photo", drawn(t, 256, func(x, y float64) color.Color { return navy }), color.NRGBA{}},
		{"nothing drawn", pngOf(t, 256, 256), color.NRGBA{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "logo.png")
			os.WriteFile(file, c.body, 0o644)
			e := newEnv(t, map[string]string{"STUDIO_WEB_DIST": markDist(t), "APP_ICON": file})
			icons := e.do("GET", "/manifest.webmanifest", nil).body["icons"].([]any)
			if c.ground == (color.NRGBA{}) {
				if i := icons[0].(map[string]any); len(icons) != 1 || i["purpose"] != nil || !strings.HasPrefix(i["src"].(string), "api/brand-icon?v=") {
					t.Fatalf("%v", icons)
				}
				return
			}
			if len(icons) != 2 {
				t.Fatalf("%v", icons)
			}
			for n, purpose := range []string{"any", "maskable"} {
				i := icons[n].(map[string]any)
				if i["purpose"] != purpose || i["sizes"] != "512x512" || i["type"] != "image/png" {
					t.Fatalf("%v", i)
				}
				g := e.do("GET", "/"+i["src"].(string), nil)
				if g.status != 200 || g.header.Get("Content-Type") != "image/png" {
					t.Fatalf("%s: %d %v", purpose, g.status, g.header)
				}
				m, err := png.Decode(bytes.NewReader(g.raw))
				if err != nil || m.Bounds().Dx() != 512 || m.Bounds().Dy() != 512 {
					t.Fatalf("%s: %v %v", purpose, err, m)
				}
				px := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA) }
				if got := px(256, 24); got != c.ground {
					t.Errorf("%s: the ground is %v", purpose, got)
				}
				corner := color.NRGBA{}
				if purpose == "maskable" {
					corner = c.ground
				}
				if got := px(1, 1); got != corner {
					t.Errorf("%s: the corner is %v", purpose, got)
				}
				// Everything but the ground is inside the circle every crop
				// keeps.
				for y := range 512 {
					for x := range 512 {
						if purpose == "maskable" && math.Hypot(float64(x)-255.5, float64(y)-255.5) > 205 && px(x, y) != c.ground {
							t.Fatalf("drawn at %d, %d", x, y)
						}
					}
				}
			}
		})
	}
}

// Another logo has another address, so an app already installed takes it; the
// same one keeps its own, and the app asks nothing.
func TestInstallIconAddressFollowsTheLogo(t *testing.T) {
	file := filepath.Join(t.TempDir(), "logo.png")
	os.WriteFile(file, drawn(t, 256, ring(navy)), 0o644)
	e := newEnv(t, map[string]string{"STUDIO_WEB_DIST": markDist(t), "APP_ICON": file})
	first := strings.Join(e.listed("/me/session/ada/studio/"), " ")
	if !strings.HasPrefix(first, "/me/session/ada/studio/api/brand-icon?app=tile&v=") {
		t.Fatal(first)
	}
	if again := strings.Join(e.listed("/me/session/ada/studio/"), " "); again != first {
		t.Errorf("%s then %s", first, again)
	}
	os.WriteFile(file, drawn(t, 256, ring(color.NRGBA{0xb0, 0x20, 0x20, 0xff})), 0o644)
	if next := strings.Join(e.listed("/me/session/ada/studio/"), " "); next == first {
		t.Errorf("the new logo has the old address %s", next)
	}
}

// The Home Screen icon of a light logo is on the dark ground too.
func TestTouchIconGround(t *testing.T) {
	for _, c := range []struct {
		logo, ground color.NRGBA
	}{{navy, white}, {white, installDark}} {
		m, err := png.Decode(bytes.NewReader(touchIcon(drawn(t, 256, ring(c.logo)))))
		if err != nil {
			t.Fatal(err)
		}
		if got := color.NRGBAModel.Convert(m.At(2, 2)).(color.NRGBA); got != c.ground {
			t.Errorf("%v is on %v", c.logo, got)
		}
	}
}
