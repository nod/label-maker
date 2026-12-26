// Package render draws labels as 1-bit images.
package render

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"slices"
	"strings"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/code128"
	"github.com/boombuler/barcode/qr"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"

	"labelprint/internal/phomemo"
)

// Label describes what to draw. A QR code and an image
// may share a label; a barcode takes the full width, so it cannot join them.
type Label struct {
	Text     string
	Font     string  // bold, regular, mono, or a font file
	FontSize float64 // points; 0 picks the largest that fits
	Align    string  // left, center, right

	QR       string
	Barcode  string // Code 128
	Image    string // PNG, JPEG, GIF or WebP file
	NoDither bool

	// Order lists the parts from left to right (top to bottom on tall labels),
	// such as "image,text,qr". Empty means the QR code or image first, or the
	// code, text and image when there are all three.
	Order string

	Border bool
	Margin int // dots
}

type canvas struct {
	*image.Gray
	dpi      int
	warnings []string
}

func (c *canvas) warn(format string, a ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, a...))
}

// Draw renders the label at w x h dots. Warnings describe things that will
// print but may disappoint.
func Draw(l Label, w, h, dpi int) (*phomemo.Bitmap, []string, error) {
	if l.Barcode != "" && (l.QR != "" || l.Image != "") {
		return nil, nil, errors.New("a barcode needs the full width, so it cannot share a label with a QR code or image")
	}
	if l.QR == "" && l.Barcode == "" && l.Image == "" && strings.TrimSpace(l.Text) == "" {
		return nil, nil, errors.New("nothing to print: give some text, a QR code, a barcode or an image")
	}

	c := &canvas{Gray: image.NewGray(image.Rect(0, 0, w, h)), dpi: dpi}
	draw.Draw(c, c.Bounds(), image.White, image.Point{}, draw.Src)
	area := c.Bounds().Inset(l.Margin)
	if l.Border {
		const thick = 3
		draw.Draw(c, area, image.Black, image.Point{}, draw.Src)
		draw.Draw(c, area.Inset(thick), image.White, image.Point{}, draw.Src)
		area = area.Inset(thick + 6)
	}
	if area.Dx() < 16 || area.Dy() < 16 {
		return nil, nil, errors.New("label is too small for its margins")
	}

	if l.Barcode != "" && l.Text == "" {
		l.Text = l.Barcode // the usual human-readable line
	}
	order, err := l.order()
	if err != nil {
		return nil, nil, err
	}
	code, pic, text := split(area, l, order)
	if l.QR != "" {
		err = c.qr(l.QR, code)
	} else if l.Barcode != "" {
		err = c.barcode(l.Barcode, code)
	}
	if err == nil && l.Image != "" {
		err = c.image(l.Image, pic, !l.NoDither)
	}
	if err == nil && l.Text != "" {
		err = c.text(l, text)
	}
	if err != nil {
		return nil, nil, err
	}

	b := phomemo.NewBitmap(w, h)
	for y := range h {
		for x := range w {
			if c.GrayAt(x, y).Y < 128 {
				b.Set(x, y)
			}
		}
	}
	return b, c.warnings, nil
}

// order returns the parts this label has, in the order they are laid out.
func (l Label) order() ([]string, error) {
	var have []string
	if l.QR != "" {
		have = append(have, "qr")
	}
	if l.Text != "" {
		have = append(have, "text")
	}
	if l.Image != "" {
		have = append(have, "image")
	}
	if l.QR == "" {
		slices.Sort(have) // image before text
	}
	if l.Order == "" {
		return have, nil
	}
	if l.Barcode != "" {
		return nil, errors.New("a barcode always goes below its text, so --order does not apply")
	}
	want := strings.Split(strings.ToLower(strings.ReplaceAll(l.Order, " ", "")), ",")
	if !slices.Equal(slices.Sorted(slices.Values(want)), slices.Sorted(slices.Values(have))) {
		return nil, fmt.Errorf("order must list exactly what is on this label, such as %q, got %q", strings.Join(have, ","), l.Order)
	}
	return want, nil
}

