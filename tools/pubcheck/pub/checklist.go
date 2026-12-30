// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// The checklist is what the Secretariat compares the final PDF with before
// it is published. Its values come from metadata.yaml. What can be checked
// without reading the pages of the PDF is checked, and called out.

// printChecklist writes what the PDF must say, and what looks wrong.
func printChecklist(out io.Writer, reg *Registry, m *Metadata, v *Version, pdf []byte) {
	w := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }
	row := func(label, value string) {
		if value != "" {
			w("  %-18s %s\n", label+":", value)
		}
	}
	refs := func(list []ExternalRef) string {
		var s []string
		for _, r := range list {
			s = append(s, r.ID)
		}
		return strings.Join(s, ", ")
	}
	wg := m.WorkingGroup
	if x, ok := reg.WorkingGroups[wg]; ok {
		wg = x.Name
	}

	w("The front matter of the PDF must say:\n\n")
	row("Title", m.Title)
	row("Document type", reg.Types[v.Type].Name)
	row("Document number", identifier(v.Type, m.Number))
	row("Version", v.Version)
	row("Publication date", v.Published)
	row("Working Group", wg)
	row("Authors", peopleOrEmpty(v.Authors))
	row("Editors", peopleOrEmpty(v.Editors))
	if m.Supplements != nil {
		row("Supplement To", strconv.Itoa(*m.Supplements))
	}
	row("Updates", refs(m.Updates))
	row("Obsoletes", refs(m.Obsoletes))
	row("Keywords", strings.Join(m.Keywords, ", "))
	row("Permanent address", m.CanonicalURL)
	row("Citation", v.Citation)

	year := v.Published
	if len(year) > 4 {
		year = year[:4]
	}
	w("\nAlso look for these in the PDF:\n\n")
	w("  * a draft number or a draft file name, in the headers and footers too\n")
	w("  * the copyright year, which should be %s\n", year)
	w("  * the date and version in the revision history\n")
	w("  * comments, tracked changes, and highlighted text\n")

	w("\nChecked for you:\n\n")
	for _, c := range checkFinal(m, v, pdf) {
		mark := "ok     "
		if !c.ok {
			mark = "CHANGE "
		}
		w("  %s %s\n", mark, c.text)
	}
}

func peopleOrEmpty(list []Person) string {
	if len(list) == 0 {
		return ""
	}
	return people(list)
}

type finding struct {
	ok   bool
	text string
}

// checkFinal checks what can be checked automatically: the title inside the
// PDF, which browsers show on the tab, and whether the citation agrees with
// the number, version, date, and address.
func checkFinal(m *Metadata, v *Version, pdf []byte) []finding {
	var list []finding
	add := func(ok bool, format string, args ...any) {
		list = append(list, finding{ok, fmt.Sprintf(format, args...)})
	}

	id := identifier(v.Type, m.Number)
	want := id + ": " + m.Title
	title, found := pdfTitle(pdf)
	switch {
	case !found:
		add(false, "The title inside the PDF, which browsers show on the tab, is empty or\n          could not be read. It should be like \"%s\"", want)
	case !strings.Contains(strings.ToLower(title), strings.ToLower(m.Title)) && !strings.Contains(strings.ToLower(title), strings.ToLower(id)):
		add(false, "The title inside the PDF, which browsers show on the tab, is\n          \"%s\". It should be like\n          \"%s\"", title, want)
	case strings.Contains(strings.ToLower(title), "draft"):
		add(false, "The title inside the PDF still says draft: \"%s\"", title)
	default:
		add(true, "The title inside the PDF is \"%s\"", title)
	}

	bad := len(list)
	if !strings.Contains(v.Citation, id) {
		add(false, "The citation does not have the document number, %s", id)
	}
	if !regexp.MustCompile(`(?i)ver(?:\.|sion)\s*` + regexp.QuoteMeta(v.Version) + `(?:[^0-9.]|\.[^0-9]|$)`).MatchString(v.Citation) {
		add(false, "The citation does not have the version, ver. %s", v.Version)
	}
	if d := citationDate(v.Citation); d != v.Published {
		if d == "" {
			d = "no date"
		}
		add(false, "The citation has %s, but the publication date is %s", d, v.Published)
	}
	if !strings.Contains(v.Citation, m.CanonicalURL) {
		add(false, "The citation does not have the address, %s", m.CanonicalURL)
	}
	if len(list) == bad {
		add(true, "The citation has the right number, version, date, and address")
	}
	return list
}

// ------------------------------------------------------------------------
// The title inside a PDF
// ------------------------------------------------------------------------

