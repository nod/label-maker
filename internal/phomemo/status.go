package phomemo

import (
	"fmt"
	"strings"
)

// Query asks the printer about itself.
type Query struct {
	Name string
	Send []byte
}

var Queries = []Query{
	{"battery", []byte{0x1f, 0x11, 0x08}},
	{"paper", []byte{0x1f, 0x11, 0x11}},
	{"cover", []byte{0x1f, 0x11, 0x12}},
	{"firmware", []byte{0x1f, 0x11, 0x07}},
	{"serial", []byte{0x1f, 0x11, 0x09}},
}

// Describe puts a status reply (1a, type, data) into words.
func Describe(r []byte) string {
	if len(r) == 0 {
		return "(no reply)"
	}
	if len(r) >= 3 && r[0] == 0x1a {
		switch v := r[2]; r[1] {
		case 0x04:
			if low, ok := map[byte]int{0xa1: 10, 0xa2: 5, 0xa3: 3, 0xa4: 0}[v]; ok {
				return fmt.Sprintf("%d%%", low)
			}
			return fmt.Sprintf("%d%%", v)
		case 0x05:
			switch v {
			case 0x98:
				return "open"
			case 0x99:
				return "closed"
			}
		case 0x06:
			if v == 0x88 {
				return "out"
			}
			return "ok"
		case 0x07:
			return strings.Trim(strings.ReplaceAll(fmt.Sprint(r[2:]), " ", "."), "[]")
		case 0x08:
			return fmt.Sprintf("%q", r[2:])
		}
	}
	return fmt.Sprintf("unrecognised reply % x", r)
}
