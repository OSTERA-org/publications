// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// This is the only place that has the checks of a PDF. make prepare, make
// publish, and make check-pdf in this repository use them, and so do the
// make commands of the Working Groups and the checks of their pull
// requests, which download this program (see check.go).
//
// Each check adds what it found: ok when it is right, LOOK when a person
// needs to decide, and CHANGE when it is wrong. Anything marked CHANGE
// stops the publication, so something that is often right in a good
// document must be LOOK.

// A document is checked at one of two stages. A draft does not have
// everything that the final document has.
type stage int

const (
	finalStage stage = iota
	draftStage
)

type checker struct {
	reg   *Registry
	m     *Metadata // the record of the document; without a title, there is none
	v     *Version
	pdf   pdfFacts
	now   time.Time
	stage stage
	draft string // the number of the draft, such as 02, or empty
	// source is the file that has the record: metadata.yaml, or the
	// registry.yaml of the work item.
	source string
	found  []finding
}

// recorded reports whether there is a record to compare the PDF with.
func (c *checker) recorded() bool { return c.m.Title != "" }

// numbered reports whether the document has its number. A final document
// without one is reported once, and not by every check.
func (c *checker) numbered() bool { return c.m.Number > 0 }

func (c *checker) add(s status, format string, args ...any) {
	c.found = append(c.found, finding{s, fmt.Sprintf(format, args...)})
}

// result adds good when nothing was wrong since the check began at from.
func (c *checker) result(from int, format string, args ...any) {
	if len(c.found) == from {
		c.add(ok, format, args...)
	}
}

func checkPDF(reg *Registry, m *Metadata, v *Version, pdf []byte, now time.Time) []finding {
	return (&checker{reg: reg, m: m, v: v, now: now, source: "metadata.yaml"}).run(pdf)
}

func (c *checker) run(pdf []byte) []finding {
	facts, err := inspectPDF(pdf)
	c.pdf = facts
	c.title()
	if c.recorded() {
		c.citation()
	}
	if c.stage == finalStage {
		c.publicationDate()
	}
	if err != nil {
		c.add(wrong, "The pages of the PDF could not be read, so they are not checked:\n%v", err)
		return c.found
	}
	if c.recorded() {
		c.cover()
	}
	c.officialText()
	c.copyright()
	c.documentStatus()
	if c.stage == finalStage {
		c.revisionHistory()
		c.draftNames()
		c.draftWords()
	} else {
		c.draftNumbers()
	}
	c.documentNumbers()
	c.leftovers()
	c.contents()
	c.links()
	c.notes()
	c.blankPages()
	return c.found
}

// ------------------------------------------------------------------------
// Finding text
// ------------------------------------------------------------------------

// match is some text that was found, with where it is.
type match struct {
	page   int
	line   string // the whole line, on one line
	groups []string
}

// find looks for re in every line of every page. The page numbers count
// from the first page of the file, as PDF viewers do.
func (c *checker) find(re *regexp.Regexp) []match {
	var list []match
	for i, page := range c.pdf.pages {
		for _, l := range strings.Split(page, "\n") {
			l = strings.Join(strings.Fields(strings.ReplaceAll(l, "\u200b", "")), " ")
			for _, g := range re.FindAllStringSubmatch(l, -1) {
				list = append(list, match{i + 1, l, g})
			}
		}
	}
	return list
}

// places lists where the matches are, at most five of them.
func places(list []match) string {
	var b strings.Builder
	for i, x := range list {
		if i == 5 {
			fmt.Fprintf(&b, "\n  and %d more", len(list)-i)
			break
		}
		line := []rune(x.line)
		if len(line) > 70 {
			// Keep the part with the match.
			at := len([]rune(x.line[:max(0, strings.Index(x.line, x.groups[0]))]))
			from := max(0, min(at-20, len(line)-70))
			to := min(len(line), from+70)
			if to < len(line) {
				line = append(append([]rune{}, line[:to]...), []rune("...")...)
			}
			if line = line[from:]; from > 0 {
				line = append([]rune("..."), line...)
			}
		}
		fmt.Fprintf(&b, "\n  page %d: %s", x.page, strings.TrimSpace(string(line)))
	}
	return b.String()
}