// split divides the label between its parts: side by side on wide labels,
// stacked on tall ones, and barcodes always below their text.
func split(a image.Rectangle, l Label, order []string) (code, pic, text image.Rectangle) {
	const gap = 10
	code, pic, text = a, a, a
	if l.Barcode != "" {
		y := a.Min.Y + a.Dy()*35/100
		text.Max.Y, code.Min.Y = y-gap/2, y+gap/2
		return
	}

	wide := a.Dx() >= a.Dy()
	long, short, share := a.Dx(), a.Dy(), 55
	if !wide {
		long, short, share = short, long, 65
	}
	if len(order) == 3 {
		share = 35
	}
	// Graphics are square; text gets the rest. Without text they share evenly.
	room := long - gap*(len(order)-1)
	graphic := min(short, long*share/100)
	if l.Text == "" {
		graphic = room / len(order)
	}
	at := 0
	for _, name := range order {
		size := graphic
		if name == "text" {
			size = room - graphic*(len(order)-1)
		}
		r := a
		if wide {
			r.Min.X = a.Min.X + at
			r.Max.X = r.Min.X + size
		} else {
			r.Min.Y = a.Min.Y + at
			r.Max.Y = r.Min.Y + size
		}
		at += size + gap
		switch name {
		case "qr":
			code = r
		case "image":
			pic = r
		case "text":
			text = r
		}
	}
	return
}

// modules draws a code at a whole number of dots per module, since uneven
// modules are what makes small codes unscannable.
func (c *canvas) modules(code barcode.Barcode, sx, sy int, r image.Rectangle) {
	b := code.Bounds()
	x0 := r.Min.X + (r.Dx()-b.Dx()*sx)/2
	y0 := r.Min.Y + (r.Dy()-b.Dy()*sy)/2
	for y := range b.Dy() {
		for x := range b.Dx() {
			if g := color.GrayModel.Convert(code.At(b.Min.X+x, b.Min.Y+y)).(color.Gray); g.Y < 128 {
				p := image.Pt(x0+x*sx, y0+y*sy)
				draw.Draw(c, image.Rectangle{Min: p, Max: p.Add(image.Pt(sx, sy))}, image.Black, image.Point{}, draw.Src)
			}
		}
	}
}

func (c *canvas) qr(content string, r image.Rectangle) error {
	code, err := qr.Encode(content, qr.M, qr.Auto)
	if err != nil {
		return fmt.Errorf("QR code: %w", err)
	}
	n := code.Bounds().Dx()
	scale := min(r.Dx(), r.Dy()) / n
	if scale < 2 {
		return fmt.Errorf("the QR code needs %d squares a side, too many to scan at this size: shorten it or use a bigger label", n)
	}
	if mm := float64(scale) * 25.4 / float64(c.dpi); mm < 0.33 {
		c.warn("the QR code squares are only %.2f mm; shorter content scans more easily", mm)
	}
	c.modules(code, scale, scale, r)
	return nil
}

func (c *canvas) barcode(content string, r image.Rectangle) error {
	code, err := code128.Encode(content)
	if err != nil {
		return fmt.Errorf("barcode: %w", err)
	}
	n := code.Bounds().Dx()
	scale := min(r.Dx()/(n+10), 4) // leave a quiet zone; the margin helps too
	if scale < 1 {
		return fmt.Errorf("the barcode needs %d bars across, too many for this label", n)
	}
	if scale == 1 {
		c.warn("the barcode's bars are one dot wide and may not scan; use shorter content or a wider label")
	}
	c.modules(code, scale, r.Dy(), r)
	return nil
}

