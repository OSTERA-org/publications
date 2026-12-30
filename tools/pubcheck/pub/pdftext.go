// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"compress/zlib"
	"crypto/sha512"
	"encoding/ascii85"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// A small PDF reader, so that the text of a PDF can be checked without
// installing anything. It reads what Google Docs, Word, LaTeX, and
// LibreOffice write: objects, object streams, page content, and the
// character maps of fonts. It does not read encrypted PDFs, or scanned
// pages, which have no text.

type (
	pdfName string
	pdfRef  int
	pdfDict map[string]any
	pdfRaw  []byte // a string
	pdfOp   string // an operator, or another bare word
)

type pdfStream struct {
	dict pdfDict
	raw  []byte
}

// pdfFile is a PDF with every object read.
type pdfFile struct {
	objects map[int]any
	trailer pdfDict
}

// ------------------------------------------------------------------------
// Objects
// ------------------------------------------------------------------------

type pdfLexer struct {
	data []byte
	pos  int
}

func isPDFSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isPDFDelimiter(c byte) bool { return bytes.IndexByte([]byte("()<>[]{}/%"), c) >= 0 }

func (l *pdfLexer) skipSpace() {
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		if c == '%' {
			for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
				l.pos++
			}
		} else if !isPDFSpace(c) {
			return
		} else {
			l.pos++
		}
	}
}

// pdfEnd is returned by next for the end of the data, or of an array or a
// dictionary.
type pdfEnd string