// ------------------------------------------------------------------------
// The title, the citation, and the dates
// ------------------------------------------------------------------------

func (c *checker) title() {
	id := identifier(c.v.Type, c.m.Number)
	want := id + ": " + c.m.Title
	if !c.recorded() || !c.numbered() {
		want = "OSTERA TS 1000: Title of the Document (TOD)"
	}
	title := c.pdf.title
	lower := strings.ToLower(title)
	switch {
	case c.stage == draftStage && title == "":
		c.add(look, "The title inside the PDF, which browsers show on the tab, is empty")
	case c.stage == draftStage:
		c.add(ok, "The title inside the PDF, which browsers show on the tab, is\n\"%s\"", title)
	case title != "" && !c.recorded():
		c.add(look, "The title inside the PDF, which browsers show on the tab, is\n\"%s\". It should be like\n\"%s\"", title, want)
	case title == "":
		c.add(wrong, "The title inside the PDF, which browsers show on the tab, is empty.\nIt should be like \"%s\"", want)
	case strings.Contains(lower, "draft"), !strings.Contains(lower, strings.ToLower(c.m.Title)) && !strings.Contains(lower, strings.ToLower(id)):
		c.add(wrong, "The title inside the PDF, which browsers show on the tab, is\n\"%s\". It should be like\n\"%s\"", title, want)
	default:
		c.add(ok, "The title inside the PDF is \"%s\"", title)
	}
}

func (c *checker) citation() {
	from := len(c.found)
	id := identifier(c.v.Type, c.m.Number)
	if c.v.Citation == "" {
		c.add(look, "%s has no citation yet, so it is not checked", c.source)
		return
	}
	if c.numbered() && !strings.Contains(c.v.Citation, id) {
		c.add(wrong, "The citation does not have the document number, %s", id)
	}
	if !regexp.MustCompile(`(?i)ver(?:\.|sion)\s*` + regexp.QuoteMeta(c.v.Version) + `(?:[^0-9.]|\.[^0-9]|$)`).MatchString(c.v.Citation) {
		c.add(wrong, "The citation does not have the version, ver. %s", c.v.Version)
	}
	if d := citationDate(c.v.Citation); c.stage == finalStage && d != c.v.Published {
		if d == "" {
			d = "no date"
		}
		c.add(wrong, "The citation has %s, but the publication date is %s", d, c.v.Published)
	}
	if !strings.Contains(c.v.Citation, c.m.CanonicalURL) {
		c.add(wrong, "The citation does not have the address, %s", c.m.CanonicalURL)
	}
	if !strings.Contains(squash(c.v.Citation), squash(c.m.Title)) {
		c.add(wrong, "The citation does not have the title, %s", c.m.Title)
	}
	for _, p := range c.v.Authors {
		names := strings.Fields(p.Name)
		if len(c.v.Authors) <= 6 && len(names) > 0 && !strings.Contains(c.v.Citation, names[len(names)-1]) {
			c.add(wrong, "The citation does not have the author %s", p.Name)
		}
	}
	switch {
	case c.stage == finalStage:
		c.result(from, "The citation has the right title, authors, number, version, date, and address")
	case c.numbered():
		c.result(from, "The citation has the right title, authors, number, version, and address")
	default:
		c.result(from, "The citation has the right title, authors, version, and address")
	}
}

func (c *checker) publicationDate() {
	if today := c.now.Format("2006-01-02"); c.v.Published > today {
		c.add(wrong, "The publication date, %s, is in the future. Today is %s", c.v.Published, today)
	}
}

var copyrightRE = regexp.MustCompile(`(?i)Copyright\s*(?:\x{00a9}|\(c\))?\s*(?:[0-9]{4}\s*[-\x{2013},]\s*)?([0-9]{4})\s+(?:by\s+)?(?:The\s+)?OSTERA`)

