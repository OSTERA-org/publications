// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The final PDF is compared with the draft that was approved, and that went
// through the Public Review, so that every change made after that is seen
// before it is published. The list is also written as Markdown, to copy
// into an issue on GitHub.

// approvedDraft is the PDF of the approved draft, from its Working Group
// site.
type approvedDraft struct {
	name, page string // the file name, and the address of its page
	data       []byte
}

func fetchApprovedDraft(m *Metadata, v *Version) (*approvedDraft, error) {
	if m.WorkingGroup == "" {
		return nil, errors.New("it does not come from a Working Group site")
	}
	t := workItemURL{site: lookupSiteURL, wg: m.WorkingGroup, id: m.Shortname}
	body, err := downloadWith(lookupClient, t.registryURL())
	if err != nil {
		return nil, err
	}
	var item *wgItem
	if err := json.Unmarshal(body, &item); err != nil || item == nil {
		return nil, fmt.Errorf("cannot read %s", t.registryURL())
	}
	for _, x := range item.Versions {
		if x.Version != v.Version || len(x.Drafts) == 0 {
			continue
		}
		draft := x.Drafts[len(x.Drafts)-1]
		for _, d := range x.Drafts {
			if x.Approved != nil && d.Draft == x.Approved.Draft {
				draft = d
			}
		}
		for _, f := range draft.Files {
			if f.Folder || !strings.EqualFold(f.Format, "pdf") {
				continue
			}
			url := t.fileURL(v.Version, f.Name)
			data, err := download(url)
			if err != nil {
				return nil, err
			}
			sum := sha512.Sum512(data)
			if hex.EncodeToString(sum[:]) != f.Sha512 {
				return nil, fmt.Errorf("%s does not match its SHA-512 sum", url)
			}
			return &approvedDraft{f.Name, t.draftPage(v.Version, draft.Draft), data}, nil
		}
	}
	return nil, fmt.Errorf("%s has no PDF of an approved draft of version %s", t.page(), v.Version)
}

// pdfEdit is one change. where is the page, or what changed. before is the
// text just before it, to find it.
type pdfEdit struct {
	where, before string
	old, new      string
}

// comparison is every change from one PDF to another.
type comparison struct {
	same           bool // the same file
	edits          []pdfEdit
	removed, added int      // words
	tooMany        bool     // the text is too different to list
	pages          []string // where the text changed, so the layout was not compared
}

// pageWord is a word and the page it is on.
type pageWord struct {
	text string
	page int
}

// wordsOf returns the words of the pages, without the page numbers, so that
// text that only moved to another line or page is not a change.
func wordsOf(pages []string) []pageWord {
	var list []pageWord
	for i, page := range pages {
		lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(page, "\u200b", "")), "\n")
		if _, err := strconv.Atoi(strings.TrimSpace(lines[len(lines)-1])); err == nil {
			lines = lines[:len(lines)-1]
		}
		for _, l := range lines {
			for _, w := range strings.Fields(l) {
				list = append(list, pageWord{w, i + 1})
			}
		}
	}
	return list
}

func comparePDFs(old, new []byte) (*comparison, error) {
	if bytes.Equal(old, new) {
		return &comparison{same: true}, nil
	}
	a, err := inspectPDF(old)
	if err != nil {
		return nil, fmt.Errorf("the approved draft: %v", err)
	}
	b, err := inspectPDF(new)
	if err != nil {
		return nil, fmt.Errorf("the final PDF: %v", err)
	}
	c := &comparison{}
	if a.title != b.title {
		c.edits = append(c.edits, pdfEdit{where: "The title inside the PDF", old: a.title, new: b.title})
	}
	if len(a.pages) != len(b.pages) {
		c.edits = append(c.edits, pdfEdit{where: "The number of pages", old: strconv.Itoa(len(a.pages)), new: strconv.Itoa(len(b.pages))})
	}

	from, to := wordsOf(a.pages), wordsOf(b.pages)
	runs, all := diffWords(from, to)
	c.tooMany = !all
	text := func(words []pageWord) string {
		var s []string
		for _, w := range words {
			s = append(s, w.text)
		}
		return strings.Join(s, " ")
	}
	changed := map[int]bool{} // pages of the final PDF with other text
	for _, r := range runs {
		page := 1
		if r.b0 < len(to) {
			page = to[r.b0].page
		} else if len(to) > 0 {
			page = to[len(to)-1].page
		}
		for i := r.b0; i < r.b1; i++ {
			changed[to[i].page] = true
		}
		changed[page] = true
		c.removed += r.a1 - r.a0
		c.added += r.b1 - r.b0
		c.edits = append(c.edits, pdfEdit{
			where:  fmt.Sprintf("Page %d", page),
			before: text(to[max(0, r.b0-8):r.b0]),
			old:    text(from[r.a0:r.a1]),
			new:    text(to[r.b0:r.b1]),
		})
	}

	for p := range len(b.pages) {
		if changed[p+1] {
			c.pages = append(c.pages, strconv.Itoa(p+1))
		}
	}

	// Links, pictures, and pages that look different with the same text.
	gone, came := differences(a.links, b.links)
	for _, l := range gone {
		c.edits = append(c.edits, pdfEdit{where: "A web link was removed, or goes somewhere else", old: l})
	}
	for _, l := range came {
		c.edits = append(c.edits, pdfEdit{where: "A web link was added, or goes somewhere else", new: l})
	}
	gone, came = differences(a.images, b.images)
	if len(gone)+len(came) > 0 {
		c.edits = append(c.edits, pdfEdit{where: "The pictures", old: fmt.Sprintf("%d that are not in the final PDF", len(gone)), new: fmt.Sprintf("%d that are not in the approved draft", len(came))})
	}
	if len(a.pages) == len(b.pages) && all {
		var moved []string
		for i := range b.shapes {
			if a.shapes[i] != b.shapes[i] && !changed[i+1] {
				moved = append(moved, strconv.Itoa(i+1))
			}
		}
		if len(moved) > 0 {
			c.edits = append(c.edits, pdfEdit{where: "The same text, with another layout or size, on page " + strings.Join(moved, ", ")})
		}
	}
	return c, nil
}