func (c *canvas) image(path string, r image.Rectangle, dither bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	b := src.Bounds()
	if b.Empty() {
		return fmt.Errorf("%s: image is empty", path)
	}
	scale := min(float64(r.Dx())/float64(b.Dx()), float64(r.Dy())/float64(b.Dy()))
	w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
	dst := image.Rect(0, 0, w, h).Add(r.Min).Add(image.Pt((r.Dx()-w)/2, (r.Dy()-h)/2))

	gray := image.NewGray(dst)
	draw.Draw(gray, dst, image.White, image.Point{}, draw.Src) // behind transparency
	draw.CatmullRom.Scale(gray, dst, src, b, draw.Over, nil)
	if dither {
		out := image.NewPaletted(dst, color.Palette{color.Black, color.White})
		draw.FloydSteinberg.Draw(out, dst, gray, dst.Min)
		draw.Draw(c, dst, out, dst.Min, draw.Src)
	} else {
		draw.Draw(c, dst, gray, dst.Min, draw.Src)
	}
	return nil
}

func loadFont(name string) (*sfnt.Font, error) {
	switch name {
	case "", "bold":
		return opentype.Parse(gobold.TTF)
	case "regular":
		return opentype.Parse(goregular.TTF)
	case "mono":
		return opentype.Parse(gomonobold.TTF)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("font must be bold, regular, mono or a font file: %w", err)
	}
	// Also accepts single fonts; collections use their first face.
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return coll.Font(0)
}

// wrap breaks text into lines no wider than width. ok is false if a single
// word is too wide.
func wrap(face font.Face, text string, width int) (lines []string, ok bool) {
	ok = true
	limit := fixed.I(width)
	for para := range strings.SplitSeq(text, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if font.MeasureString(face, word) > limit {
				ok = false
			}
			if next := line + " " + word; line == "" {
				line = word
			} else if font.MeasureString(face, next) <= limit {
				line = next
			} else {
				lines = append(lines, line)
				line = word
			}
		}
		lines = append(lines, line)
	}
	return lines, ok
}

func (c *canvas) text(l Label, r image.Rectangle) error {
	if l.Align != "" && l.Align != "left" && l.Align != "center" && l.Align != "right" {
		return fmt.Errorf("unknown alignment %q (left, center or right)", l.Align)
	}
	f, err := loadFont(l.Font)
	if err != nil {
		return err
	}
	text := strings.Trim(strings.ReplaceAll(l.Text, "\r\n", "\n"), "\n")
	var buf sfnt.Buffer
	missing := map[rune]bool{}
	for _, ch := range text {
		if i, err := f.GlyphIndex(&buf, ch); ch >= ' ' && !missing[ch] && (err != nil || i == 0) {
			missing[ch] = true
			c.warn("the font has no %q; try --font with a font file that does", ch)
		}
	}

	// try lays the text out at a size in dots.
	try := func(size float64) (face font.Face, lines []string, lineH int, ok bool, err error) {
		face, err = opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			return
		}
		lines, ok = wrap(face, text, r.Dx())
		m := face.Metrics()
		lineH = (m.Ascent + m.Descent).Ceil()
		return face, lines, lineH, ok && lineH*len(lines) <= r.Dy(), nil
	}

	size := l.FontSize * float64(c.dpi) / 72
	if size == 0 {
		const smallest = 10
		lo, hi := smallest, r.Dy()*2
		for lo < hi {
			mid := (lo + hi + 1) / 2
			_, _, _, ok, err := try(float64(mid))
			if err != nil {
				return err
			}
			if ok {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		size = float64(lo)
	}
	face, lines, lineH, ok, err := try(size)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("the text does not fit: shorten it, make it smaller or use a bigger label")
	}
	if size < 16 {
		c.warn("the text is very small (%.1f mm)", size*25.4/float64(c.dpi))
	}

	y := r.Min.Y + (r.Dy()-lineH*len(lines))/2 + face.Metrics().Ascent.Ceil()
	d := font.Drawer{Dst: c, Src: image.Black, Face: face}
	for _, line := range lines {
		x := r.Min.X
		if free := r.Dx() - d.MeasureString(line).Ceil(); l.Align == "right" {
			x += free
		} else if l.Align != "left" {
			x += free / 2
		}
		d.Dot = fixed.P(x, y)
		d.DrawString(line)
		y += lineH
	}
	return nil
}
