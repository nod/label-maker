package phomemo

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"time"
)

// Step is one write to the printer.
type Step struct {
	Data  []byte
	Delay time.Duration // pause afterwards
	Reply time.Duration // wait up to this long for any reply
	Done  time.Duration // wait up to this long for "print finished"
}

type Options struct {
	Density int // 1 (light) to 8 (dark)
	Media   Media
	Flip    bool // turn the label upside down
	ShiftMM float64
	Lead    int // blank rows to feed before the label drawing
}

// ErrCancelled means the printer said it dropped the job.
var ErrCancelled = errors.New("the printer cancelled the job (check paper and cover)")

// Finished looks for the printer's end-of-job report in its replies.
func Finished(replies []byte) (bool, error) {
	if bytes.Contains(replies, []byte{0x1a, 0x0b, 0xb8}) {
		return true, ErrCancelled
	}
	return bytes.Contains(replies, []byte{0x1a, 0x0f, 0x0c}), nil
}

const ms = time.Millisecond

// Build turns a label, drawn the way it is read, into the writes that print it.
func Build(m *Model, label *Bitmap, o Options) ([]Step, error) {
	if o.Density < 1 || o.Density > 8 {
		return nil, fmt.Errorf("density must be 1-8, got %d", o.Density)
	}
	if o.Media == "" {
		o.Media = m.Media
	}
	if o.Media != Gap && o.Media != Continuous && o.Media != Mark {
		return nil, fmt.Errorf("unknown media %q (gap, continuous or mark)", o.Media)
	}
	if o.Flip {
		label = label.Rotate180()
	}
	if m.Rotated {
		label = label.Rotate90()
	}
	if label.W > m.Head {
		return nil, fmt.Errorf("label is %d dots wide but the %s prints %d", label.W, m.ID, m.Head)
	}
	img := fitHead(m, label, m.Dots(o.ShiftMM))
	if o.Lead > 0 {
		img = img.remap(img.W, img.H+o.Lead, func(x, y int) (int, int) { return x, y + o.Lead })
	}

	var steps []Step
	send := func(d time.Duration, data ...byte) { steps = append(steps, Step{Data: data, Delay: d}) }
	media := map[Media]byte{Gap: 0x0a, Continuous: 0x0b, Mark: 0x26}[o.Media]
	heat := []byte{40, 60, 80, 100, 120, 140, 160, 200}[o.Density-1]

	// Without a finish report, allow for the slowest expected print speed.
	done := max(2500*ms, time.Duration(img.H)*time.Second/150+1500*ms)

	switch m.Protocol {
	case ProtoM110:
		send(30*ms, 0x1b, 0x4e, 0x0d, 5) // speed
		send(30*ms, 0x1b, 0x4e, 0x04, byte(math.Round(5+float64(o.Density)*1.25)))
		send(30*ms, 0x1f, 0x11, media)
		if err := raster(&steps, img, math.MaxUint16); err != nil {
			return nil, err
		}
		send(0, 0x1f, 0xf0, 0x05, 0x00, 0x1f, 0xf0, 0x03, 0x00)

	case ProtoMSeries:
		send(100*ms, 0x1b, 0x40)
		send(30*ms, 0x1b, 0x37, 7, heat, 2)
		send(50*ms, 0x1d, 0x7c, byte(o.Density))
		if err := raster(&steps, img, math.MaxUint16); err != nil {
			return nil, err
		}
		send(0, 0x1b, 0x4a, 32) // feed

	case ProtoM02:
		send(50*ms, 0x10, 0xff, 0xfe, 0x01)
		send(100*ms, 0x1b, 0x40)
		send(30*ms, 0x1b, 0x37, 7, heat, 2)
		// The app sends this printer at most 255 rows per block.
		if err := raster(&steps, img, 255); err != nil {
			return nil, err
		}
		send(0, 0x1b, 0x64, 2)

	case ProtoM04:
		send(30*ms, 0x1f, 0x11, 0x02, byte(math.Round(float64(o.Density)/8*15)))
		send(30*ms, 0x1f, 0x11, 0x37, byte(math.Round(100+float64(o.Density-1)*50/3)))
		send(30*ms, 0x1f, 0x11, media)
		send(30*ms, 0x1f, 0x11, 0x35, 0x00) // uncompressed
		// One block only: later raster headers are ignored.
		if err := raster(&steps, img, math.MaxUint16); err != nil {
			return nil, err
		}
		send(30*ms, 0x1b, 0x64, 2)
		send(0, 0x1b, 0x64, 2)
		// It buffers quickly, prints about 1 KB/s, and truncates on disconnect.
		done = max(8*time.Second, time.Duration(len(img.Data))*ms)

	case ProtoD:
		if o.Media == Continuous {
			// Blank rows carry the print past the cutter (7 mm away).
			img = img.place(img.W, img.H+56+32, 0)
		}
		send(30*ms, 0x1b, 0x37, 7, heat, 2)
		send(30*ms, 0x1f, 0x11, media)
		send(30*ms, 0x1f, 0x11, 0x24, 0x00)
		send(0, 0x1b, 0x40)
		if err := raster(&steps, img, math.MaxUint16); err != nil {
			return nil, err
		}
		send(0, 0x1b, 0x64, 0) // print, stop at the gap

	case ProtoP12:
		for _, q := range [][]byte{
			{0x1f, 0x11, 0x38},
			{0x1f, 0x11, 0x11, 0x1f, 0x11, 0x12, 0x1f, 0x11, 0x09, 0x1f, 0x11, 0x13},
			{0x1f, 0x11, 0x09},
			{0x1f, 0x11, 0x19, 0x1f, 0x11, 0x11},
			{0x1f, 0x11, 0x19},
			{0x1f, 0x11, 0x07},
		} {
			steps = append(steps, Step{Data: q, Reply: 500 * ms})
		}
		send(50*ms, 0x1f, 0x11, 0x02, byte((o.Density+1)/2))
		send(0, 0x1b, 0x40)
		if err := raster(&steps, img, math.MaxUint16); err != nil {
			return nil, err
		}
		send(50*ms, 0x1b, 0x64, 13)
		send(0, 0x1b, 0x64, 13)

	case ProtoTSPL:
		tspl(&steps, m, img, o)

	default:
		return nil, fmt.Errorf("no protocol for model %s", m.ID)
	}

	steps[len(steps)-1].Done = done
	return steps, nil
}

