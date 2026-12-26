// Package phomemo builds print jobs for the Phomemo label printers driven by
// the "Print Master" Android app.
package phomemo

// Bitmap is a 1-bit image, most significant bit leftmost, set bit = black.
type Bitmap struct {
	W, H   int
	Stride int // bytes per row
	Data   []byte
}

func NewBitmap(w, h int) *Bitmap {
	stride := (w + 7) / 8
	return &Bitmap{W: w, H: h, Stride: stride, Data: make([]byte, stride*h)}
}

func (b *Bitmap) Set(x, y int) {
	if x >= 0 && y >= 0 && x < b.W && y < b.H {
		b.Data[y*b.Stride+x/8] |= 0x80 >> (x % 8)
	}
}

func (b *Bitmap) Black(x, y int) bool {
	return b.Data[y*b.Stride+x/8]&(0x80>>(x%8)) != 0
}

// remap returns a w x h bitmap with every black dot moved through f.
func (b *Bitmap) remap(w, h int, f func(x, y int) (int, int)) *Bitmap {
	out := NewBitmap(w, h)
	for y := range b.H {
		for x := range b.W {
			if b.Black(x, y) {
				out.Set(f(x, y))
			}
		}
	}
	return out
}

// Rotate90 turns the image a quarter turn clockwise.
func (b *Bitmap) Rotate90() *Bitmap {
	return b.remap(b.H, b.W, func(x, y int) (int, int) { return b.H - 1 - y, x })
}

func (b *Bitmap) Rotate180() *Bitmap {
	return b.remap(b.W, b.H, func(x, y int) (int, int) { return b.W - 1 - x, b.H - 1 - y })
}

// place puts the image on a w x h canvas, offset by dx dots.
func (b *Bitmap) place(w, h, dx int) *Bitmap {
	return b.remap(w, h, func(x, y int) (int, int) { return x + dx, y })
}
