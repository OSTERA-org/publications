// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"math"
	"strconv"
	"strings"
)

// pdfFont turns the character codes of a font into text.
type pdfFont struct {
	wide     bool // two bytes for each code
	unicode  map[int]string
	encoding map[int]string
	widths   map[int]float64
	width    float64 // for the codes that widths does not have
	scale    float64 // from the width units of the font to thousandths
}

type char struct {
	text  string
	width float64
	space bool // the one byte code 32, which word spacing applies to
}

func (p *pdfFont) decode(raw []byte) []char {
	var list []char
	step := 1
	if p.wide {
		step = 2
	}
	for i := 0; i+step <= len(raw); i += step {
		code := int(raw[i])
		if p.wide {
			code = code<<8 | int(raw[i+1])
		}
		text, known := p.unicode[code]
		if !known {
			text = p.encoding[code]
		}
		width, known := p.widths[code]
		if !known {
			width = p.width
		}
		list = append(list, char{text, width * p.scale, !p.wide && code == 32})
	}
	return list
}

func (r *pageReader) font(v any) *pdfFont {
	if key, isRef := v.(pdfRef); isRef {
		if known, has := r.fonts[key]; has {
			return known
		}
		r.fonts[key] = r.readFont(r.f.dict(v))
		return r.fonts[key]
	}
	return r.readFont(r.f.dict(v))
}

func (r *pageReader) readFont(d pdfDict) *pdfFont {
	if d == nil {
		return nil
	}
	f := r.f
	p := &pdfFont{widths: map[int]float64{}, encoding: map[int]string{}, width: 500, scale: 1}
	if s, isStream := f.get(d["ToUnicode"]).(pdfStream); isStream {
		if body, err := f.decode(s); err == nil {
			p.unicode = readCMap(body)
		}
	}
	if f.get(d["Subtype"]) == pdfName("Type0") {
		p.wide = true
		var inner pdfDict
		if list := f.list(d["DescendantFonts"]); len(list) > 0 {
			inner = f.dict(list[0])
		}
		p.width = f.number(inner["DW"], 1000)
		w := f.list(inner["W"])
		for i := 0; i+1 < len(w); {
			first := int(f.number(w[i], 0))
			if list := f.list(w[i+1]); list != nil {
				for k, x := range list {
					p.widths[first+k] = f.number(x, p.width)
				}
				i += 2
				continue
			}
			if i+2 >= len(w) {
				break
			}
			last := min(int(f.number(w[i+1], 0)), first+65535)
			for k := first; k <= last; k++ {
				p.widths[k] = f.number(w[i+2], p.width)
			}
			i += 3
		}
		return p
	}

	if m := f.list(d["FontMatrix"]); len(m) == 6 && f.get(d["Subtype"]) == pdfName("Type3") {
		p.scale = math.Abs(f.number(m[0], 0.001)) * 1000
	}
	first := int(f.number(d["FirstChar"], 0))
	for i, x := range f.list(d["Widths"]) {
		p.widths[first+i] = f.number(x, 0)
	}
	base, _ := f.get(d["Encoding"]).(pdfName)
	encoding := f.dict(d["Encoding"])
	if encoding != nil {
		base, _ = f.get(encoding["BaseEncoding"]).(pdfName)
	}
	name, _ := f.get(d["BaseFont"]).(pdfName)
	for code := 32; code < 256; code++ {
		p.encoding[code] = baseChar(base, code)
	}
	if d["Encoding"] == nil && texFont(string(name)) {
		for code, text := range texChars {
			p.encoding[code] = text
		}
	}
	code := 0
	for _, x := range f.list(encoding["Differences"]) {
		switch x := f.get(x).(type) {
		case float64:
			code = int(x)
		case pdfName:
			p.encoding[code] = glyphText(string(x))
			code++
		}
	}
	return p
}

// readCMap reads a ToUnicode map, from character codes to text.
func readCMap(body []byte) map[int]string {
	m := map[int]string{}
	code := func(v any) (int, bool) {
		raw, isString := v.(pdfRaw)
		n := 0
		for _, c := range raw {
			n = n<<8 | int(c)
		}
		return n, isString
	}
	l := &pdfLexer{data: body}
	var args []any
	for l.pos < len(body) {
		v := l.next(false, 0)
		op, isOp := v.(pdfOp)
		if !isOp {
			if _, end := v.(pdfEnd); !end {
				args = append(args, v)
			}
			continue
		}
		switch op {
		case "endbfchar":
			for i := 0; i+1 < len(args); i += 2 {
				from, good := code(args[i])
				if to, isString := args[i+1].(pdfRaw); good && isString {
					m[from] = fromUTF16(to)
				}
			}
		case "endbfrange":
			for i := 0; i+2 < len(args); i += 3 {
				first, good1 := code(args[i])
				last, good2 := code(args[i+1])
				if !good1 || !good2 || last-first > 65535 {
					continue
				}
				switch to := args[i+2].(type) {
				case pdfRaw:
					for k := first; k <= last && len(to) > 0; k++ {
						next := append([]byte{}, to...)
						carry := k - first
						for j := len(next) - 1; j >= 0 && carry > 0; j-- {
							carry += int(next[j])
							next[j] = byte(carry)
							carry >>= 8
						}
						m[k] = fromUTF16(next)
					}
				case []any:
					for k, x := range to {
						if raw, isString := x.(pdfRaw); isString && first+k <= last {
							m[first+k] = fromUTF16(raw)
						}
					}
				}
			}
		}
		args = args[:0]
	}
	return m
}

