// Command labelprint prints labels on Phomemo printers, the ones the
// "Print Master" app drives.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"labelprint/internal/phomemo"
	"labelprint/internal/render"
	"labelprint/internal/transport"
)

const usage = `labelprint prints labels on Phomemo ("Print Master") Bluetooth printers.

  labelprint scan                     find printers nearby
  labelprint setup                    find your printer and remember it
  labelprint print "Hello"            print text, as large as fits
  labelprint print "Box 12" --qr URL  text with a QR code beside it
  labelprint print --image logo.png   print a picture
  labelprint print --barcode 12345    print a Code 128 barcode
  labelprint print "Hi" --preview x.png   save a picture instead of printing
  labelprint test                     print a test label
  labelprint info                     show battery, paper and firmware
  labelprint models                   list supported printers

Use "-" as the text to read it from standard input, and \n for a new line.
Run "labelprint print --help" for every option.
`

// settings are the printer options that setup remembers.
type settings struct {
	Addr    string        `json:"addr,omitempty"`
	Model   string        `json:"model,omitempty"`
	Size    string        `json:"size,omitempty"`
	Media   phomemo.Media `json:"media,omitempty"`
	Density int           `json:"density,omitempty"`
	Flip    bool          `json:"flip,omitempty"`
	Shift   float64       `json:"shift,omitempty"`
	Start   float64       `json:"start,omitempty"`
	Via     string        `json:"via,omitempty"`
}

func (s *settings) flags(fs *flag.FlagSet) {
	fs.StringVar(&s.Addr, "addr", s.Addr, "printer's Bluetooth `address` (default: find it)")
	fs.StringVar(&s.Model, "model", s.Model, "printer `model`, see \"labelprint models\" (default: from its name)")
	fs.StringVar(&s.Size, "size", s.Size, "label size in mm, `WxH` as you read it (default: usual size for the model)")
	fs.StringVar((*string)(&s.Media), "media", string(s.Media), "label `type`: gap, continuous or mark (default: from the model)")
	fs.IntVar(&s.Density, "density", cmp.Or(s.Density, 6), "darkness, 1 to 8")
	fs.BoolVar(&s.Flip, "flip", s.Flip, "turn the label upside down")
	fs.Float64Var(&s.Shift, "shift", s.Shift, "move the print sideways across the print head, in `mm`")
	fs.Float64Var(&s.Start, "start", s.Start, "start printing this many `mm` later, if the beginning misses the label")
	fs.StringVar(&s.Via, "via", s.Via, "connection: ble, classic, or a `path` such as /dev/usb/lp0 or job.bin (default: whichever suits the model, then the other)")
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "labelprint", "config.json"), err
}

func loadSettings() (s settings, err error) {
	path, err := configPath()
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func (s settings) save() (string, error) {
	path, err := configPath()
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, append(data, '\n'), 0o644)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "labelprint:", err)
		os.Exit(1)
	}
}

type app struct {
	in       io.Reader
	out, err io.Writer
}

func run(ctx context.Context, args []string, in io.Reader, out, errw io.Writer) error {
	a := app{in, out, errw}
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	case "models":
		return a.models()
	case "print", "test", "scan", "setup", "info":
	default:
		return fmt.Errorf("unknown command %q (try \"labelprint help\")", cmd)
	}

	set, err := loadSettings()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("labelprint "+cmd, flag.ContinueOnError)
	fs.SetOutput(errw)
	if cmd != "scan" {
		set.flags(fs)
	}
	var job printJob
	if cmd == "print" {
		job.flags(fs)
	}
	if cmd == "test" {
		fs.StringVar(&job.preview, "preview", "", "save the label as a PNG `file` instead of printing")
	}
	// The flag package stops at the first plain argument; carry on past it so
	// options may follow the text. Everything after "--" is text.
	var words []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		used := len(rest) - fs.NArg()
		if fs.NArg() == 0 {
			break
		}
		if used > 0 && rest[used-1] == "--" {
			words = append(words, fs.Args()...)
			break
		}
		words = append(words, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if cmd != "print" && len(words) > 0 {
		return fmt.Errorf("%s takes no arguments, only options", cmd)
	}

	switch cmd {
	case "scan":
		return a.scan(ctx)
	case "setup":
		return a.setup(ctx, set)
	case "info":
		return a.info(ctx, set)
	case "test":
		job.copies = 1
		return a.print(ctx, set, job, true)
	}
	text := strings.Join(words, " ")
	if text == "-" {
		data, err := io.ReadAll(in)
		if err != nil {
			return err
		}
		text = string(data)
	} else {
		text = strings.ReplaceAll(text, `\n`, "\n")
	}
	job.label.Text = text
	return a.print(ctx, set, job, false)
}