// differences returns what is only in a, and what is only in b.
func differences(a, b []string) (gone, came []string) {
	in := func(list []string) map[string]bool {
		m := map[string]bool{}
		for _, x := range list {
			m[x] = true
		}
		return m
	}
	inA, inB := in(a), in(b)
	for x := range inA {
		if !inB[x] {
			gone = append(gone, x)
		}
	}
	for x := range inB {
		if !inA[x] {
			came = append(came, x)
		}
	}
	sort.Strings(gone)
	sort.Strings(came)
	return gone, came
}

// run is a[a0:a1] that became b[b0:b1].
type run struct{ a0, a1, b0, b1 int }

// diffWords finds the smallest number of words to remove and add, with the
// algorithm of Myers. all is false when there are too many to list, and
// then the runs are only the ones it found.
func diffWords(a, b []pageWord) (runs []run, all bool) {
	const most = 2500 // words removed and added
	start := 0
	for start < len(a) && start < len(b) && a[start].text == b[start].text {
		start++
	}
	enda, endb := len(a), len(b)
	for enda > start && endb > start && a[enda-1].text == b[endb-1].text {
		enda--
		endb--
	}
	n, m := enda-start, endb-start
	if n == 0 && m == 0 {
		return nil, true
	}
	whole := []run{{start, enda, start, endb}}
	if n == 0 || m == 0 {
		return whole, true
	}
	x, y := a[start:enda], b[start:endb]
	v := map[int]int{1: 0}
	var trace []map[int]int
	found := -1
	for d := 0; d <= min(n+m, most) && found < 0; d++ {
		now := make(map[int]int, d+1)
		for k := -d; k <= d; k += 2 {
			var i int
			if k == -d || k != d && v[k-1] < v[k+1] {
				i = v[k+1]
			} else {
				i = v[k-1] + 1
			}
			j := i - k
			for i < n && j < m && x[i].text == y[j].text {
				i++
				j++
			}
			now[k] = i
			if i >= n && j >= m {
				found = d
				break
			}
		}
		trace = append(trace, v)
		v = now
	}
	if found < 0 {
		return nil, false
	}
	// Walk back, and collect the words that are not in both.
	type step struct{ i0, i1, j0, j1 int }
	var steps []step
	i, j := n, m
	for d := found; d > 0; d-- {
		before := trace[d]
		k := i - j
		var from int
		if k == -d || k != d && before[k-1] < before[k+1] {
			from = k + 1
		} else {
			from = k - 1
		}
		i0 := before[from]
		j0 := i0 - from
		if from == k+1 {
			steps = append(steps, step{i0, i0, j0, j0 + 1})
		} else {
			steps = append(steps, step{i0, i0 + 1, j0, j0})
		}
		i, j = i0, j0
	}
	for s := len(steps) - 1; s >= 0; s-- {
		r := run{start + steps[s].i0, start + steps[s].i1, start + steps[s].j0, start + steps[s].j1}
		// Changes with one or two words between them are one change.
		if l := len(runs) - 1; l >= 0 && r.a0-runs[l].a1 <= 2 && r.b0-runs[l].b1 <= 2 {
			runs[l].a1, runs[l].b1 = r.a1, r.b1
			continue
		}
		runs = append(runs, r)
	}
	return runs, true
}

// summary says how much changed.
func (c *comparison) summary() string {
	switch {
	case c.same:
		return "Nothing changed. It is exactly the same file."
	case c.tooMany:
		return "The text is too different to list every change."
	case len(c.edits) == 0:
		return "The text, title, links, pictures, and layout are the same."
	}
	many := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	return fmt.Sprintf("%s, with %s removed and %s added.", many(len(c.edits), "change"), many(c.removed, "word"), many(c.added, "word"))
}

