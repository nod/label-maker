package phomemo

import (
	"math"
	"strings"
)

type Protocol string

const (
	ProtoM110    Protocol = "m110"
	ProtoMSeries Protocol = "m-series"
	ProtoM02     Protocol = "m02"
	ProtoM04     Protocol = "m04"
	ProtoD       Protocol = "d-series"
	ProtoP12     Protocol = "p12"
	ProtoTSPL    Protocol = "tspl"
)

type Media string

const (
	Gap        Media = "gap"
	Continuous Media = "continuous"
	Mark       Media = "mark"
)

// Model describes one printer family.
type Model struct {
	ID       string
	Names    []string // Bluetooth name prefixes, upper case
	Protocol Protocol
	Head     int // print head width in dots
	DPI      int
	Right    bool // roll sits against the right edge instead of centred
	Rotated  bool // the label leaves the printer sideways
	Classic  bool // connects over classic Bluetooth in practice, not LE
	Media    Media
	// Default label size in mm, as you read it.
	DefaultW, DefaultH float64
}

// Models lists every supported printer.
var Models = []Model{
	{ID: "d30", Names: []string{"D30", "D35", "D50", "D110", "Q30"}, Protocol: ProtoD, Head: 120, DPI: 203, Rotated: true, Classic: true, Media: Gap, DefaultW: 40, DefaultH: 12},
	{ID: "p12", Names: []string{"P12"}, Protocol: ProtoP12, Head: 96, DPI: 203, Rotated: true, Media: Continuous, DefaultW: 40, DefaultH: 12},
	{ID: "a30", Names: []string{"A30"}, Protocol: ProtoP12, Head: 120, DPI: 203, Rotated: true, Media: Continuous, DefaultW: 40, DefaultH: 15},
	{ID: "m110", Names: []string{"M110", "M120"}, Protocol: ProtoM110, Head: 384, DPI: 203, Media: Gap, DefaultW: 40, DefaultH: 30},
	{ID: "m110s", Names: []string{"M110S"}, Protocol: ProtoM110, Head: 384, DPI: 203, Right: true, Media: Gap, DefaultW: 40, DefaultH: 30},
	{ID: "m220", Names: []string{"M220"}, Protocol: ProtoM110, Head: 576, DPI: 203, Right: true, Media: Gap, DefaultW: 50, DefaultH: 30},
	{ID: "m221", Names: []string{"M221"}, Protocol: ProtoM110, Head: 576, DPI: 203, Media: Gap, DefaultW: 50, DefaultH: 30},
	{ID: "m200", Names: []string{"M200"}, Protocol: ProtoMSeries, Head: 608, DPI: 203, Media: Gap, DefaultW: 50, DefaultH: 30},
	{ID: "m250", Names: []string{"M250", "M260"}, Protocol: ProtoMSeries, Head: 576, DPI: 203, Media: Gap, DefaultW: 50, DefaultH: 30},
	{ID: "m02", Names: []string{"M02"}, Protocol: ProtoM02, Head: 384, DPI: 203, Media: Continuous, DefaultW: 48, DefaultH: 30},
	{ID: "m02pro", Names: []string{"M02 PRO", "M02PRO"}, Protocol: ProtoM02, Head: 624, DPI: 300, Media: Continuous, DefaultW: 50, DefaultH: 30},
	{ID: "m03", Names: []string{"M03"}, Protocol: ProtoMSeries, Head: 432, DPI: 203, Media: Continuous, DefaultW: 50, DefaultH: 30},
	{ID: "t02", Names: []string{"T02"}, Protocol: ProtoMSeries, Head: 384, DPI: 203, Media: Continuous, DefaultW: 48, DefaultH: 30},
	{ID: "m04", Names: []string{"M04"}, Protocol: ProtoM04, Head: 600, DPI: 300, Media: Continuous, DefaultW: 50, DefaultH: 30},
	{ID: "m04-80", Protocol: ProtoM04, Head: 896, DPI: 300, Media: Continuous, DefaultW: 75, DefaultH: 40},
	{ID: "m04-110", Protocol: ProtoM04, Head: 1232, DPI: 300, Media: Continuous, DefaultW: 104, DefaultH: 60},
	{ID: "d520", Names: []string{"D520"}, Protocol: ProtoTSPL, Head: 816, DPI: 203, Media: Gap, DefaultW: 40, DefaultH: 30},
	{ID: "pm241", Names: []string{"PM-241", "PM241", "PM 241"}, Protocol: ProtoTSPL, Head: 816, DPI: 203, Media: Gap, DefaultW: 102, DefaultH: 152},
}

// ByID finds a model by ID, or by a printer name such as "M120".
func ByID(id string) *Model {
	for i := range Models {
		if strings.EqualFold(Models[i].ID, id) {
			return &Models[i]
		}
	}
	return ByName(id)
}

// ByName identifies a printer from its Bluetooth name; nil if unknown. The
// longest matching prefix wins, so "D520" is not taken for a "D5x".
func ByName(name string) *Model {
	name = strings.ToUpper(strings.TrimSpace(name))
	name = strings.TrimPrefix(name, "MR.IN_")
	var best *Model
	bestLen := 0
	for i := range Models {
		for _, p := range Models[i].Names {
			if strings.HasPrefix(name, p) && len(p) > bestLen {
				best, bestLen = &Models[i], len(p)
			}
		}
	}
	return best
}

// LooksLikeSerial reports whether a Bluetooth name is a bare Phomemo serial
// number (such as Q199E45K1234567). Several models advertise only that, so
// it hints at a printer without saying which one.
func LooksLikeSerial(name string) bool {
	if len(name) < 10 || len(name) > 18 || name[0] != 'Q' {
		return false
	}
	digits := 0
	for _, r := range name {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r < 'A' || r > 'Z':
			return false
		}
	}
	return digits >= 4
}

// Dots converts millimetres to printer dots.
func (m *Model) Dots(mm float64) int {
	return int(math.Round(mm * float64(m.DPI) / 25.4))
}

// Canvas returns the drawable size in dots for a label size in mm, and
// whether the label had to be narrowed to what the head can reach.
func (m *Model) Canvas(wmm, hmm float64) (w, h int, clipped bool) {
	w, h = m.Dots(wmm), m.Dots(hmm)
	across := &w
	if m.Rotated {
		across = &h
	}
	if *across > m.Head {
		*across, clipped = m.Head, true
	}
	return w, h, clipped
}