func (a app) models() error {
	fmt.Fprintf(a.out, "%-9s %-26s %-8s %-11s %s\n", "MODEL", "BLUETOOTH NAME", "WIDTH", "MEDIA", "DEFAULT SIZE")
	for _, m := range phomemo.Models {
		fmt.Fprintf(a.out, "%-9s %-26s %-8s %-11s %gx%g\n", m.ID, cmp.Or(strings.Join(m.Names, " "), "(choose with --model)"),
			fmt.Sprintf("%.0f mm", float64(m.Head)*25.4/float64(m.DPI)), m.Media, m.DefaultW, m.DefaultH)
	}
	return nil
}

func (a app) scan(ctx context.Context) error {
	bt, err := transport.OpenBluetooth()
	if err != nil {
		return err
	}
	defer bt.Close()
	fmt.Fprintf(a.err, "Scanning for %.0f seconds...\n", scanTime.Seconds())
	devs, err := bt.Scan(ctx, scanTime, nil)
	if err != nil {
		return err
	}
	found := false
	for _, d := range devs {
		note := ""
		if m := phomemo.ByName(d.Name); m != nil {
			note = "<- printer, model " + m.ID
		} else if phomemo.LooksLikeSerial(d.Name) {
			note = "<- probably a printer; its name does not give the model"
		}
		found = found || note != ""
		fmt.Fprintf(a.out, "%s  %4d dBm  %-22s %s\n", d.Addr, d.RSSI, cmp.Or(d.Name, "(no name)"), note)
	}
	if !found {
		fmt.Fprintln(a.err, "No printer recognised. Turn it on, and close the phone app: it only talks to one device at a time.")
	}
	return nil
}

