// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The cover page is compared with the record of the document, which is
// metadata.yaml, or the registry.yaml of the work item (see checker.source).

// plain is text without spaces and with simple quotes and dashes, so that
// line breaks and typography make no difference when two are compared. at
// has the position in the original text of each byte.
type plain struct {
	text string
	at   []int
	from string
}

func newPlain(s string) plain {
	p := plain{from: s}
	var b strings.Builder
	for i, r := range s {
		switch r {
		case '\u201c', '\u201d', '\u201e':
			r = '"'
		case '\u2018', '\u2019':
			r = '\''
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2212':
			r = '-'
		case '\u200b', '\u200c', '\u200d', '\ufeff', '\u00ad':
			continue
		}
		if unicode.IsSpace(r) {
			continue
		}
		n, _ := b.WriteString(string(r))
		for ; n > 0; n-- {
			p.at = append(p.at, i)
		}
	}
	p.text = b.String()
	return p
}

// original returns the original text of p.text[i:j], on one line.
func (p plain) original(i, j int) string {
	if i >= j {
		return ""
	}
	end := len(p.from)
	if j < len(p.at) {
		end = p.at[j]
	}
	return strings.Trim(strings.Join(strings.Fields(p.from[p.at[i]:end]), " "), "\u200b ")
}

func squash(s string) string { return newPlain(s).text }

// coverTable splits the text of a PDF at the table on the cover page: what
// is above it, and its value column, from Category to Keywords. The labels
// are left out, because a label can be on any line beside a long value.
//
// The Version row is returned on its own, because it can be in any place,
// and a value as short as 1.0 is also part of other values.
func coverTable(pages []string) (above, values, version string, found bool) {
	if len(pages) > 3 {
		pages = pages[:3]
	}
	var lines []string
	for i, page := range pages {
		l := strings.Split(strings.TrimRight(page, "\n \t"), "\n")
		if n := len(l); i < len(pages)-1 && n > 0 {
			if _, err := strconv.Atoi(strings.TrimSpace(l[n-1])); err == nil {
				l = l[:n-1] // the page number
			}
		}
		lines = append(lines, l...)
	}
	start, column := -1, 0
	for i, l := range lines {
		if loc := categoryRE.FindStringSubmatchIndex(l); loc != nil {
			start, column = i, len([]rune(l[:loc[2]]))
			break
		}
	}
	if start < 0 {
		return "", "", "", false
	}
	var b strings.Builder
	for _, l := range lines[start:] {
		if tableEndRE.MatchString(l) {
			break
		}
		if x := versionRowRE.FindStringSubmatch(l); x != nil && version == "" {
			version = x[1]
			continue
		}
		if noneRE.MatchString(l) {
			continue // the same as an empty cell
		}
		trimmed := strings.TrimLeft(l, " ")
		if len([]rune(l))-len([]rune(trimmed)) >= column-3 {
			b.WriteString(trimmed + "\n")
		} else if parts := columnsRE.FindStringSubmatch(trimmed); parts != nil {
			b.WriteString(parts[1] + "\n")
		}
	}
	return strings.Join(lines[:start], "\n"), b.String(), version, true
}

var (
	categoryRE   = regexp.MustCompile(`^\s*Category\s{2,}(\S.*)$`)
	versionRowRE = regexp.MustCompile(`^\s*(?:Document )?Version\s{2,}(\S.*?)\s*$`)
	noneRE       = regexp.MustCompile(`(?i)^\s*(?:Editors|Supplement To|Updates|Obsoletes)?\s{2,}(?:None|N/A|-)\s*$`)
	tableEndRE   = regexp.MustCompile(`^\s*(?:Document Status|Copyright|Notice)\s*$`)
	columnsRE    = regexp.MustCompile(`^\S+(?: \S+)*\s{2,}(\S.*)$`)
)

// field is one value on the cover page. any is for text that metadata.yaml
// does not have, such as the abstract.
type field struct {
	name, want string
	any        bool
}

