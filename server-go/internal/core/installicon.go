package core

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"image"
	"image/color"
	_ "image/gif" // decoders for image.Decode
	_ "image/jpeg"
	"image/png"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
)

// A logo on a transparent ground is not an app icon everywhere: macOS puts a
// tile behind an installed app's icon, but Windows and most Linux desktops
// show it as it is, so a dark logo is lost on a dark taskbar. The Studio draws
// the tile itself for such an image, in the two shapes the mark has: one with
// its own rounded corners, and one that fills the square for the platforms
// that crop it (purpose maskable). An image with a ground of its own is
// installed as it is.

const (
	// installSize is the drawn icons' size, and installInset and
	// installRadius the rounded tile's, as web/icons/icon.svg has them.
	installSize   = 512
	installInset  = 16
	installRadius = 106
	// installFit and installFitMasked are the box the logo is fitted into:
	// the second lies inside the central circle every crop keeps.
	installFit       = 348
	installFitMasked = 288
	// opaque is the alpha from which a pixel counts as drawn.
	opaque = 0x80
)

// installIcons are the icons drawn from one image, or neither when it is
// installed as it is.
type installIcons struct{ tile, masked []byte }

// installMade holds the last image looked at and what was drawn from it.
var installMade struct {
	sync.Mutex
	key string
	got installIcons
}

// drawInstallIcons puts an image without a ground of its own on one.
func drawInstallIcons(body []byte) installIcons {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 {
		return installIcons{}
	}
	sum := sha1.Sum(body)
	key := hex.EncodeToString(sum[:])
	installMade.Lock()
	defer installMade.Unlock()
	if installMade.key == key {
		return installMade.got
	}
	var got installIcons
	if full, _, err := image.Decode(bytes.NewReader(body)); err == nil {
		src := smaller(full)
		if ink := inkBounds(src); !ink.Empty() && !hasGround(src, ink) {
			ground := groundFor(src, ink)
			got = installIcons{tile: onGround(src, ink, ground, false), masked: onGround(src, ink, ground, true)}
			if got.tile == nil || got.masked == nil {
				got = installIcons{}
			}
		}
	}
	installMade.key, installMade.got = key, got
	return got
}

// smaller is the image's pixels, fitted into 1024 when it is larger: more
// than the icons need, and few enough to look at one by one.
func smaller(src image.Image) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if most := max(w, h); most > 1024 {
		w, h = max(1, w*1024/most), max(1, h*1024/most)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	} else {
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	}
	return dst
}

// inkBounds is the part of the image that is drawn on.
func inkBounds(src *image.NRGBA) image.Rectangle {
	b := src.Bounds()
	ink := image.Rectangle{Min: b.Max, Max: b.Min}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if src.NRGBAAt(x, y).A >= opaque {
				ink.Min.X, ink.Min.Y = min(ink.Min.X, x), min(ink.Min.Y, y)
				ink.Max.X, ink.Max.Y = max(ink.Max.X, x+1), max(ink.Max.Y, y+1)
			}
		}
	}
	if ink.Min.X >= ink.Max.X {
		return image.Rectangle{}
	}
	return ink
}

// hasGround: what is drawn is about as wide as it is high and fills the
// ellipse inside its own bounds, as a photo, a rounded tile and a disc do,
// and a logo on nothing does not.
func hasGround(src *image.NRGBA, ink image.Rectangle) bool {
	if 5*min(ink.Dx(), ink.Dy()) < 4*max(ink.Dx(), ink.Dy()) {
		return false
	}
	rx, ry := float64(ink.Dx())/2, float64(ink.Dy())/2
	all, drawn := 0, 0
	for y := ink.Min.Y; y < ink.Max.Y; y++ {
		for x := ink.Min.X; x < ink.Max.X; x++ {
			dx, dy := (float64(x-ink.Min.X)+0.5-rx)/rx, (float64(y-ink.Min.Y)+0.5-ry)/ry
			// Short of the edge, which a disc's own soft edge thins.
			if dx*dx+dy*dy > 0.92 {
				continue
			}
			all++
			if src.NRGBAAt(x, y).A >= opaque {
				drawn++
			}
		}
	}
	return all > 0 && float64(drawn) >= 0.97*float64(all)
}