// locate fills in the printer's address and model, scanning if need be.
func (a app) locate(ctx context.Context, s *settings) (*phomemo.Model, error) {
	if s.Model != "" {
		m := phomemo.ByID(s.Model)
		if m == nil {
			return nil, fmt.Errorf("unknown model %q (see \"labelprint models\")", s.Model)
		}
		if s.Addr != "" || strings.Contains(s.Via, "/") || strings.HasSuffix(s.Via, ".bin") {
			return m, nil
		}
	} else if strings.Contains(s.Via, "/") || strings.HasSuffix(s.Via, ".bin") {
		return nil, errors.New("add --model: it cannot be detected over this connection")
	}

	bt, err := transport.OpenBluetooth()
	if err != nil {
		return nil, err
	}
	defer bt.Close()
	fmt.Fprintln(a.err, "Looking for the printer...")
	var until func(transport.Device) bool
	if s.Addr != "" {
		until = func(d transport.Device) bool { return strings.EqualFold(d.Addr, s.Addr) && d.Name != "" }
	}
	devs, err := bt.Scan(ctx, scanTime, until)
	if err != nil {
		return nil, err
	}
	var found []transport.Device
	for _, d := range devs {
		if s.Addr != "" && strings.EqualFold(d.Addr, s.Addr) ||
			s.Addr == "" && (phomemo.ByName(d.Name) != nil || phomemo.LooksLikeSerial(d.Name)) {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 0:
		return nil, errors.New("no printer found: turn it on, close the phone app, and see \"labelprint scan\"")
	case 1:
	default:
		var list []string
		for _, d := range found {
			list = append(list, d.Addr+" "+d.Name)
		}
		return nil, fmt.Errorf("found several printers; choose one with --addr: %s", strings.Join(list, ", "))
	}
	d := found[0]
	s.Addr = d.Addr
	m := phomemo.ByID(s.Model)
	if s.Model == "" {
		m = phomemo.ByName(d.Name)
	}
	if m == nil {
		return nil, fmt.Errorf("found %s (%s) but its name does not give the model: add --model, see \"labelprint models\"", d.Addr, d.Name)
	}
	fmt.Fprintf(a.err, "Found %s (%s), model %s\n", d.Name, d.Addr, m.ID)
	return m, nil
}

func (a app) setup(ctx context.Context, s settings) error {
	m, err := a.locate(ctx, &s)
	if err != nil {
		return err
	}
	s.Model = m.ID
	if _, _, err := parseSize(s.Size, m); err != nil {
		return err
	}
	path, err := s.save()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Saved to %s. Try: labelprint test\n", path)
	return nil
}

// Replaced in tests.
var (
	openClassic = transport.OpenRFCOMM
	scanTime    = 10 * time.Second
)

func (a app) openBLE(ctx context.Context, addr string) (transport.Conn, error) {
	bt, err := transport.OpenBluetooth()
	if err != nil {
		return nil, err
	}
	c, err := bt.Connect(ctx, addr)
	if err != nil {
		bt.Close()
		return nil, err
	}
	return c, nil // the process owns the bus link until it exits
}

func (a app) connect(ctx context.Context, s settings, m *phomemo.Model) (transport.Conn, error) {
	ble := func() (transport.Conn, error) { return a.openBLE(ctx, s.Addr) }
	classic := func() (transport.Conn, error) { return openClassic(s.Addr) }
	switch s.Via {
	case "":
		first, second, other := ble, classic, "classic Bluetooth"
		if m.Classic {
			first, second, other = classic, ble, "Bluetooth LE"
		}
		c, err := first()
		if err == nil || ctx.Err() != nil {
			return c, err
		}
		fmt.Fprintf(a.err, "%v\nTrying %s...\n", err, other)
		return second()
	case "ble":
		return ble()
	case "classic":
		return classic()
	}
	if !strings.Contains(s.Via, "/") && !strings.HasSuffix(s.Via, ".bin") {
		return nil, fmt.Errorf("unknown connection %q (ble, classic, or a path containing / or ending in .bin)", s.Via)
	}
	return transport.OpenFile(s.Via)
}

func (a app) info(ctx context.Context, s settings) error {
	m, err := a.locate(ctx, &s)
	if err != nil {
		return err
	}
	c, err := a.connect(ctx, s, m)
	if err != nil {
		return err
	}
	defer c.Close()
	if c.Chunk() == 0 {
		return errors.New("info needs a Bluetooth connection")
	}
	fmt.Fprintf(a.out, "%-9s %s at %s\n", "model", m.ID, s.Addr)
	for _, q := range phomemo.Queries {
		if q.Name == "cover" && m.ID == "d30" {
			continue // the D30 says "open" whether it is or not
		}
		reply, err := transport.Ask(ctx, c, q.Send, time.Second)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.out, "%-9s %s\n", q.Name, phomemo.Describe(reply))
	}
	return nil
}

type printJob struct {
	label   render.Label
	margin  float64
	copies  int
	preview string
}

func (j *printJob) flags(fs *flag.FlagSet) {
	l := &j.label
	fs.StringVar(&l.QR, "qr", "", "add a QR code with this `content`")
	fs.StringVar(&l.Barcode, "barcode", "", "add a Code 128 barcode with this `content`")
	fs.StringVar(&l.Image, "image", "", "add a picture from a PNG, JPEG, GIF or WebP `file`")
	fs.BoolVar(&l.NoDither, "no-dither", false, "print pictures as plain black and white (good for logos)")
	fs.StringVar(&l.Order, "order", "", "`parts` from left to right, such as image,text,qr")
	fs.StringVar(&l.Font, "font", "bold", "bold, regular, mono, or a TTF/OTF `file`")
	fs.Float64Var(&l.FontSize, "font-size", 0, "text size in `points` (default: as large as fits)")
	fs.StringVar(&l.Align, "align", "center", "left, center or right")
	fs.BoolVar(&l.Border, "border", false, "draw a frame around the label")
	fs.Float64Var(&j.margin, "margin", 1, "blank edge in `mm`")
	fs.IntVar(&j.copies, "copies", 1, "number of labels")
	fs.StringVar(&j.preview, "preview", "", "save the label as a PNG `file` instead of printing")
}