// copyright compares every OSTERA copyright line with this year, from the
// clock of the computer.
func (c *checker) copyright() {
	year := strconv.Itoa(c.now.Year())
	list := c.find(copyrightRE)
	if len(list) == 0 {
		c.add(wrong, "There is no copyright line, such as \"Copyright \u00a9 %s OSTERA\"", year)
		return
	}
	var old []match
	for _, x := range list {
		if x.groups[1] != year {
			old = append(old, x)
		}
	}
	if len(old) > 0 && c.stage == draftStage {
		c.add(look, "The copyright year is %s, but this year is %s. It must be this year when the\ndocument is published:%s", old[0].groups[1], year, places(old))
		return
	}
	if len(old) > 0 {
		c.add(wrong, "The copyright year is %s, but this year is %s:%s", old[0].groups[1], year, places(old))
		return
	}
	c.add(ok, "The copyright year is %s, which is this year", year)
}

var revisionRE = regexp.MustCompile(`^\s*(?:[0-9A-Z.]+\s+)?Revision History\s*$`)

func (c *checker) revisionHistory() {
	// The last heading is the section itself. In the table of contents, it
	// has a page number after it.
	for i := len(c.pdf.pages) - 1; i >= 0; i-- {
		lines := strings.Split(strings.ReplaceAll(c.pdf.pages[i], "\u200b", ""), "\n")
		for k := len(lines) - 1; k >= 0; k-- {
			if !revisionRE.MatchString(lines[k]) {
				continue
			}
			section := strings.Join(lines[k:], "\n")
			if i+1 < len(c.pdf.pages) {
				section += "\n" + c.pdf.pages[i+1]
			}
			if strings.Contains(squash(section), c.v.Published) {
				c.add(ok, "The revision history has the publication date, %s", c.v.Published)
			} else {
				c.add(wrong, "The revision history, on page %d, does not have the publication date, %s", i+1, c.v.Published)
			}
			return
		}
	}
	c.add(look, "No section called Revision History was found")
}

// ------------------------------------------------------------------------
// The front pages
// ------------------------------------------------------------------------

func (c *checker) cover() {
	above, values, version, found := coverTable(c.pdf.pages)
	if !found {
		c.add(wrong, "The table on the cover page, which starts with Category, was not found, so\nthe front matter is not checked")
		return
	}
	bad := checkCoverPage(c.reg, c.m, c.v, c.stage, above, values, version)
	switch {
	case len(bad) > 0:
	case c.stage == draftStage:
		c.add(ok, "The front matter matches %s: title, type, category, version, Working\nGroup, authors, editors, related documents, keywords, and citation", c.source)
	default:
		c.add(ok, "The front matter matches %s: title, type, category, number, version,\ndate, Working Group, authors, editors, related documents, keywords, and citation", c.source)
	}
	for _, x := range bad {
		// Both names are as long, so the values stay below each other.
		x.text = strings.ReplaceAll(x.text, "metadata.yaml", c.source)
		c.found = append(c.found, x)
	}
}

var (
	statusHeadingRE = regexp.MustCompile(`(?m)^\s*Document Status\s*$`)
	statusTrackRE   = regexp.MustCompile(`This\s+(.{3,40}?)\s+document\s+is\s+a\s+product\s+of\s+OSTERA`)
	pubAddressRE    = regexp.MustCompile(`https?://pub\.ostera\.org/([a-z0-9-]+)`)
)