// next reads one object, or an operator. With refs, it reads "5 0 R" as a
// reference. depth limits nested arrays and dictionaries.
func (l *pdfLexer) next(refs bool, depth int) any {
	l.skipSpace()
	if l.pos >= len(l.data) || depth > 100 {
		l.pos = len(l.data)
		return pdfEnd("")
	}
	c := l.data[l.pos]
	switch {
	case c == '/':
		start := l.pos + 1
		for l.pos++; l.pos < len(l.data) && !isPDFSpace(l.data[l.pos]) && !isPDFDelimiter(l.data[l.pos]); l.pos++ {
		}
		return pdfName(unescapeName(string(l.data[start:l.pos])))
	case c == '(':
		return l.literal()
	case c == '<' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '<':
		l.pos += 2
		d := pdfDict{}
		for {
			k := l.next(refs, depth+1)
			if _, end := k.(pdfEnd); end {
				return d
			}
			v := l.next(refs, depth+1)
			if _, end := v.(pdfEnd); end {
				return d
			}
			if name, isName := k.(pdfName); isName {
				d[string(name)] = v
			}
		}
	case c == '<':
		end := bytes.IndexByte(l.data[l.pos:], '>')
		if end < 0 {
			l.pos = len(l.data)
			return pdfEnd("")
		}
		digits := l.data[l.pos+1 : l.pos+end]
		l.pos += end + 1
		return pdfRaw(unhex(digits))
	case c == '>' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '>':
		l.pos += 2
		return pdfEnd(">>")
	case c == '[':
		l.pos++
		list := []any{}
		for {
			v := l.next(refs, depth+1)
			if _, end := v.(pdfEnd); end {
				return list
			}
			list = append(list, v)
		}
	case c == ']':
		l.pos++
		return pdfEnd("]")
	case isPDFDelimiter(c):
		l.pos++
		return pdfOp(string(c))
	}
	start := l.pos
	for l.pos < len(l.data) && !isPDFSpace(l.data[l.pos]) && !isPDFDelimiter(l.data[l.pos]) {
		l.pos++
	}
	word := string(l.data[start:l.pos])
	if n, err := strconv.ParseFloat(word, 64); err == nil && !strings.ContainsAny(word, "nNxXpP_") {
		if refs {
			if m := pdfRefRE.FindSubmatch(l.data[l.pos:min(len(l.data), l.pos+24)]); m != nil {
				l.pos += len(m[1])
				return pdfRef(int(n))
			}
		}
		return n
	}
	switch word {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	return pdfOp(word)
}

var pdfRefRE = regexp.MustCompile(`^(\s+[0-9]+\s+R)(?:[\s/<>\[\]()%]|$)`)

func unescapeName(s string) string {
	if !strings.Contains(s, "#") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unhex(digits []byte) []byte {
	var out []byte
	high, half := byte(0), false
	for _, c := range digits {
		var n byte
		switch {
		case c >= '0' && c <= '9':
			n = c - '0'
		case c >= 'a' && c <= 'f':
			n = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			n = c - 'A' + 10
		default:
			continue
		}
		if half {
			out = append(out, high<<4|n)
		}
		high, half = n, !half
	}
	if half {
		out = append(out, high<<4)
	}
	return out
}

// literal reads a (string).
func (l *pdfLexer) literal() pdfRaw {
	var raw []byte
	depth := 1
	for l.pos++; l.pos < len(l.data); l.pos++ {
		c := l.data[l.pos]
		switch c {
		case '\\':
			l.pos++
			if l.pos >= len(l.data) {
				return raw
			}
			switch e := l.data[l.pos]; {
			case e >= '0' && e <= '7':
				n, digits := 0, 0
				for ; digits < 3 && l.pos < len(l.data) && l.data[l.pos] >= '0' && l.data[l.pos] <= '7'; digits++ {
					n = n*8 + int(l.data[l.pos]-'0')
					l.pos++
				}
				l.pos--
				raw = append(raw, byte(n))
			case e == 'n':
				raw = append(raw, '\n')
			case e == 'r':
				raw = append(raw, '\r')
			case e == 't':
				raw = append(raw, '\t')
			case e == 'b':
				raw = append(raw, '\b')
			case e == 'f':
				raw = append(raw, '\f')
			case e == '\r':
				if l.pos+1 < len(l.data) && l.data[l.pos+1] == '\n' {
					l.pos++
				}
			case e == '\n':
			default:
				raw = append(raw, e)
			}
		case '(':
			depth++
			raw = append(raw, c)
		case ')':
			if depth--; depth == 0 {
				l.pos++
				return raw
			}
			raw = append(raw, c)
		default:
			raw = append(raw, c)
		}
	}
	return raw
}

var pdfObjRE = regexp.MustCompile(`([0-9]+)[ \t\r\n]+[0-9]+[ \t\r\n]+obj\b`)

// errEncrypted is for a PDF with a password or restrictions.
var errEncrypted = errors.New("it is encrypted, so it has a password or restrictions")

// readPDF reads every object of a PDF. It looks for the objects themselves
// and not for the index at the end, so a PDF that was edited, or that has
// a wrong index, can be read too. When an object is there more than once,
// the last one counts.
func readPDF(data []byte) (*pdfFile, error) {
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		return nil, errors.New("it is not a PDF")
	}
	f := &pdfFile{objects: map[int]any{}, trailer: pdfDict{}}
	keep := func(d pdfDict) {
		for _, k := range []string{"Root", "Info", "Encrypt"} {
			if v, has := d[k]; has {
				f.trailer[k] = v
			}
		}
	}
	for pos := 0; pos < len(data); {
		loc := pdfObjRE.FindSubmatchIndex(data[pos:])
		end := len(data)
		if loc != nil {
			end = pos + loc[0]
		}
		if t := bytes.LastIndex(data[pos:end], []byte("trailer")); t >= 0 {
			l := &pdfLexer{data: data[:end], pos: pos + t + len("trailer")}
			if d, isDict := l.next(true, 0).(pdfDict); isDict {
				keep(d)
			}
		}
		if loc == nil {
			break
		}
		number, _ := strconv.Atoi(string(data[pos+loc[2] : pos+loc[3]]))
		l := &pdfLexer{data: data, pos: pos + loc[1]}
		value := l.next(true, 0)
		pos = max(l.pos, pos+loc[1])
		d, isDict := value.(pdfDict)
		if l.skipSpace(); !isDict || !bytes.HasPrefix(data[l.pos:], []byte("stream")) {
			f.objects[number] = value
			continue
		}
		start := l.pos + len("stream")
		if bytes.HasPrefix(data[start:], []byte("\r\n")) {
			start += 2
		} else if start < len(data) && (data[start] == '\n' || data[start] == '\r') {
			start++
		}
		stop := -1
		if n, isNumber := d["Length"].(float64); isNumber && n >= 0 && start+int(n) <= len(data) {
			after := data[start+int(n):]
			if bytes.HasPrefix(bytes.TrimLeft(after[:min(len(after), 20)], "\r\n \t"), []byte("endstream")) {
				stop = start + int(n)
			}
		}
		if stop < 0 {
			n := bytes.Index(data[start:], []byte("endstream"))
			if n < 0 {
				break
			}
			stop = start + n
		}
		pos = stop
		s := pdfStream{dict: d, raw: data[start:stop]}
		f.objects[number] = s
		switch d["Type"] {
		case pdfName("XRef"):
			keep(d)
		case pdfName("ObjStm"):
			f.readObjectStream(s)
		}
	}
	if f.trailer["Encrypt"] != nil {
		return nil, errEncrypted
	}
	return f, nil
}

func (f *pdfFile) readObjectStream(s pdfStream) {
	body, err := f.decode(s)
	first, _ := s.dict["First"].(float64)
	if err != nil || int(first) > len(body) || first < 0 {
		return
	}
	index := strings.Fields(string(body[:int(first)]))
	for i := 0; i+1 < len(index); i += 2 {
		number, err1 := strconv.Atoi(index[i])
		at, err2 := strconv.Atoi(index[i+1])
		if err1 != nil || err2 != nil || at < 0 || int(first)+at > len(body) {
			continue
		}
		l := &pdfLexer{data: body, pos: int(first) + at}
		f.objects[number] = l.next(true, 0)
	}
}

// get follows references.
func (f *pdfFile) get(v any) any {
	for i := 0; i < 20; i++ {
		r, isRef := v.(pdfRef)
		if !isRef {
			return v
		}
		v = f.objects[int(r)]
	}
	return nil
}

func (f *pdfFile) dict(v any) pdfDict {
	switch x := f.get(v).(type) {
	case pdfDict:
		return x
	case pdfStream:
		return x.dict
	}
	return nil
}

func (f *pdfFile) list(v any) []any {
	l, _ := f.get(v).([]any)
	return l
}

func (f *pdfFile) number(v any, otherwise float64) float64 {
	if n, isNumber := f.get(v).(float64); isNumber {
		return n
	}
	return otherwise
}

// decode returns the content of a stream.
func (f *pdfFile) decode(s pdfStream) ([]byte, error) {
	filters, isList := f.get(s.dict["Filter"]).([]any)
	if !isList && s.dict["Filter"] != nil {
		filters = []any{s.dict["Filter"]}
	}
	parms, isList := f.get(s.dict["DecodeParms"]).([]any)
	if !isList {
		parms = []any{s.dict["DecodeParms"]}
	}
	data := s.raw
	for i, filter := range filters {
		switch name, _ := f.get(filter).(pdfName); name {
		case "FlateDecode", "Fl":
			r, err := zlib.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			// What was read before an error at the end is still good.
			out, err := io.ReadAll(io.LimitReader(r, 1<<26))
			if err != nil && len(out) == 0 {
				return nil, err
			}
			data = out
			if i < len(parms) {
				if p := f.dict(parms[i]); f.number(p["Predictor"], 1) >= 10 {
					data = unpredict(data, int(f.number(p["Colors"], 1)*f.number(p["BitsPerComponent"], 8)*f.number(p["Columns"], 1)+7)/8, max(1, int(f.number(p["Colors"], 1)*f.number(p["BitsPerComponent"], 8))/8))
				}
			}
		case "ASCIIHexDecode", "AHx":
			data = unhex(data)
		case "ASCII85Decode", "A85":
			text := bytes.TrimSpace(data)
			text = bytes.TrimSuffix(bytes.TrimPrefix(text, []byte("<~")), []byte("~>"))
			out, err := io.ReadAll(ascii85.NewDecoder(bytes.NewReader(text)))
			if err != nil {
				return nil, err
			}
			data = out
		default:
			return nil, fmt.Errorf("it uses the filter %s", name)
		}
	}
	return data, nil
}

// unpredict undoes the PNG predictors.
func unpredict(data []byte, width, step int) []byte {
	if width <= 0 || width > 1<<16 { // wider than any table of a PDF
		return data
	}
	var out []byte
	before := make([]byte, width)
	for len(data) > width {
		row := append([]byte{}, data[1:width+1]...)
		for i := range row {
			var left, corner byte
			if i >= step {
				left, corner = row[i-step], before[i-step]
			}
			switch data[0] {
			case 1:
				row[i] += left
			case 2:
				row[i] += before[i]
			case 3:
				row[i] += byte((int(left) + int(before[i])) / 2)
			case 4:
				p := int(left) + int(before[i]) - int(corner)
				a, b, c := math.Abs(float64(p-int(left))), math.Abs(float64(p-int(before[i]))), math.Abs(float64(p-int(corner)))
				if a <= b && a <= c {
					row[i] += left
				} else if b <= c {
					row[i] += before[i]
				} else {
					row[i] += corner
				}
			}
		}
		out = append(out, row...)
		before, data = row, data[width+1:]
	}
	return out
}

// pdfTextString decodes a string outside of the pages, such as a title.
func pdfTextString(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		return fromUTF16(raw[2:])
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		return string(raw[3:])
	}
	var b strings.Builder
	for _, c := range raw {
		b.WriteRune(rune(c))
	}
	return b.String()
}