func parseSize(size string, m *phomemo.Model) (w, h float64, err error) {
	if size == "" {
		return m.DefaultW, m.DefaultH, nil
	}
	ws, hs, ok := strings.Cut(strings.ToLower(size), "x")
	w, err1 := strconv.ParseFloat(ws, 64)
	h, err2 := strconv.ParseFloat(hs, 64)
	// The upper bound also turns away NaN and infinities.
	if !ok || err1 != nil || err2 != nil || !(w >= 5 && w <= 1000 && h >= 5 && h <= 1000) {
		return 0, 0, fmt.Errorf("size must look like 40x30, in mm (5 to 1000), got %q", size)
	}
	return w, h, nil
}

func (a app) print(ctx context.Context, s settings, job printJob, test bool) error {
	if job.copies < 1 || job.copies > 100 {
		return fmt.Errorf("copies must be 1 to 100, got %d", job.copies)
	}
	var m *phomemo.Model
	var err error
	if job.preview != "" {
		if s.Model == "" {
			return errors.New("add --model so the preview matches a printer (see \"labelprint models\")")
		}
		if m = phomemo.ByID(s.Model); m == nil {
			return fmt.Errorf("unknown model %q (see \"labelprint models\")", s.Model)
		}
	} else if m, err = a.locate(ctx, &s); err != nil {
		return err
	}

	wmm, hmm, err := parseSize(s.Size, m)
	if err != nil {
		return err
	}
	w, h, clipped := m.Canvas(wmm, hmm)
	if clipped {
		fmt.Fprintf(a.err, "note: the %s prints at most %.0f mm across, so the label's edges stay blank\n", m.ID, float64(m.Head)*25.4/float64(m.DPI))
	}
	// A late start leaves less room, so draw smaller rather than run off the end.
	if !(s.Start >= 0 && s.Start <= 20) {
		return fmt.Errorf("start must be 0 to 20 mm")
	}
	lead := m.Dots(s.Start)
	if m.Rotated {
		w -= lead
	} else {
		h -= lead
	}
	if test {
		job.label = render.Label{Text: fmt.Sprintf("%s\n%gx%g", strings.ToUpper(m.ID), wmm, hmm), QR: "labelprint OK", Border: true}
		job.margin = 1
	}
	if !(job.margin >= 0 && job.margin <= 100) {
		return fmt.Errorf("margin must be 0 to 100 mm")
	}
	job.label.Margin = m.Dots(job.margin)
	bmp, warnings, err := render.Draw(job.label, w, h, m.DPI)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintln(a.err, "warning:", w)
	}
	steps, err := phomemo.Build(m, bmp, phomemo.Options{Density: s.Density, Media: s.Media, Flip: s.Flip, ShiftMM: s.Shift, Lead: lead})
	if err != nil {
		return err
	}
	if job.preview != "" {
		if err := savePNG(job.preview, bmp); err != nil {
			return err
		}
		fmt.Fprintf(a.out, "Saved %s (%dx%d dots); nothing was printed.\n", job.preview, w, h)
		return nil
	}

	c, err := a.connect(ctx, s, m)
	if err != nil {
		return err
	}
	defer func() { c.Close() }()
	for i := range job.copies {
		confirmed, err := transport.Send(ctx, c, steps, func(sent, total int) {
			fmt.Fprintf(a.err, "\rLabel %d of %d: sending %3d%%", i+1, job.copies, sent*100/total)
		})
		fmt.Fprintln(a.err)
		if err != nil {
			return err
		}
		if c.Chunk() > 0 && !confirmed {
			fmt.Fprintln(a.err, "Sent. (The printer did not confirm that it finished; some models never do.)")
		}
	}
	fmt.Fprintln(a.out, "Done.")
	return nil
}

func savePNG(path string, b *phomemo.Bitmap) error {
	img := image.NewPaletted(image.Rect(0, 0, b.W, b.H), color.Palette{color.White, color.Black})
	for y := range b.H {
		for x := range b.W {
			if b.Black(x, y) {
				img.SetColorIndex(x, y, 1)
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