// documentStatus checks the paragraph after the table on the cover page.
func (c *checker) documentStatus() {
	front := strings.Join(c.pdf.pages[:min(3, len(c.pdf.pages))], "\n")
	at := statusHeadingRE.FindStringIndex(front)
	if at == nil {
		c.add(look, "No section called Document Status was found on the first pages")
		return
	}
	from := len(c.found)
	section := front[at[1]:]
	if end := strings.Index(section, "Copyright"); end > 0 {
		section = section[:end]
	}
	if c.m.CanonicalURL == "" {
		return // the leftovers have it when it was not filled in
	}
	if !strings.Contains(squash(section), c.m.CanonicalURL) {
		c.add(wrong, "The Document Status section does not have the address, %s", c.m.CanonicalURL)
	}
	if x := statusTrackRE.FindStringSubmatch(strings.Join(strings.Fields(section), " ")); x != nil && c.reg.Types[c.v.Type].Track == "standards" && x[1] != "Standards Track" {
		c.add(wrong, "The Document Status section says \"%s document\", not \"Standards Track document\"", x[1])
	}
	c.result(from, "The Document Status section has the right address")

	var others []match
	for _, x := range c.find(pubAddressRE) {
		if x.groups[1] != c.m.Shortname {
			others = append(others, x)
		}
	}
	if len(others) > 0 {
		c.add(look, "It has the address of another OSTERA document:%s", places(others))
	}
}

// ------------------------------------------------------------------------
// What is left of the draft
// ------------------------------------------------------------------------

func (c *checker) draftNames() {
	from := len(c.found)
	name := regexp.MustCompile(`(?i)draft-[a-z]{2,3}-(?:[a-z][a-z0-9]*-)?` + regexp.QuoteMeta(c.m.Shortname) + `(?:-[0-9]{2,})?\b`)
	if list := c.find(name); len(list) > 0 {
		c.add(wrong, "The draft file name is still in the document:%s", places(list))
	}
	c.result(from, "The draft file name is not in the document")
}

// draftNumbers looks for the number of another draft, such as a draft 02
// that still says draft 01.
func (c *checker) draftNumbers() {
	if c.draft == "" {
		return
	}
	var others []match
	if c.m.Shortname != "" {
		own := regexp.MustCompile(`(?i)draft-[a-z]{2,3}-(?:[a-z][a-z0-9]*-)?` + regexp.QuoteMeta(c.m.Shortname) + `-([0-9]{2,})\b`)
		for _, x := range c.find(own) {
			if x.groups[1] != c.draft {
				others = append(others, x)
			}
		}
	}
	for _, x := range c.find(draftNumberRE) {
		number := regexp.MustCompile(`[0-9]+$`).FindString(x.groups[0])
		if number != c.draft && !draftOtherRE.MatchString(x.line) {
			others = append(others, x)
		}
	}
	if len(others) > 0 {
		c.add(wrong, "This is draft %s, but it has the number of another draft:%s", c.draft, places(others))
		return
	}
	c.add(ok, "It does not have the number of another draft")
}

var (
	draftWordRE   = regexp.MustCompile(`(?i)\bdrafts?\b`)
	draftNumberRE = regexp.MustCompile(`(?i)\bdraft\s*(?:no\.?|number|version|ver\.?|v\.?|#)?\s*0[0-9]\b`)
	draftOwnRE    = regexp.MustCompile(`(?i)\b(?:this|working|working group|committee|review|final|unpublished)\s+draft\b|^\W*draft\W*$|^\W*draft\s*:|\bnot (?:yet )?(?:been )?approved\b|\bfor (?:public )?review only\b`)
	// Drafts of other documents are fine in a published one.
	draftOtherRE = regexp.MustCompile(`(?i)\binternet[- ]drafts?\b|\bschema,? draft[- ]0?[0-9]+\b|\bdraft-[a-z0-9]+-[a-z0-9-]+`)
)

