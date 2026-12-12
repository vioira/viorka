package storage

import (
	"cmp"
	_ "embed"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// x/text has older pinyin weights (e.g. 重) and puts Latin before Han.
// Use the browser's primary Han order and let x/text break case/accent
// ties. Keep the collators local to a request: they have mutable buffers.
//
//go:generate node ../../scripts/generate_relay_collation.mjs
//go:embed relay_zh.txt
var relayHanOrder string

var relayHanRank = func() [0xa000]uint16 {
	var rank [0xa000]uint16
	var next uint16
	for _, r := range relayHanOrder {
		if r != '\n' {
			next++
			rank[r] = next
		}
	}
	return rank
}()

// The three Mandarin contractions sort just before the indicated
// characters. The second rune is identical for equal contractions, so
// the caller can keep walking one rune at a time.
func hanWeight(r rune, tail string) int {
	switch {
	case r == '沈' && strings.HasPrefix(tail, "阳"):
		return 2*int(relayHanRank['沈']) - 1
	case r == '藏' && strings.HasPrefix(tail, "文"):
		return 2*int(relayHanRank['臓']) - 1
	case r == '重' && strings.HasPrefix(tail, "庆"):
		return 2*int(relayHanRank['崇']) - 1
	}
	if int(r) < len(relayHanRank) && relayHanRank[r] != 0 {
		return 2 * int(relayHanRank[r])
	}
	return 2*len(relayHanRank) + int(r)
}

func relayNameOrder() func(string, string) int {
	primary := collate.New(language.SimplifiedChinese, collate.Loose)
	full := collate.New(language.SimplifiedChinese)
	return func(a, b string) int {
		x, y := a, b
		for x != "" && y != "" {
			l, ln := utf8.DecodeRuneInString(x)
			r, rn := utf8.DecodeRuneInString(y)
			x, y = x[ln:], y[rn:]
			if l == r && l != '沈' && l != '藏' && l != '重' {
				continue
			}
			left, right := unicode.Is(unicode.Han, l), unicode.Is(unicode.Han, r)
			switch {
			case left && right:
				if c := cmp.Compare(hanWeight(l, x), hanWeight(r, y)); c != 0 {
					return c
				}
			case left:
				if primary.CompareString(string(r), "a") < 0 {
					return 1
				}
				return -1
			case right:
				if primary.CompareString(string(l), "a") < 0 {
					return -1
				}
				return 1
			default:
				if c := primary.CompareString(string(l), string(r)); c != 0 {
					return c
				}
			}
		}
		if x != "" || y != "" {
			return strings.Compare(x, y)
		}
		return full.CompareString(a, b)
	}
}
