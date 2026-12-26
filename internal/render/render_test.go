package render

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/oned"
	"github.com/makiuchi-d/gozxing/qrcode"

	"labelprint/internal/phomemo"
)

func toImage(b *phomemo.Bitmap) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, b.W, b.H))
	for i := range g.Pix {
		if !b.Black(i%b.W, i/b.W) {
			g.Pix[i] = 255
		}
	}
	return g
}

func ink(b *phomemo.Bitmap) (n int, box image.Rectangle) {
	for y := range b.H {
		for x := range b.W {
			if b.Black(x, y) {
				n++
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return
}

// Codes are read back by an unrelated library from the exact dots printed.
func TestCodesScan(t *testing.T) {
	const url = "https://example.com/box/12"
	for _, tc := range []struct {
		name   string
		label  Label
		w, h   int
		reader gozxing.Reader
		want   string
	}{
		{"qr", Label{QR: url}, 320, 240, qrcode.NewQRCodeReader(), url},
		{"qr and text", Label{QR: url, Text: "Box 12"}, 320, 240, qrcode.NewQRCodeReader(), url},
		{"qr on a 12 mm label", Label{QR: url, Text: "Box 12"}, 320, 96, qrcode.NewQRCodeReader(), url},
		{"qr on a tall label", Label{QR: url, Text: "Box 12", Border: true}, 240, 400, qrcode.NewQRCodeReader(), url},
		{"utf-8 qr", Label{QR: "caffè ☕"}, 320, 240, qrcode.NewQRCodeReader(), "caffè ☕"},
		{"barcode", Label{Barcode: "BOX-0012"}, 320, 240, oned.NewCode128Reader(), "BOX-0012"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.label.Margin = 8
			b, _, err := Draw(tc.label, tc.w, tc.h, 203)
			if err != nil {
				t.Fatal(err)
			}
			bits, err := gozxing.NewBinaryBitmapFromImage(toImage(b))
			if err != nil {
				t.Fatal(err)
			}
			got, err := tc.reader.Decode(bits, map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true})
			if err != nil {
				t.Fatal("does not scan:", err)
			}
			if got.GetText() != tc.want {
				t.Errorf("scanned %q, want %q", got.GetText(), tc.want)
			}
		})
	}
}

func TestTextFillsButStaysInside(t *testing.T) {
	for _, text := range []string{"Hi", "Hello World", "one\ntwo\nthree", strings.Repeat("spare parts ", 12)} {
		b, _, err := Draw(Label{Text: text, Margin: 8}, 320, 240, 203)
		if err != nil {
			t.Fatal(err)
		}
		n, box := ink(b)
		if n == 0 || !box.In(image.Rect(4, 8, 316, 232)) {
			t.Errorf("%q: %d dots in %v", text, n, box)
		}
		if box.Dx() < 160 && box.Dy() < 120 {
			t.Errorf("%q: only fills %v", text, box)
		}
	}
}

func TestAlign(t *testing.T) {
	left := func(align string) int {
		b, _, err := Draw(Label{Text: "x", FontSize: 12, Align: align}, 320, 96, 203)
		if err != nil {
			t.Fatal(err)
		}
		_, box := ink(b)
		return box.Min.X
	}
	if l, c, r := left("left"), left("center"), left("right"); !(l < c && c < r) {
		t.Error(l, c, r)
	}
}

func TestImage(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 50, 50))
	for y := range 50 {
		for x := range 25 {
			src.Set(x, y, color.Gray{Y: 128}) // right half stays transparent
		}
	}
	path := filepath.Join(t.TempDir(), "a.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		t.Fatal(err)
	}
	f.Close()

	b, _, err := Draw(Label{Image: path}, 200, 200, 203)
	if err != nil {
		t.Fatal(err)
	}
	n, box := ink(b)
	if box.Max.X > 105 {
		t.Errorf("transparent area printed: %v", box)
	}
	if n < 7000 || n > 13000 {
		t.Errorf("mid grey should dither to about half of 20000 dots, got %d", n)
	}
}