// draftWords looks for the word draft. On the cover page, at the top and
// bottom of a page, and with a draft number, such as draft 02, it is wrong.
// Anywhere else it may be right. Drafts of other documents, such as an
// Internet-Draft in the references, are left out.
func (c *checker) draftWords() {
	var bad, unsure []match
	for i, page := range c.pdf.pages {
		var lines []string
		for _, l := range strings.Split(strings.ReplaceAll(page, "\u200b", ""), "\n") {
			if l = strings.Join(strings.Fields(l), " "); l != "" {
				lines = append(lines, l)
			}
		}
		table := i > 0
		for k, l := range lines {
			if strings.HasPrefix(l, "Category") {
				table = true
			}
			text := draftOtherRE.ReplaceAllString(l, "")
			word := draftWordRE.FindString(text)
			if word == "" && !draftOwnRE.MatchString(text) {
				continue
			}
			if word == "" {
				word = draftOwnRE.FindString(text)
			}
			x := match{i + 1, l, []string{word}}
			edge := k == 0 || k >= len(lines)-2
			short := len([]rune(l)) < 60
			switch {
			case !table, draftOwnRE.MatchString(text), edge && short, draftNumberRE.MatchString(text):
				bad = append(bad, x)
			default:
				unsure = append(unsure, x)
			}
		}
	}
	if len(bad) > 0 {
		c.add(wrong, "It still says that it is a draft:%s", places(bad))
	}
	if len(unsure) > 0 {
		c.add(look, "The word draft is in the text. Is it about this document?%s", places(unsure))
	}
	if len(bad)+len(unsure) == 0 {
		c.add(ok, "The word draft, and draft numbers, are only used for other documents, if at all")
	}
}

// documentNumbers looks at every document number and version in the text.
func (c *checker) documentNumbers() {
	if !c.numbered() {
		if c.stage == finalStage && c.recorded() {
			c.add(wrong, "The document has no number yet, so it cannot be published. The Secretariat\nassigns it")
		}
		return
	}
	id := identifier(c.v.Type, c.m.Number)
	known := map[string]bool{}
	for _, x := range c.m.Versions {
		known[x.Version] = true
	}
	var types []string
	for t := range c.reg.Types {
		types = append(types, regexp.QuoteMeta(t))
	}
	re := regexp.MustCompile(`OSTERA[ -](` + strings.Join(types, "|") + `)[ -]([0-9]{3,})(?:,?\s+(?:version|ver\.?|v)\s*([0-9]+\.[0-9]+(?:\.[0-9]+)?))?`)
	var otherType, otherVersion, oldVersion, otherDocument []match
	for _, x := range c.find(re) {
		number, _ := strconv.Atoi(x.groups[2])
		switch {
		case number != c.m.Number:
			otherDocument = append(otherDocument, x)
		case x.groups[1] != c.v.Type:
			otherType = append(otherType, x)
		case x.groups[3] != "" && !known[x.groups[3]]:
			otherVersion = append(otherVersion, x)
		case x.groups[3] != "" && x.groups[3] != c.v.Version:
			oldVersion = append(oldVersion, x)
		}
	}
	from := len(c.found)
	if len(otherType) > 0 {
		c.add(wrong, "It has this document's number with another type. It should be %s:%s", id, places(otherType))
	}
	if len(otherVersion) > 0 {
		c.add(wrong, "It has this document with a version that does not exist. It is %s:%s", c.v.Version, places(otherVersion))
	}
	if len(oldVersion) > 0 {
		c.add(look, "It mentions an earlier version of this document:%s", places(oldVersion))
	}
	if len(otherDocument) > 0 {
		c.add(look, "It mentions another OSTERA document. Is the number right?%s", places(otherDocument))
	}
	c.result(from, "Every document number and version in the text is right")
}

// ------------------------------------------------------------------------
// What is not finished
// ------------------------------------------------------------------------

var unfinished = []struct {
	re   *regexp.Regexp
	what string
}{
	{regexp.MustCompile(`\[ [A-Za-z][^\[\]]{2,}\]|\[Standard/Technical Specification|<doc>|\bDocument Title\b`), "Text from the template was not filled in"},
	{regexp.MustCompile(`\b(?:TBD|TBC|TODO|FIXME|TKTK)\b|(?i:\blorem ipsum\b)`), "It has a note about something that is not finished"},
	{regexp.MustCompile(`Error! |(?i:reference source not found|bookmark not defined)|\b(?:Section|Table|Figure|Appendix|Annex|Code|Clause|page) \?\?`), "It has a broken reference"},
}

func (c *checker) leftovers() {
	from := len(c.found)
	for _, x := range unfinished {
		if list := c.find(x.re); len(list) > 0 {
			c.add(wrong, "%s:%s", x.what, places(list))
		}
	}
	c.result(from, "No template text, notes such as TBD, or broken references are left")
}

