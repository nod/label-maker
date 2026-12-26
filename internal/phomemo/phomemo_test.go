package phomemo

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func flat(t *testing.T, id string, b *Bitmap, o Options) []byte {
	t.Helper()
	if o.Density == 0 {
		o.Density = 6
	}
	steps, err := Build(ByID(id), b, o)
	if err != nil {
		t.Fatal(err)
	}
	if steps[len(steps)-1].Done == 0 {
		t.Error("the last step must wait for the print to finish")
	}
	var out []byte
	for _, s := range steps {
		out = append(out, s.Data...)
	}
	return out
}

func unhex(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

// Expected framing comes from the captures documented by phomemo-tools.
func TestM110Framing(t *testing.T) {
	b := NewBitmap(320, 240)
	b.Set(0, 0)
	got := flat(t, "m110", b, Options{Density: 8})
	head := unhex("1b4e0d05 1b4e040f 1f110a 1d763000 3000 f000")
	foot := unhex("1ff00500 1ff00300")
	if !bytes.HasPrefix(got, head) || !bytes.HasSuffix(got, foot) {
		t.Fatalf("bad framing: % x ... % x", got[:20], got[len(got)-8:])
	}
	if want := len(head) + 48*240 + len(foot); len(got) != want {
		t.Fatalf("length %d, want %d", len(got), want)
	}
	// 40 mm label centred on a 48 mm head: 4 blank bytes, then the dot.
	if row := got[len(head):]; !bytes.Equal(row[:5], unhex("00000000 80")) {
		t.Errorf("label not centred: % x", row[:6])
	}
	if !bytes.Contains(flat(t, "m110", b, Options{Media: Continuous}), unhex("1f110b 1d7630")) {
		t.Error("continuous media not selected")
	}
}

func TestRightAlignedRoll(t *testing.T) {
	b := NewBitmap(320, 1)
	b.Set(0, 0)
	got := flat(t, "m110s", b, Options{})
	i := bytes.Index(got, unhex("1d7630"))
	if row := got[i+8:]; row[8] != 0x80 {
		t.Errorf("% x", row[:12])
	}
}

// The image header captured from Print Master talking to a D30.
func TestD30MatchesAppCapture(t *testing.T) {
	b := NewBitmap(320, 96)
	b.Set(0, 0) // top-left as read
	got := flat(t, "d30", b, Options{})
	capture := unhex("1f112400 1b40 1d763000 0c00 4001")
	i := bytes.Index(got, capture)
	if i < 0 {
		t.Fatalf("app's header missing from % x", got[:40])
	}
	data := got[i+len(capture):]
	if len(data) != 12*320+3 {
		t.Fatalf("payload %d bytes", len(data))
	}
	// Clockwise turn: top-left becomes the right end of the first row.
	if data[11] != 0x01 {
		t.Errorf("first row % x", data[:12])
	}
}

// A late start plus a shorter drawing still adds up to one label.
func TestLead(t *testing.T) {
	b := NewBitmap(304, 96)
	b.Set(0, 95) // bottom-left as read: first dot of the first row
	got := flat(t, "d30", b, Options{Lead: 16})
	i := bytes.Index(got, unhex("1d763000 0c00 4001"))
	if i < 0 {
		t.Fatal("total length is not 320 rows")
	}
	data := got[i+8:]
	if !bytes.Equal(data[:192], make([]byte, 192)) || data[192] != 0x80 {
		t.Error("drawing does not start 16 rows in")
	}
}

func TestM02SplitsBlocks(t *testing.T) {
	got := flat(t, "m02", NewBitmap(384, 300), Options{})
	for _, h := range []string{"1d763000 3000 ff00", "1d763000 3000 2d00"} {
		if !bytes.Contains(got, unhex(h)) {
			t.Errorf("missing block %s", h)
		}
	}
}

func TestM04SingleBlock(t *testing.T) {
	got := flat(t, "m04", NewBitmap(591, 700), Options{})
	if n := bytes.Count(got, unhex("1d763000")); n != 1 {
		t.Errorf("%d raster blocks, want 1", n)
	}
}

func TestTSPL(t *testing.T) {
	got := flat(t, "d520", NewBitmap(320, 240), Options{})
	if !bytes.HasPrefix(got, []byte("SIZE 40 mm, 30 mm\r\nGAP 4.6 mm, 0 mm\r\nOFFSET 0 mm\r\n")) {
		t.Errorf("%q", got[:60])
	}
	if !bytes.Contains(got, append([]byte("BITMAP 0,0,40,240,0,"), 0xff, 0xff)) {
		t.Error("blank label should be all ones")
	}
	if !bytes.HasSuffix(got, []byte("PRINT 1\r\n")) {
		t.Errorf("%q", got[len(got)-20:])
	}
}

func TestEveryModelBuildsItsDefaultLabel(t *testing.T) {
	for _, m := range Models {
		w, h, _ := m.Canvas(m.DefaultW, m.DefaultH)
		flat(t, m.ID, NewBitmap(w, h), Options{Flip: true})
	}
}

func TestBuildRejects(t *testing.T) {
	m := ByID("m110")
	if _, err := Build(m, NewBitmap(400, 10), Options{Density: 6}); err == nil {
		t.Error("too wide a label was accepted")
	}
	if _, err := Build(m, NewBitmap(320, 10), Options{Density: 9}); err == nil {
		t.Error("density 9 was accepted")
	}
	if _, err := Build(m, NewBitmap(320, 10), Options{Density: 6, Media: "foil"}); err == nil {
		t.Error("unknown media was accepted")
	}
}

func TestByName(t *testing.T) {
	for name, want := range map[string]string{
		"D30": "d30", "D520BT": "d520", "M110": "m110", "M120_1234": "m110", "M110S": "m110s",
		"Mr.in_M02": "m02", "M02 Pro": "m02pro", "M02S": "m02", "T02": "t02",
		"wyze_hub": "", "HA:D7EB": "", "DESKTOP-1": "", "": "",
	} {
		got := ""
		if m := ByName(name); m != nil {
			got = m.ID
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
	if !LooksLikeSerial("Q199E45K1234567") || LooksLikeSerial("telink_mesh1") {
		t.Error("serial detection")
	}
}

func TestFinished(t *testing.T) {
	if ok, err := Finished(unhex("1a0f0c")); !ok || err != nil {
		t.Error("completion missed")
	}
	if _, err := Finished(unhex("00 1a0bb8")); err != ErrCancelled {
		t.Error("cancellation missed")
	}
	if ok, _ := Finished(unhex("1a0459")); ok {
		t.Error("status mistaken for completion")
	}
}

func TestRotation(t *testing.T) {
	b := NewBitmap(3, 2)
	b.Set(0, 0)
	b.Set(2, 1)
	r := b.Rotate90()
	if r.W != 2 || r.H != 3 || !r.Black(1, 0) || !r.Black(0, 2) {
		t.Error("Rotate90")
	}
	if f := b.Rotate180(); !f.Black(2, 1) || !f.Black(0, 0) {
		t.Error("Rotate180")
	}
}