// baseChar is the text of a code in the encodings that PDF defines. The
// letters, digits, and signs of ASCII are the same in all of them.
func baseChar(base pdfName, code int) string {
	if code < 127 {
		if base == "" || base == "StandardEncoding" {
			switch code {
			case 39:
				return "\u2019"
			case 96:
				return "\u2018"
			}
		}
		return string(rune(code))
	}
	high := winAnsi
	switch base {
	case "MacRomanEncoding":
		high = macRoman
	case "", "StandardEncoding":
		return standard[code]
	}
	if r := []rune(high); code-128 >= 0 && code-128 < len(r) {
		return string(r[code-128])
	}
	return ""
}

// The codes from 128 to 255 of the encodings of Windows and the Mac.
const (
	winAnsi = "\u20ac\u2022\u201a\u0192\u201e\u2026\u2020\u2021\u02c6\u2030\u0160\u2039\u0152\u2022\u017d\u2022" +
		"\u2022\u2018\u2019\u201c\u201d\u2022\u2013\u2014\u02dc\u2122\u0161\u203a\u0153\u2022\u017e\u0178" +
		"\u00a0\u00a1\u00a2\u00a3\u00a4\u00a5\u00a6\u00a7\u00a8\u00a9\u00aa\u00ab\u00ac\u00ad\u00ae\u00af" +
		"\u00b0\u00b1\u00b2\u00b3\u00b4\u00b5\u00b6\u00b7\u00b8\u00b9\u00ba\u00bb\u00bc\u00bd\u00be\u00bf" +
		"\u00c0\u00c1\u00c2\u00c3\u00c4\u00c5\u00c6\u00c7\u00c8\u00c9\u00ca\u00cb\u00cc\u00cd\u00ce\u00cf" +
		"\u00d0\u00d1\u00d2\u00d3\u00d4\u00d5\u00d6\u00d7\u00d8\u00d9\u00da\u00db\u00dc\u00dd\u00de\u00df" +
		"\u00e0\u00e1\u00e2\u00e3\u00e4\u00e5\u00e6\u00e7\u00e8\u00e9\u00ea\u00eb\u00ec\u00ed\u00ee\u00ef" +
		"\u00f0\u00f1\u00f2\u00f3\u00f4\u00f5\u00f6\u00f7\u00f8\u00f9\u00fa\u00fb\u00fc\u00fd\u00fe\u00ff"
	macRoman = "\u00c4\u00c5\u00c7\u00c9\u00d1\u00d6\u00dc\u00e1\u00e0\u00e2\u00e4\u00e3\u00e5\u00e7\u00e9\u00e8" +
		"\u00ea\u00eb\u00ed\u00ec\u00ee\u00ef\u00f1\u00f3\u00f2\u00f4\u00f6\u00f5\u00fa\u00f9\u00fb\u00fc" +
		"\u2020\u00b0\u00a2\u00a3\u00a7\u2022\u00b6\u00df\u00ae\u00a9\u2122\u00b4\u00a8\u2260\u00c6\u00d8" +
		"\u221e\u00b1\u2264\u2265\u00a5\u00b5\u2202\u2211\u220f\u03c0\u222b\u00aa\u00ba\u03a9\u00e6\u00f8" +
		"\u00bf\u00a1\u00ac\u221a\u0192\u2248\u2206\u00ab\u00bb\u2026\u00a0\u00c0\u00c3\u00d5\u0152\u0153" +
		"\u2013\u2014\u201c\u201d\u2018\u2019\u00f7\u25ca\u00ff\u0178\u2044\u20ac\u2039\u203a\ufb01\ufb02" +
		"\u2021\u00b7\u201a\u201e\u2030\u00c2\u00ca\u00c1\u00cb\u00c8\u00cd\u00ce\u00cf\u00cc\u00d3\u00d4" +
		"\uf8ff\u00d2\u00da\u00db\u00d9\u0131\u02c6\u02dc\u00af\u02d8\u02d9\u02da\u00b8\u02dd\u02db\u02c7"
)

var standard = map[int]string{
	167: "\u00a7", 169: "'", 170: "\u201c", 171: "\u00ab", 174: "fi", 175: "fl", 177: "\u2013",
	178: "\u2020", 179: "\u2021", 180: "\u00b7", 182: "\u00b6", 183: "\u2022", 184: "\u201a", 185: "\u201e",
	186: "\u201d", 187: "\u00bb", 188: "\u2026", 189: "\u2030", 208: "\u2014", 225: "\u00c6", 233: "\u00d8",
	234: "\u0152", 241: "\u00e6", 249: "\u00f8", 250: "\u0153", 251: "\u00df",
}