// fitHead positions the label under the print head. TSPL printers and the
// D-series are told the label width instead, so they only need whole bytes.
func fitHead(m *Model, b *Bitmap, shift int) *Bitmap {
	w := (b.W + 7) / 8 * 8
	if m.Protocol != ProtoTSPL && m.Protocol != ProtoD {
		w = m.Head
	}
	dx := (w - b.W) / 2
	if m.Right {
		dx = w - b.W
	}
	return b.place(w, b.H, dx+shift)
}

// raster appends "GS v 0" image blocks of at most maxRows rows.
func raster(steps *[]Step, b *Bitmap, maxRows int) error {
	if b.H == 0 || b.H > math.MaxUint16 {
		return fmt.Errorf("label length of %d dots is out of range", b.H)
	}
	for y := 0; y < b.H; y += maxRows {
		rows := min(maxRows, b.H-y)
		*steps = append(*steps,
			Step{Data: []byte{0x1d, 0x76, 0x30, 0, byte(b.Stride), byte(b.Stride >> 8), byte(rows), byte(rows >> 8)}},
			Step{Data: b.Data[y*b.Stride : (y+rows)*b.Stride]})
	}
	(*steps)[len(*steps)-1].Delay = 300 * ms
	return nil
}

func tspl(steps *[]Step, m *Model, b *Bitmap, o Options) {
	gap, offset, end := 3.0, -3.0, true
	if m.ID == "d520" {
		gap, offset, end = 4.6, 0, false
	}
	if o.Media == Continuous {
		gap, offset = 0, 0
	}
	line := func(format string, a ...any) {
		*steps = append(*steps, Step{Data: fmt.Appendf(nil, format+"\r\n", a...), Delay: 50 * ms})
	}
	mm := func(dots int) float64 { return math.Round(float64(dots) * 25.4 / float64(m.DPI)) }
	line("SIZE %g mm, %g mm", mm(b.W), mm(b.H))
	if o.Media == Mark {
		line("BLINE %g mm, 0 mm", gap)
	} else {
		line("GAP %g mm, 0 mm", gap)
	}
	line("OFFSET %g mm", offset)
	line("DENSITY %d", int(math.Round(float64(o.Density)/8*15)))
	line("SPEED 4")
	line("DIRECTION 0,0")
	line("CLS")
	inv := make([]byte, len(b.Data)) // TSPL uses 0 for black
	for i, v := range b.Data {
		inv[i] = ^v
	}
	*steps = append(*steps,
		Step{Data: fmt.Appendf(nil, "BITMAP 0,0,%d,%d,0,", b.Stride, b.H)},
		Step{Data: inv})
	line("")
	line("PRINT 1")
	if end {
		line("END")
	}
}