var contentsRE = regexp.MustCompile(`^\s*(\S.{2,}?)(?:\s*\.[ .]{2,}|\s{2,})([0-9]{1,3})\s*$`)

// contentsEntries returns each entry of the table of contents, and of the
// lists of figures and tables, and the text of each page, by the number
// printed on it, or else by its place in the file.
func (c *checker) contentsEntries() (list []match, at map[int]string) {
	at = map[int]string{}
	for i, page := range c.pdf.pages {
		lines := strings.Split(strings.TrimSpace(page), "\n")
		number := i + 1
		if n, err := strconv.Atoi(strings.TrimSpace(lines[len(lines)-1])); err == nil {
			number = n
		}
		if _, has := at[number]; !has {
			at[number] = squash(page)
		}
	}
	for i := 1; i < min(12, len(c.pdf.pages)); i++ {
		var entries []match
		for _, l := range strings.Split(strings.ReplaceAll(c.pdf.pages[i], "\u200b", ""), "\n") {
			if x := contentsRE.FindStringSubmatch(l); x != nil {
				entries = append(entries, match{i + 1, strings.Join(strings.Fields(l), " "), x})
			}
		}
		if len(entries) < 3 && len(list) == 0 {
			continue
		}
		if len(entries) == 0 {
			break
		}
		list = append(list, entries...)
	}
	return list, at
}

func pageNumber(entry match) int {
	n, _ := strconv.Atoi(entry.groups[2])
	return n
}

// contents checks that each heading in the table of contents, and in the
// lists of figures and tables, is on the page it gives.
func (c *checker) contents() {
	entries, at := c.contentsEntries()
	checked := len(entries)
	var bad []match
	for _, x := range entries {
		if !strings.Contains(at[pageNumber(x)], squash(x.groups[1])) {
			bad = append(bad, x)
		}
	}
	switch {
	case checked == 0:
		c.add(look, "No table of contents was found")
	case len(bad) == 0:
		c.add(ok, "All %d entries in the table of contents and lists give the right page", checked)
	case len(bad)*2 > checked:
		c.add(look, "Most of the table of contents could not be checked. Are the pages right?%s", places(bad))
	default:
		c.add(wrong, "The table of contents gives the wrong page, or another heading:%s", places(bad))
	}
}

var badLinkRE = regexp.MustCompile(`(?i)^https?://(?:www\.google\.com/url\?|docs\.google\.com/|drive\.google\.com/|localhost|127\.0\.0\.1|[^/]*sharepoint\.com/)|^file:|03-Work-Items/|/work-items/`)

// draftLinkRE is what a draft can link to, and a final document cannot.
var draftLinkRE = regexp.MustCompile(`03-Work-Items/|/work-items/`)

func (c *checker) links() {
	var bad []string
	for _, l := range c.pdf.links {
		if c.stage == draftStage && draftLinkRE.MatchString(l) {
			continue
		}
		if badLinkRE.MatchString(l) {
			bad = append(bad, "\n  "+l)
		}
	}
	if len(bad) > 0 {
		c.add(wrong, "It has links to a draft, a private file, or a redirect:%s", strings.Join(bad, ""))
		return
	}
	if len(c.pdf.links) > 0 {
		c.add(ok, "None of its %d web links go to a draft, a private file, or a redirect", len(c.pdf.links))
	}
}

func (c *checker) notes() {
	if len(c.pdf.notes) > 0 {
		c.add(wrong, "Comments or marks are left in the PDF: %s", strings.Join(c.pdf.notes, ", "))
		return
	}
	c.add(ok, "No comments or marks are left in the PDF")
}

func (c *checker) blankPages() {
	var blank []string
	for i, page := range c.pdf.pages {
		text := strings.TrimSpace(page)
		if _, err := strconv.Atoi(text); text == "" || err == nil {
			blank = append(blank, strconv.Itoa(i+1))
		}
	}
	if len(blank) > 0 {
		c.add(look, "These pages have no text: %s", strings.Join(blank, ", "))
	}
}