func fromUTF16(raw []byte) string {
	var units []uint16
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
	}
	return string(utf16.Decode(units))
}

// ------------------------------------------------------------------------
// Pages
// ------------------------------------------------------------------------

type pdfPage struct{ dict, resources pdfDict }

func (f *pdfFile) pages() []pdfPage {
	var list []pdfPage
	seen := map[any]bool{}
	var walk func(v any, resources pdfDict, depth int)
	walk = func(v any, resources pdfDict, depth int) {
		if r, isRef := v.(pdfRef); isRef {
			if seen[r] {
				return
			}
			seen[r] = true
		}
		d := f.dict(v)
		if d == nil || depth > 50 {
			return
		}
		if r := f.dict(d["Resources"]); r != nil {
			resources = r
		}
		if kids := f.list(d["Kids"]); kids != nil {
			for _, k := range kids {
				walk(k, resources, depth+1)
			}
			return
		}
		list = append(list, pdfPage{d, resources})
	}
	walk(f.dict(f.trailer["Root"])["Pages"], nil, 0)
	return list
}

// matrix is [a b c d e f].
type matrix [6]float64

func (m matrix) times(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// glyph is a piece of text at a place on the page.
type glyph struct {
	text      string
	x, end, y float64
	size      float64
	order     int
	rotated   bool
}

type textState struct {
	font                             *pdfFont
	size, spacing, word, scale, lead float64
	rise                             float64
}

type pageReader struct {
	f      *pdfFile
	fonts  map[any]*pdfFont
	glyphs []glyph
	forms  int
}

func (r *pageReader) run(content []byte, resources pdfDict, ctm matrix, depth int) {
	if r.forms++; depth > 10 || r.forms > 5000 {
		return
	}
	type saved struct {
		ctm matrix
		ts  textState
	}
	ts := textState{scale: 1}
	var stack []saved
	var args []any
	var tm, line matrix
	number := func(i int) float64 {
		if i < len(args) {
			n, _ := args[i].(float64)
			return n
		}
		return 0
	}
	sixth := func() matrix {
		return matrix{number(0), number(1), number(2), number(3), number(4), number(5)}
	}
	move := func(x, y float64) {
		line = matrix{1, 0, 0, 1, x, y}.times(line)
		tm = line
	}
	show := func(raw pdfRaw) {
		if ts.font == nil {
			return
		}
		for _, c := range ts.font.decode(raw) {
			at := matrix{ts.size * ts.scale, 0, 0, ts.size, 0, ts.rise}.times(tm).times(ctm)
			advance := (c.width/1000*ts.size + ts.spacing)
			if c.space {
				advance += ts.word
			}
			end := matrix{1, 0, 0, 1, c.width / 1000 * ts.size * ts.scale, 0}.times(tm).times(ctm)
			size := math.Hypot(at[2], at[3])
			g := glyph{text: c.text, x: at[4], end: end[4], y: at[5], size: size, order: len(r.glyphs)}
			if math.Abs(at[1]) > 0.1*size {
				g.rotated = true
			}
			g.text = ligatures.Replace(g.text)
			// A page is never larger than this, but a damaged file can say so.
			const far = 20000
			if c.text != "" && size > 0 && math.Abs(g.x) < far && math.Abs(g.y) < far && math.Abs(g.end) < far && len(r.glyphs) < 1<<20 {
				r.glyphs = append(r.glyphs, g)
			}
			tm = matrix{1, 0, 0, 1, advance * ts.scale, 0}.times(tm)
		}
	}
	l := &pdfLexer{data: content}
	for l.pos < len(content) {
		v := l.next(false, 0)
		op, isOp := v.(pdfOp)
		if !isOp {
			if _, end := v.(pdfEnd); !end && len(args) < 100 {
				args = append(args, v)
			}
			continue
		}
		switch op {
		case "q":
			stack = append(stack, saved{ctm, ts})
		case "Q":
			if n := len(stack); n > 0 {
				ctm, ts = stack[n-1].ctm, stack[n-1].ts
				stack = stack[:n-1]
			}
		case "cm":
			ctm = sixth().times(ctm)
		case "BT":
			tm = matrix{1, 0, 0, 1, 0, 0}
			line = tm
		case "Tf":
			if len(args) >= 2 {
				name, _ := args[0].(pdfName)
				ts.font = r.font(r.f.dict(resources["Font"])[string(name)])
				ts.size = number(1)
			}
		case "Tc":
			ts.spacing = number(0)
		case "Tw":
			ts.word = number(0)
		case "Tz":
			ts.scale = number(0) / 100
		case "TL":
			ts.lead = number(0)
		case "Ts":
			ts.rise = number(0)
		case "Td":
			move(number(0), number(1))
		case "TD":
			ts.lead = -number(1)
			move(number(0), number(1))
		case "Tm":
			line = sixth()
			tm = line
		case "T*":
			move(0, -ts.lead)
		case "Tj", "'", "\"":
			if op == "\"" {
				ts.word, ts.spacing = number(0), number(1)
			}
			if op != "Tj" {
				move(0, -ts.lead)
			}
			if n := len(args); n > 0 {
				if raw, isString := args[n-1].(pdfRaw); isString {
					show(raw)
				}
			}
		case "TJ":
			if len(args) > 0 {
				list, _ := args[0].([]any)
				for _, x := range list {
					switch x := x.(type) {
					case pdfRaw:
						show(x)
					case float64:
						tm = matrix{1, 0, 0, 1, -x / 1000 * ts.size * ts.scale, 0}.times(tm)
					}
				}
			}
		case "Do":
			if len(args) > 0 {
				name, _ := args[0].(pdfName)
				x, isStream := r.f.get(r.f.dict(resources["XObject"])[string(name)]).(pdfStream)
				if isStream && r.f.get(x.dict["Subtype"]) == pdfName("Form") {
					if body, err := r.f.decode(x); err == nil {
						inner := ctm
						if m := r.f.list(x.dict["Matrix"]); len(m) == 6 {
							var own matrix
							for i := range own {
								own[i] = r.f.number(m[i], 0)
							}
							inner = own.times(ctm)
						}
						res := r.f.dict(x.dict["Resources"])
						if res == nil {
							res = resources
						}
						r.run(body, res, inner, depth+1)
					}
				}
			}
		case "BI": // an image in the page: skip its data
			if end := inlineImageRE.FindIndex(content[l.pos:]); end != nil {
				l.pos += end[1]
			}
		}
		args = args[:0]
	}
}

// ligatures are letters that a font prints as one.
var ligatures = strings.NewReplacer("\ufb00", "ff", "\ufb01", "fi", "\ufb02", "fl", "\ufb03", "ffi", "\ufb04", "ffl", "\ufb05", "st", "\ufb06", "st")

var inlineImageRE = regexp.MustCompile(`(?s)\sID\s.*?\sEI\s`)

// layout puts the text of a page in lines, from top to bottom, with spaces
// where the page has them, so that the columns of a table line up.
func layout(glyphs []glyph) string {
	const unit = 5.0 // points for each character of a line
	var flat, turned []glyph
	for _, g := range glyphs {
		if g.rotated {
			turned = append(turned, g)
		} else {
			flat = append(flat, g)
		}
	}
	sort.SliceStable(flat, func(i, j int) bool { return flat[i].y > flat[j].y })
	var lines [][]glyph
	base := math.Inf(1)
	for _, g := range flat {
		// A line has the glyphs near its first one, so that raised and
		// lowered text stays on it.
		if n := len(lines); n > 0 && base-g.y < 0.35*math.Max(g.size, lines[n-1][0].size) {
			lines[n-1] = append(lines[n-1], g)
			continue
		}
		lines = append(lines, []glyph{g})
		base = g.y
	}
	var b strings.Builder
	last := 0.0
	for _, line := range lines {
		sort.SliceStable(line, func(i, j int) bool { return line[i].x < line[j].x })
		var row []rune
		end := math.Inf(-1)
		var before glyph
		for _, g := range line {
			if g.text == before.text && g.x-before.x < 0.1*g.size && strings.TrimSpace(g.text) != "" && math.Abs(g.end-g.x) > 0.2*g.size {
				continue // printed twice, to look bold
			}
			text := []rune(g.text)
			if strings.TrimSpace(g.text) == "" {
				continue // spaces come from the places of the other text
			}
			gap := g.x - end
			switch column := int(math.Round(g.x / unit)); {
			case len(row) == 0 || gap > 1.2*g.size:
				if len(row) > 0 {
					row = append(row, ' ', ' ')
				}
				for len(row) < column && len(row) < 1000 {
					row = append(row, ' ')
				}
			case gap > 0.15*g.size:
				row = append(row, ' ')
			}
			row = append(row, text...)
			end, before = math.Max(end, g.end), g
		}
		if strings.TrimSpace(string(row)) == "" {
			continue
		}
		if b.Len() > 0 && last-line[0].y > 1.9*line[0].size {
			b.WriteString("\n")
		}
		last = line[0].y
		b.WriteString(strings.TrimRight(string(row), " ") + "\n")
	}
	// Turned text, such as a watermark, goes last, in its own order.
	if len(turned) > 0 {
		b.WriteString("\n")
		for _, g := range turned {
			b.WriteString(g.text)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// textOfPages returns the text of each page, and its shape, which changes
// when text is moved or gets another size.
func (f *pdfFile) textOfPages() (list, shapes []string, err error) {
	pages := f.pages()
	if len(pages) == 0 {
		return nil, nil, errors.New("no pages were found")
	}
	fonts := map[any]*pdfFont{}
	some := false
	for _, p := range pages {
		var content []byte
		parts := f.list(p.dict["Contents"])
		if parts == nil {
			parts = []any{p.dict["Contents"]}
		}
		for _, x := range parts {
			if s, isStream := f.get(x).(pdfStream); isStream {
				body, err := f.decode(s)
				if err != nil {
					return nil, nil, err
				}
				content = append(append(content, body...), '\n')
			}
		}
		r := &pageReader{f: f, fonts: fonts}
		r.run(content, p.resources, matrix{1, 0, 0, 1, 0, 0}, 0)
		some = some || len(r.glyphs) > 0
		list = append(list, layout(r.glyphs))
		shape := sha512.New()
		for _, g := range r.glyphs {
			if strings.TrimSpace(g.text) != "" {
				fmt.Fprintf(shape, "%s %.0f %.0f %.0f\n", g.text, g.x, g.y, g.size)
			}
		}
		shapes = append(shapes, fmt.Sprintf("%x", shape.Sum(nil)))
	}
	if !some {
		return nil, nil, errors.New("the pages have no text, as in a scanned document")
	}
	return list, shapes, nil
}

// ------------------------------------------------------------------------
// Everything the checks need
// ------------------------------------------------------------------------

// pdfFacts is what the checks need to know about a PDF.
type pdfFacts struct {
	title string   // the title inside the PDF
	pages []string // the text of each page
	links []string // the addresses of its links
	notes []string // the kinds of comments and marks left in it

	// To compare it with another PDF: where the text of each page is, and
	// the sum of each picture.
	shapes, images []string
}

// inspectPDF reads a PDF. The title is there even when the pages cannot be
// read.
func inspectPDF(data []byte) (facts pdfFacts, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("it has something this tool cannot read (%v)", r)
		}
	}()
	f, err := readPDF(data)
	if err != nil {
		return facts, err
	}
	if raw, isString := f.get(f.dict(f.trailer["Info"])["Title"]).(pdfRaw); isString {
		facts.title = strings.TrimSpace(pdfTextString(raw))
	}
	seen := map[string]bool{}
	for _, p := range f.pages() {
		for _, a := range f.list(p.dict["Annots"]) {
			d := f.dict(a)
			kind, _ := f.get(d["Subtype"]).(pdfName)
			switch kind {
			case "Link":
				if raw, isString := f.get(f.dict(d["A"])["URI"]).(pdfRaw); isString && !seen[string(raw)] {
					seen[string(raw)] = true
					facts.links = append(facts.links, string(raw))
				}
			case "", "Widget", "Popup", "PrinterMark", "TrapNet":
			default:
				if !seen["/"+string(kind)] {
					seen["/"+string(kind)] = true
					facts.notes = append(facts.notes, string(kind))
				}
			}
		}
	}
	for _, v := range f.objects {
		if s, isStream := v.(pdfStream); isStream && f.get(s.dict["Subtype"]) == pdfName("Image") {
			data, err := f.decode(s)
			if err != nil { // a photo, which is compared as it is
				data = s.raw
			}
			facts.images = append(facts.images, fmt.Sprintf("%x", sha512.Sum512(data)))
		}
	}
	facts.pages, facts.shapes, err = f.textOfPages()
	return facts, err
}
