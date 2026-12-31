// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderPlate_MatchesLibrsvg renders the favicon geometry at 180 px and
// compares it with site/public/favicon.png, which rasterize.mjs renders from
// favicon.svg with librsvg: the two renderers must agree, so the icon PNGs
// are the same mark as the SVGs. Edges may differ by antialiasing only.
func TestRenderPlate_MatchesLibrsvg(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "site", "public", "favicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	size := ref.Bounds().Dx()
	mine := renderPlate(smallMark, darkColors, size)
	var far, total int
	for y := range size {
		for x := range size {
			want, ok := color.NRGBAModel.Convert(ref.At(x, y)).(color.NRGBA)
			if !ok {
				t.Fatal("NRGBAModel returned another type")
			}
			d := channelDistance(want, mine.NRGBAAt(x, y))
			total += d
			if d > 64 {
				far++
			}
		}
	}
	mean := float64(total) / float64(size*size)
	if far > 0 || mean > 1 {
		t.Fatalf("%d pixels differ by more than 64, mean difference %.2f (want 0 and at most 1)", far, mean)
	}
}

// TestRasterFace_Contains_Edges: every limit of a face is part of it. The
// arc, around the origin, has radius 7.5 and is stroked 2.5 on both sides, so
// its stroke goes from 5 to 10.
func TestRasterFace_Contains_Edges(t *testing.T) {
	face := func(p1, p2, p3 point) rasterFace {
		return rasterFace{poly: [5]point{{7.5, 0}, p1, p2, p3, {0, 7.5}}, cut: 7.5, half: 2.5, half2: 6.25}
	}
	big := face(point{20, 0}, point{20, 20}, point{0, 20})
	// Flat behind its arc, whose stroke then reaches farther than the outline.
	flat := face(point{7.4, 1}, point{5, 5}, point{1, 7.4})
	for _, c := range []struct {
		name string
		f    rasterFace
		x, y float64
		want bool
	}{
		{"the inner side of the arc's stroke", big, 3, 4, true},
		{"within it", big, 2.9, 4, false},
		{"the outer side of the arc's stroke", flat, 6, 8, true},
		{"beyond it", flat, 6.1, 8, false},
		{"on the circle before Q1", big, 4.5, -6, false},
		{"on the circle after Q3", big, -6, 4.5, false},
		{"inside the outline", big, 12, 12, true},
		{"the outer side of an edge's stroke", big, 22.5, 10, true},
		{"beyond an edge's stroke", big, 22.6, 10, false},
	} {
		if got := c.f.contains(c.x, c.y); got != c.want {
			t.Errorf("%s: contains(%v, %v) = %v", c.name, c.x, c.y, got)
		}
	}
}

func TestInsidePolygon_EdgesAndCornersAreInside(t *testing.T) {
	square := []point{{0, 0}, {10, 0}, {10, 10}, {0, 10}}
	for p, want := range map[point]bool{
		{5, 5}: true, {0, 5}: true, {10, 5}: true, {5, 0}: true, {5, 10}: true, {10, 10}: true,
		{-1, 5}: false, {11, 5}: false, {5, -1}: false, {5, 11}: false, {11, 11}: false,
	} {
		if got := insidePolygon(square, p); got != want {
			t.Errorf("insidePolygon(%v) = %v", p, got)
		}
	}
}

// TestPaintAt_PlateAndNodeEdges: the plate and the node hold their own edge,
// and the corner of the plate is cut round.
func TestPaintAt_PlateAndNodeEdges(t *testing.T) {
	m := newPlateMark(mark)
	m.nr2 = 25
	for p, want := range map[point]int{
		{37, 32}: 4, {37.1, 32}: 0,
		{0, 32}: 0, {canvas, 32}: 0, {32, 0}: 0, {32, canvas}: 0,
		{-0.1, 32}: -1, {canvas + 0.1, 32}: -1, {32, -0.1}: -1, {32, canvas + 0.1}: -1,
		{4, 4}: -1, {5, 5}: 0,
	} {
		if got := m.paintAt(p.X, p.Y); got != want {
			t.Errorf("paintAt(%v) = %d, want %d", p, got, want)
		}
	}
}