var (
	pdfInfoRE   = regexp.MustCompile(`/Info\s+([0-9]+)\s+[0-9]+\s+R`)
	pdfObjStmRE = regexp.MustCompile(`/Type\s*/ObjStm`)
	pdfTitleRE  = regexp.MustCompile(`/Title\s*([(<])`)
	pdfNRE      = regexp.MustCompile(`/N\s+([0-9]+)`)
	pdfFirstRE  = regexp.MustCompile(`/First\s+([0-9]+)`)
)

// pdfTitle reads the title in the document information of a PDF. It is not
// a complete PDF reader: found is false when there is no title, or when the
// PDF is written in a way it cannot read, such as encrypted.
func pdfTitle(pdf []byte) (title string, found bool) {
	// The last one counts, because an edited PDF adds a new one at the end.
	refs := pdfInfoRE.FindAllSubmatch(pdf, -1)
	if len(refs) == 0 || bytes.Contains(pdf, []byte("/Encrypt ")) {
		return "", false
	}
	object := pdfObject(pdf, string(refs[len(refs)-1][1]))
	loc := pdfTitleRE.FindSubmatchIndex(object)
	if loc == nil {
		return "", false
	}
	title = strings.TrimSpace(pdfString(object[loc[2]:]))
	return title, title != ""
}

// pdfObject returns the text of an object, which is either on its own in
// the file or inside a compressed object stream.
func pdfObject(pdf []byte, number string) []byte {
	starts := regexp.MustCompile(`(?:^|[\r\n ])`+number+`\s+[0-9]+\s+obj\b`).FindAllIndex(pdf, -1)
	if len(starts) > 0 {
		rest := pdf[starts[len(starts)-1][1]:]
		if end := bytes.Index(rest, []byte("endobj")); end >= 0 {
			return rest[:end]
		}
		return nil
	}
	var object []byte
	for _, at := range pdfObjStmRE.FindAllIndex(pdf, -1) {
		from := bytes.LastIndex(pdf[:at[0]], []byte("obj"))
		length := bytes.Index(pdf[at[0]:], []byte("stream"))
		if from < 0 || length < 0 {
			continue
		}
		dict := pdf[from : at[0]+length]
		n, first := pdfNRE.FindSubmatch(dict), pdfFirstRE.FindSubmatch(dict)
		if n == nil || first == nil {
			continue
		}
		reader, err := zlib.NewReader(bytes.NewReader(bytes.TrimLeft(pdf[at[0]+length+len("stream"):], "\r\n")))
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(reader, 1<<26))
		offset, _ := strconv.Atoi(string(first[1]))
		if offset > len(body) {
			continue
		}
		index := strings.Fields(string(body[:offset]))
		for i := 0; i+1 < len(index); i += 2 {
			if index[i] != number {
				continue
			}
			begin, _ := strconv.Atoi(index[i+1])
			end := len(body) - offset
			if i+3 < len(index) {
				end, _ = strconv.Atoi(index[i+3])
			}
			if begin >= 0 && begin <= end && offset+end <= len(body) {
				object = body[offset+begin : offset+end]
			}
		}
	}
	return object
}

// pdfString decodes the string that data starts with: (text) or <hex>.
func pdfString(data []byte) string {
	var raw []byte
	if data[0] == '<' {
		end := bytes.IndexByte(data, '>')
		if end < 0 {
			return ""
		}
		digits := strings.Join(strings.Fields(string(data[1:end])), "")
		if len(digits)%2 == 1 {
			digits += "0"
		}
		raw, _ = hex.DecodeString(digits)
	} else {
		depth := 1
		for i := 1; i < len(data) && depth > 0; i++ {
			c := data[i]
			switch {
			case c == '\\' && i+1 < len(data):
				i++
				switch e := data[i]; {
				case e >= '0' && e <= '7':
					n := 0
					j := i
					for ; j < len(data) && j < i+3 && data[j] >= '0' && data[j] <= '7'; j++ {
						n = n*8 + int(data[j]-'0')
					}
					i = j - 1
					raw = append(raw, byte(n))
				case e == 'n' || e == 'r' || e == 't' || e == 'b' || e == 'f':
					raw = append(raw, ' ')
				case e == '\n' || e == '\r':
				default:
					raw = append(raw, e)
				}
			case c == '(':
				depth++
				raw = append(raw, c)
			case c == ')':
				if depth--; depth > 0 {
					raw = append(raw, c)
				}
			default:
				raw = append(raw, c)
			}
		}
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		var units []uint16
		for i := 2; i+1 < len(raw); i += 2 {
			units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(units))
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