// texFont reports whether this is a Computer Modern font, which LaTeX uses
// with an encoding of its own.
func texFont(name string) bool {
	if _, after, cut := strings.Cut(name, "+"); cut {
		name = after
	}
	return strings.HasPrefix(name, "CM") && !strings.HasPrefix(name, "CMU")
}

var texChars = map[int]string{
	11: "ff", 12: "fi", 13: "fl", 14: "ffi", 15: "ffl", 34: "\u201d", 39: "\u2019", 92: "\u201c",
	96: "\u2018", 123: "\u2013", 124: "\u2014",
}

// glyphText is the text of a glyph name, such as "quotedblleft".
func glyphText(name string) string {
	name, _, _ = strings.Cut(name, ".")
	if len([]rune(name)) == 1 {
		return name
	}
	if text, known := glyphNames[name]; known {
		return text
	}
	if digits, cut := strings.CutPrefix(name, "uni"); cut && len(digits) >= 4 {
		return fromUTF16(unhex([]byte(digits)))
	}
	if digits, cut := strings.CutPrefix(name, "u"); cut && len(digits) >= 4 {
		if n, err := strconv.ParseUint(digits, 16, 32); err == nil {
			return string(rune(n))
		}
	}
	return ""
}

var glyphNames = map[string]string{
	"space": " ", "exclam": "!", "quotedbl": "\"", "numbersign": "#", "dollar": "$", "percent": "%",
	"ampersand": "&", "quotesingle": "'", "parenleft": "(", "parenright": ")", "asterisk": "*",
	"plus": "+", "comma": ",", "hyphen": "-", "period": ".", "slash": "/", "zero": "0", "one": "1",
	"two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8",
	"nine": "9", "colon": ":", "semicolon": ";", "less": "<", "equal": "=", "greater": ">",
	"question": "?", "at": "@", "bracketleft": "[", "backslash": "\\", "bracketright": "]",
	"asciicircum": "^", "underscore": "_", "grave": "`", "braceleft": "{", "bar": "|",
	"braceright": "}", "asciitilde": "~", "quoteleft": "\u2018", "quoteright": "\u2019",
	"quotedblleft": "\u201c", "quotedblright": "\u201d", "quotesinglbase": "\u201a", "quotedblbase": "\u201e",
	"endash": "\u2013", "emdash": "\u2014", "bullet": "\u2022", "ellipsis": "\u2026", "dagger": "\u2020",
	"daggerdbl": "\u2021", "section": "\u00a7", "paragraph": "\u00b6", "copyright": "\u00a9",
	"registered": "\u00ae", "trademark": "\u2122", "degree": "\u00b0", "periodcentered": "\u00b7",
	"nbspace": "\u00a0", "minus": "\u2212", "multiply": "\u00d7", "divide": "\u00f7", "plusminus": "\u00b1",
	"ff": "ff", "fi": "fi", "fl": "fl", "ffi": "ffi", "ffl": "ffl", "f_f": "ff", "f_i": "fi", "f_l": "fl",
	"dotlessi": "\u0131", "germandbls": "\u00df", "ae": "\u00e6", "AE": "\u00c6", "oe": "\u0153", "OE": "\u0152",
	"oslash": "\u00f8", "Oslash": "\u00d8", "aring": "\u00e5", "Aring": "\u00c5", "ccedilla": "\u00e7",
	"Ccedilla": "\u00c7", "ntilde": "\u00f1", "Ntilde": "\u00d1", "atilde": "\u00e3", "otilde": "\u00f5",
	"agrave": "\u00e0", "aacute": "\u00e1", "acircumflex": "\u00e2", "adieresis": "\u00e4",
	"egrave": "\u00e8", "eacute": "\u00e9", "ecircumflex": "\u00ea", "edieresis": "\u00eb",
	"igrave": "\u00ec", "iacute": "\u00ed", "icircumflex": "\u00ee", "idieresis": "\u00ef",
	"ograve": "\u00f2", "oacute": "\u00f3", "ocircumflex": "\u00f4", "odieresis": "\u00f6",
	"ugrave": "\u00f9", "uacute": "\u00fa", "ucircumflex": "\u00fb", "udieresis": "\u00fc",
	"Eacute": "\u00c9", "Adieresis": "\u00c4", "Odieresis": "\u00d6", "Udieresis": "\u00dc",
	"scaron": "\u0161", "Scaron": "\u0160", "zcaron": "\u017e", "Zcaron": "\u017d", "euro": "\u20ac",
	"Euro": "\u20ac", "arrowright": "\u2192", "arrowleft": "\u2190", "lessequal": "\u2264", "greaterequal": "\u2265",
}