// checkCoverPage compares each value on the cover page. The values are
// looked for in the order of the template, and whatever is left between two
// of them is reported, so a value that is wrong, missing, or extra is found.
func checkCoverPage(reg *Registry, m *Metadata, v *Version, at stage, above, values, version string) []finding {
	var bad []finding
	add := func(format string, args ...any) { bad = append(bad, finding{wrong, fmt.Sprintf(format, args...)}) }

	top := squash(above)
	for _, x := range []struct{ name, want string }{
		{"title", m.Title},
		{"document type", reg.Types[v.Type].Name},
		{"version", "Version " + v.Version},
	} {
		if !strings.Contains(strings.ToLower(top), strings.ToLower(squash(x.want))) {
			add("The %s at the top of the cover page is not \"%s\"", x.name, x.want)
		}
	}
	if !versionEnds(top, v.Version) {
		add("The version at the top of the cover page is not exactly \"Version %s\"", v.Version)
	}
	switch {
	case version == "":
		add("The table on the cover page has no Version row. Add one, with: %s", v.Version)
	case version != v.Version:
		add("The version in the table on the cover page is different:\n  PDF:           %s\n  metadata.yaml: %s", version, v.Version)
	}

	wg := m.WorkingGroup
	if x, found := reg.WorkingGroups[wg]; found {
		wg = x.Name
	}
	people := func(list []Person) string {
		var s []string
		for _, x := range list {
			s = append(s, x.Name+", "+x.Affiliation)
		}
		return strings.Join(s, " ")
	}
	refs := func(list []ExternalRef) string {
		var s []string
		for _, r := range list {
			s = append(s, r.ID)
		}
		return strings.Join(s, ", ")
	}
	supplement := ""
	if m.Supplements != nil {
		supplement = fmt.Sprintf("%04d", *m.Supplements)
	}
	category := field{name: "category", any: true}
	if reg.Types[v.Type].Track == "standards" {
		category = field{name: "category", want: "Standards Track"}
	}
	// A draft can be without a number, and its date does not matter yet.
	number := field{name: "document number", want: identifier(v.Type, m.Number)}
	if m.Number == 0 {
		number = field{name: "document number", any: true}
	}
	date := field{name: "publication date", want: v.Published}
	if at == draftStage {
		date = field{name: "publication date", any: true}
	}
	fields := []field{
		category,
		number,
		date,
		{name: "working group", want: wg},
		{name: "authors", want: people(v.Authors)},
		{name: "editors", want: people(v.Editors)},
		{name: "parent document", want: supplement, any: supplement != ""},
		{name: "updated documents", want: refs(m.Updates)},
		{name: "obsoleted documents", want: refs(m.Obsoletes)},
		{name: "citation", want: v.Citation},
		{name: "abstract", any: true},
		{name: "keywords", want: strings.Join(m.Keywords, ", ")},
	}

	// Go through the ones that are right, and report what is between them.
	p := newPlain(values)
	pos := 0
	var pending []field // wrong or empty, since the last one that is right
	report := func(until int) {
		rest := p.original(pos, until)
		var different []field
		var empty []string
		unknown := false // text that metadata.yaml does not have belongs here
		for _, f := range pending {
			switch {
			case f.want != "":
				different = append(different, f)
			case f.any:
				unknown = true
			default:
				empty = append(empty, f.name)
			}
		}
		if long := []rune(rest); len(long) > 400 || unknown && len(long) > 200 {
			rest = string(long[:200]) + " ..."
		}
		switch {
		case len(different) > 0:
			for _, f := range different {
				if rest == "" {
					add("The %s %s not on the cover page:\n  metadata.yaml: %s", f.name, isOrAre(f.name), f.want)
				} else {
					add("The %s %s different:\n  PDF:           %s\n  metadata.yaml: %s", f.name, isOrAre(f.name), rest, f.want)
				}
			}
		case unknown:
		case rest != "" && len(empty) > 0:
			add("The cover page has something that metadata.yaml does not have\n(%s):\n  PDF:           %s", strings.Join(empty, ", "), rest)
		case rest != "":
			add("The cover page has something that metadata.yaml does not have:\n  PDF:           %s", rest)
		}
	}
	for i, at := range placeFields(p.text, fields) {
		f := fields[i]
		if at < 0 {
			pending = append(pending, f)
			continue
		}
		if !f.any {
			report(at)
			pending = nil
		} else {
			pending = []field{{any: true}} // the text around it is not known
		}
		pos = at + len(squash(f.want))
	}
	report(len(p.text))
	return bad
}

// placeFields finds each field in text, in order, and returns where it is,
// or -1. A short value can be in the text more than once, such as the
// document number, which is in the citation too. So of all the ways to
// place the fields in order, it takes the one that covers the most text.
func placeFields(text string, fields []field) []int {
	type place struct{ score, field, at, next int }
	// best[i] are the places of field i, each with the best way to go on.
	best := make([][]place, len(fields)+1)
	var pick func(from, start int) (score, field, index int)
	pick = func(from, start int) (score, field, index int) {
		field = -1
		for i := from; i < len(fields); i++ {
			for k, x := range best[i] {
				if x.at >= start && x.score > score {
					score, field, index = x.score, i, k
				}
			}
		}
		return score, field, index
	}
	for i := len(fields) - 1; i >= 0; i-- {
		want := squash(fields[i].want)
		if want == "" {
			continue
		}
		for from := 0; ; {
			at := strings.Index(text[from:], want)
			if at < 0 {
				break
			}
			at += from
			score, field, index := pick(i+1, at+len(want))
			best[i] = append(best[i], place{score + len(want), field, at, index})
			from = at + 1
		}
	}
	places := make([]int, len(fields))
	for i := range places {
		places[i] = -1
	}
	_, i, k := pick(0, 0)
	for i >= 0 {
		x := best[i][k]
		places[i] = x.at
		i, k = x.field, x.next
	}
	return places
}

// versionEnds reports whether the text has this version and not a longer
// one, such as 1.0.1 for 1.0.
func versionEnds(text, version string) bool {
	return regexp.MustCompile(`(?i)version`+regexp.QuoteMeta(version)+`(?:$|[^0-9.]|\.[^0-9])`).MatchString(text) ||
		!strings.Contains(strings.ToLower(text), "version"+version)
}

func isOrAre(name string) string {
	if strings.HasSuffix(name, "s") {
		return "are"
	}
	return "is"
}