// lookAt says what could not be compared, or nothing.
func (c *comparison) lookAt() string {
	if c.same {
		return ""
	}
	s := "Colors are not compared."
	if c.tooMany {
		return s + " The layout is not compared either."
	}
	if len(c.pages) > 0 {
		s += " The layout is not compared on pages where the text changed: " + strings.Join(c.pages, ", ") + "."
	}
	return s
}

// large reports whether this looks like more than small edits.
func (c *comparison) large() bool { return c.tooMany || c.removed+c.added > 100 }

const largeNote = "That is a lot for small edits. A larger change to the content needs a new\ndraft, and a new approval."

// printComparison writes the changes to the screen.
func printComparison(out io.Writer, c *comparison) {
	w := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }
	w("  %s\n", c.summary())
	if c.large() {
		w("  %s\n", strings.ReplaceAll(largeNote, "\n", "\n  "))
	}
	for i, e := range c.edits {
		if i == 30 {
			w("\n  and %d more, which are in the file below\n", len(c.edits)-i)
			break
		}
		w("\n  %d. %s", i+1, e.where)
		if e.before != "" {
			w(", after \"%s\"", shorten(e.before, 60, true))
		}
		w("\n")
		if e.old != "" {
			w("     removed: %s\n", shorten(e.old, 400, false))
		}
		if e.new != "" {
			w("     added:   %s\n", shorten(e.new, 400, false))
		}
	}
}

// shorten keeps the first characters, or the last ones.
func shorten(s string, most int, last bool) string {
	r := []rune(s)
	if len(r) <= most {
		return s
	}
	if last {
		return "..." + string(r[len(r)-most:])
	}
	return string(r[:most]) + "..."
}

// changesFile is where the list is written. Git ignores it.
func changesFile(m *Metadata, v *Version) string {
	return fmt.Sprintf("changes-%s-v%s.md", m.Shortname, v.Version)
}

// changesMarkdown is the list of changes as text for an issue on GitHub.
func changesMarkdown(m *Metadata, v *Version, d *approvedDraft, c *comparison, final []byte) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	sum := sha512.Sum512(final)
	w("## Changes to %s v%s Before Publication\n\n", strings.ToUpper(m.Shortname), v.Version)
	w("These are all of the changes from the approved draft to the final PDF.\n\n")
	w("* **Document:** %s, %s, Version %s\n", identifier(v.Type, m.Number), m.Title, v.Version)
	w("* **Approved draft:** [%s](%s)\n", d.name, d.page)
	w("* **Final PDF:** `%s`\n", artifactName(m, v, "", 0, m.AuthoritativeLanguage, "pdf"))
	w("* **SHA-512 of the final PDF:** `%s`\n", hex.EncodeToString(sum[:]))
	w("* **Publication date:** %s\n", v.Published)
	w("* **Summary:** %s\n", c.summary())
	if c.large() {
		w("\n%s\n", strings.ReplaceAll(largeNote, "\n", " "))
	}
	for i, e := range c.edits {
		w("\n### %d. %s\n", i+1, e.where)
		if e.before != "" {
			w("\nAfter `%s`:\n", strings.ReplaceAll(e.before, "`", "'"))
		}
		if e.old == "" && e.new == "" {
			continue
		}
		fence := "```"
		for strings.Contains(e.old+e.new, fence) {
			fence += "`"
		}
		w("\n%sdiff\n", fence)
		if e.old != "" {
			w("- %s\n", e.old)
		}
		if e.new != "" {
			w("+ %s\n", e.new)
		}
		w("%s\n", fence)
	}
	if s := c.lookAt(); s != "" {
		w("\n%s\n", s)
	}
	return b.String()
}

// showChanges compares the final PDF with the approved draft, prints the
// changes, and writes them to a file. It returns how many there are, or -1
// when they could not be compared.
func showChanges(root string, out io.Writer, m *Metadata, v *Version, final []byte) (int, error) {
	w := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }
	draft, err := fetchApprovedDraft(m, v)
	var c *comparison
	if err == nil {
		c, err = comparePDFs(draft.data, final)
	}
	if err != nil {
		w("Changed since the approved draft:\n\n  LOOK    It could not be compared, so please compare it yourself:\n          %v\n", err)
		return -1, nil
	}
	w("Changed since the approved draft, %s:\n\n", draft.name)
	printComparison(out, c)
	if s := c.lookAt(); s != "" {
		w("\n  %s\n", s)
	}
	name := changesFile(m, v)
	if err := os.WriteFile(filepath.Join(root, name), []byte(changesMarkdown(m, v, draft, c, final)), 0o644); err != nil {
		return 0, err
	}
	w("\nThe whole list is in %s, to copy into an issue on GitHub.\nOn a Mac: pbcopy < %s\n", name, name)
	return len(c.edits), nil
}