// channelDistance is the largest difference between two colors' channels.
func channelDistance(a, b color.NRGBA) int {
	d := 0
	for _, p := range [][2]uint8{{a.R, b.R}, {a.G, b.G}, {a.B, b.B}, {a.A, b.A}} {
		d = max(d, abs(int(p[0])-int(p[1])))
	}
	return d
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestIconPNG_CheckComparesPixels: -check accepts the committed PNG encoded
// differently (here, as RGBA instead of indexed) and refuses one pixel off,
// a different size or bytes that are not a PNG.
func TestIconPNG_CheckComparesPixels(t *testing.T) {
	var a asset
	for _, x := range assets() {
		if x.pixels != nil {
			a = x
		}
	}
	if a.pixels == nil {
		t.Fatal("no PNG asset")
	}
	if !a.current([]byte(a.content)) {
		t.Fatal("the asset does not match its own encoding")
	}
	if !a.current(encode(a.pixels)) {
		t.Error("the same pixels encoded as RGBA are reported stale")
	}
	off := image.NewNRGBA(a.pixels.Bounds())
	copy(off.Pix, a.pixels.Pix)
	off.Pix[len(off.Pix)/2]++
	if a.current(encode(off)) {
		t.Error("a changed pixel is not reported")
	}
	if a.current(encode(image.NewNRGBA(image.Rect(0, 0, 2, 2)))) {
		t.Error("a different size is not reported")
	}
	if a.current([]byte("not a png")) {
		t.Error("garbage is not reported")
	}
}

// TestEncodePNG_IndexedWhenItFits: icon-sized images are written indexed
// (smaller); an image with more than 256 colors falls back to RGBA, and
// both decode to the pixels given.
func TestEncodePNG_IndexedWhenItFits(t *testing.T) {
	icon := renderPlate(smallMark, darkColors, iconSize)
	if m := decodeModel(t, encodePNG(icon)); m != "paletted" {
		t.Errorf("icon encoded as %s, want paletted", m)
	}
	many := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	for i := range 400 {
		many.SetNRGBA(i%20, i/20, color.NRGBA{R: uint8(i), G: uint8(i >> 8), B: 7, A: 255})
	}
	data := encodePNG(many)
	if m := decodeModel(t, data); m != "rgba" {
		t.Errorf("400 colors encoded as %s, want rgba", m)
	}
	// 256 colors fill the palette, one more does not fit.
	full := image.NewNRGBA(image.Rect(0, 0, 257, 1))
	for i := range 257 {
		full.SetNRGBA(i, 0, color.NRGBA{R: uint8(i), G: 9, B: 7, A: 255})
	}
	if m := decodeModel(t, encodePNG(full)); m != "paletted" {
		t.Errorf("256 colors encoded as %s, want paletted", m)
	}
	over := image.NewNRGBA(full.Bounds())
	copy(over.Pix, full.Pix)
	over.SetNRGBA(256, 0, color.NRGBA{A: 255})
	if m := decodeModel(t, encodePNG(over)); m != "rgba" {
		t.Errorf("257 colors encoded as %s, want rgba", m)
	}
	for _, img := range []*image.NRGBA{icon, many, full, over} {
		if !samePixels(encodePNG(img), img) {
			t.Error("encodePNG lost pixels")
		}
	}
}

func TestAverage_NearestWithinAChannel(t *testing.T) {
	for _, c := range []struct {
		sum, n int
		want   uint8
	}{
		{0, 16, 0},
		{7, 16, 0},
		{8, 16, 1},
		{5, 2, 3},
		{255 * 16, 16, 255},
		{256 * 16, 16, 255},
		{-32, 16, 0},
	} {
		if got := average(c.sum, c.n); got != c.want {
			t.Errorf("average(%d, %d) = %d, want %d", c.sum, c.n, got, c.want)
		}
	}
}

func decodeModel(t *testing.T, data []byte) string {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := img.(*image.Paletted); ok {
		return "paletted"
	}
	return "rgba"
}

// TestIconPNG_Shape spot-checks the 32 px icon: transparent outside the
// plate's rounded corner, ground on the plate's edge, the node's amber at
// the center and a face's teal inside each face.
func TestIconPNG_Shape(t *testing.T) {
	img := renderPlate(smallMark, darkColors, iconSize)
	at := func(x, y int) color.NRGBA { return img.NRGBAAt(x, y) }
	if c := at(0, 0); c.A != 0 {
		t.Errorf("corner pixel %v, want transparent", c)
	}
	opaque := func(hex string) color.NRGBA {
		c := rgb(hex)
		return color.NRGBA{R: uint8(c[0]), G: uint8(c[1]), B: uint8(c[2]), A: 255}
	}
	for _, tc := range []struct {
		name string
		x, y int
		want string
	}{
		{"plate edge", 16, 0, ground},
		{"node", 16, 16, amber},
		{"top face", 16, 5, tealLight},
		{"left face", 6, 16, teal},
		{"right face", 25, 16, tealDeep},
	} {
		if got := at(tc.x, tc.y); got != opaque(tc.want) {
			t.Errorf("%s (%d,%d) = %v, want %s", tc.name, tc.x, tc.y, got, tc.want)
		}
	}
}

// TestBlend_NothingCoveredIsTransparent and the other small helpers.
func TestBlend_NothingCoveredIsTransparent(t *testing.T) {
	if c := blend([5]int{}, [5][3]int{}); c != (color.NRGBA{}) {
		t.Errorf("blend of no samples = %v", c)
	}
	if onPlate(-1, 10) || onPlate(10, canvas+1) || onPlate(0.5, 0.5) || !onPlate(32, 32) {
		t.Error("onPlate misses the plate's bounds or its rounded corner")
	}
	defer func() {
		if recover() == nil {
			t.Error("rgb accepted a bad color")
		}
	}()
	rgb("#12345")
}

// An image without pixels is no PNG, and no icon is one: it is a mistake of
// the caller, not a file to write.
func TestEncodePNG_NoPixels_Panics(t *testing.T) {
	defer func() {
		if err, ok := recover().(error); !ok || !strings.Contains(err.Error(), "invalid image size: 0x0") {
			t.Errorf("recovered %v, want the encoder's error", err)
		}
	}()
	encodePNG(image.NewNRGBA(image.Rectangle{}))
	t.Error("an empty image was encoded")
}

// rgb reads a palette constant, and stops the generator at one that is no
// "#rrggbb" color.
func TestRGB_ColorsAndMistakes(t *testing.T) {
	if got, want := rgb("#0d11ff"), [3]int{0x0d, 0x11, 0xff}; got != want {
		t.Errorf("rgb = %v, want %v", got, want)
	}
	for _, bad := range []string{"#gg1117", "#fff", "#0d1117ff"} {
		func() {
			defer func() {
				if got, want := recover(), "bad color \""+bad+"\""; got != want {
					t.Errorf("%s: recovered %v, want %q", bad, got, want)
				}
			}()
			rgb(bad)
		}()
	}
}