func TestErrorsAndWarnings(t *testing.T) {
	for name, l := range map[string]Label{
		"empty":        {},
		"qr, barcode":  {QR: "a", Barcode: "b"},
		"long qr":      {QR: strings.Repeat("x", 1500)},
		"long barcode": {Barcode: strings.Repeat("x", 60)},
		"huge text":    {Text: "Hello", FontSize: 200},
		"wide word":    {Text: strings.Repeat("W", 200)},
		"no such font": {Text: "a", Font: "nope.ttf"},
		"bad align":    {Text: "a", Align: "middle"},
		"order extra":  {Text: "a", Order: "text,qr"},
		"order short":  {Text: "a", QR: "b", Order: "qr"},
		"order twice":  {Text: "a", QR: "b", Order: "qr,qr"},
		"order bars":   {Barcode: "b", Order: "text"},
		"huge margin":  {Text: "a", Margin: 200},
	} {
		if _, _, err := Draw(l, 320, 96, 203); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, w, err := Draw(Label{Text: "hi 🎄"}, 320, 96, 203); err != nil || len(w) != 1 {
		t.Errorf("missing glyph: warnings %v, err %v", w, err)
	}
}

func TestQRTextAndImage(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 100, 100)) // solid black
	path := filepath.Join(t.TempDir(), "a.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		t.Fatal(err)
	}
	f.Close()

	for _, size := range []image.Point{{320, 96}, {304, 96}, {320, 240}, {240, 400}} {
		for _, text := range []string{"Box 12", ""} {
			l := Label{QR: "https://example.com", Text: text, Image: path, Margin: 8}
			b, _, err := Draw(l, size.X, size.Y, 203)
			if err != nil {
				t.Fatal(size, err)
			}
			// The solid image covers the three-quarter point along the label.
			x, y := size.X*3/4, size.Y/2
			if size.Y > size.X {
				x, y = size.X/2, size.Y*3/4
			}
			if !b.Black(x, y) {
				t.Errorf("%v %q: image not where expected", size, text)
			}
			bits, err := gozxing.NewBinaryBitmapFromImage(toImage(b))
			if err != nil {
				t.Fatal(err)
			}
			got, err := qrcode.NewQRCodeReader().Decode(bits, map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true})
			if err != nil || got.GetText() != l.QR {
				t.Errorf("%v %q: QR does not scan: %v", size, text, err)
			}
		}
	}
}

func TestOrder(t *testing.T) {
	const url = "https://example.com"
	area := image.Rect(8, 8, 312, 88)
	for _, tc := range []struct{ text, img, order, want string }{
		{"a", "x", "", "qr,text,image"},
		{"a", "x", "image,text,qr", "image,text,qr"},
		{"a", "x", "Text, QR, image", "text,qr,image"},
		{"a", "", "", "qr,text"},
		{"a", "", "text,qr", "text,qr"},
		{"", "x", "image,qr", "image,qr"},
	} {
		l := Label{QR: url, Text: tc.text, Image: tc.img, Order: tc.order}
		order, err := l.order()
		if err != nil || strings.Join(order, ",") != tc.want {
			t.Errorf("%+v: got %v, %v", tc, order, err)
			continue
		}
		code, pic, text := split(area, l, order)
		at := map[string]image.Rectangle{"qr": code, "image": pic, "text": text}
		x := area.Min.X
		for _, name := range order {
			if r := at[name]; r.Min.X < x || r.Empty() || !r.In(area) {
				t.Errorf("%+v: %s at %v overlaps or is out of order", tc, name, r)
			}
			x = at[name].Max.X
		}
	}
	if o, _ := (Label{Text: "a", Image: "x"}).order(); strings.Join(o, ",") != "image,text" {
		t.Error("image should come before text by default:", o)
	}
	b, _, err := Draw(Label{QR: url, Text: "Box 12", Order: "text,qr", Margin: 8}, 320, 96, 203)
	if err != nil {
		t.Fatal(err)
	}
	bits, err := gozxing.NewBinaryBitmapFromImage(toImage(b))
	if err != nil {
		t.Fatal(err)
	}
	got, err := qrcode.NewQRCodeReader().Decode(bits, map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true})
	if err != nil {
		t.Fatal("moved QR does not scan:", err)
	}
	if x := got.GetResultPoints()[0].GetX(); x < 160 {
		t.Errorf("QR is at %v, want the right side", x)
	}
}