// installDark is the ground a light logo is put on: the dark theme's.
var installDark = color.NRGBA{0x1f, 0x1f, 0x1e, 0xff}

// groundFor is the ground more of the logo stands out on: white, or the dark
// one for a logo made for a dark page.
func groundFor(src *image.NRGBA, ink image.Rectangle) color.Color {
	onWhite, onDark := 0, 0
	dark := luminance(installDark)
	for y := ink.Min.Y; y < ink.Max.Y; y++ {
		for x := ink.Min.X; x < ink.Max.X; x++ {
			c := src.NRGBAAt(x, y)
			if c.A < opaque {
				continue
			}
			l := luminance(c)
			// Twice the ground's contrast is enough to see a shape by.
			if 1.05/(l+0.05) >= 2 {
				onWhite++
			}
			if (l+0.05)/(dark+0.05) >= 2 {
				onDark++
			}
		}
	}
	if onDark > onWhite {
		return installDark
	}
	return color.White
}

// luminance is WCAG's relative luminance.
func luminance(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// onGround draws what is drawn on src in the middle of a ground: the whole
// square when masked, else a tile with rounded corners.
func onGround(src *image.NRGBA, ink image.Rectangle, ground color.Color, masked bool) []byte {
	dst := image.NewNRGBA(image.Rect(0, 0, installSize, installSize))
	fit := installFitMasked
	if masked {
		draw.Draw(dst, dst.Bounds(), image.NewUniform(ground), image.Point{}, draw.Src)
	} else {
		fit = installFit
		draw.DrawMask(dst, dst.Bounds(), image.NewUniform(ground), image.Point{}, roundedTile(), image.Point{}, draw.Src)
	}
	w, h := fit, fit
	if ink.Dx() > ink.Dy() {
		h = max(1, fit*ink.Dy()/ink.Dx())
	} else {
		w = max(1, fit*ink.Dx()/ink.Dy())
	}
	at := image.Rect(0, 0, w, h).Add(image.Pt((installSize-w)/2, (installSize-h)/2))
	draw.CatmullRom.Scale(dst, at, src, ink, draw.Over, nil)
	var out bytes.Buffer
	if png.Encode(&out, dst) != nil {
		return nil
	}
	return out.Bytes()
}

// roundedTile is the tile's shape, its edge a pixel soft.
func roundedTile() *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, installSize, installSize))
	const half = installSize/2 - installInset
	for y := range installSize {
		for x := range installSize {
			qx := math.Abs(float64(x)+0.5-installSize/2) - (half - installRadius)
			qy := math.Abs(float64(y)+0.5-installSize/2) - (half - installRadius)
			out := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - installRadius
			m.SetAlpha(x, y, color.Alpha{A: uint8(255 * min(1, max(0, 0.5-out)))})
		}
	}
	return m
}

// installList is the deployment's own image as the manifest lists it: alone
// as it is, or the two icons drawn from it; nil when an installed app cannot
// have it (InstallIcon). Each drawn icon's address carries its own hash, so
// an app installed with another one takes it.
func installList(src string, body []byte, typ string) []any {
	one := InstallIcon(src, body, typ)
	if one == nil {
		return nil
	}
	made := drawInstallIcons(body)
	if made.tile == nil {
		return []any{one}
	}
	path, _, _ := strings.Cut(strings.TrimPrefix(src, "/"), "?")
	icon := func(shape, purpose string, b []byte) *jsonobj.Object {
		sum := sha1.Sum(b)
		o := jsonobj.New()
		o.SetValue("src", path+"?app="+shape+"&v="+hex.EncodeToString(sum[:])[:10])
		o.SetValue("type", "image/png")
		o.SetValue("sizes", "512x512")
		o.SetValue("purpose", purpose)
		return o
	}
	return []any{icon("tile", "any", made.tile), icon("masked", "maskable", made.masked)}
}

// installShape is the drawn icon ?app= asks for, or nil for the image itself.
func installShape(shape string, body []byte) []byte {
	switch shape {
	case "tile":
		return drawInstallIcons(body).tile
	case "masked":
		return drawInstallIcons(body).masked
	}
	return nil
}
