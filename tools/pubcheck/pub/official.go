// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// The official text is the wording that every OSTERA document has to use,
// such as the Notice section. The master copy is in official-text/ of
// draft-document-templates, one text in each file, so nothing of it is
// here. A text that is added there is checked from then on. The name of a
// file is the heading of its section: notice.md is the text of the section
// called Notice.

// officialURL is everything in draft-document-templates, in one file, so
// that all of the texts are of the same commit.
var officialURL = "https://codeload.github.com/OSTERA-org/draft-document-templates/tar.gz/refs/heads/main"

const officialDir = "official-text/"

type official struct {
	commit string
	texts  []officialText
}

type officialText struct {
	folder string // common, or a track, such as standards-track
	name   string // such as notice
	text   string
}

func (t officialText) title() string {
	list := strings.Split(t.name, "-")
	for i, s := range list {
		if s != "" && s != "and" && s != "in" && s != "of" && s != "this" {
			list[i] = strings.ToUpper(s[:1]) + s[1:]
		}
	}
	return strings.Join(list, " ")
}

var (
	officialOnce sync.Map // the address, and what it had
	placeholder  = regexp.MustCompile(`\[\s[^\[\]]*\s\]`)
	escapedRE    = regexp.MustCompile("\\\\([[:punct:]])")
)

// loadOfficial downloads the official text, once.
func loadOfficial() (*official, error) {
	type result struct {
		o   *official
		err error
	}
	if r, done := officialOnce.Load(officialURL); done {
		return r.(result).o, r.(result).err
	}
	data, err := download(officialURL)
	var o *official
	if err == nil {
		o, err = readOfficial(data)
	}
	officialOnce.Store(officialURL, result{o, err})
	return o, err
}

func readOfficial(data []byte) (*official, error) {
	fail := func(err error) (*official, error) {
		return nil, fmt.Errorf("cannot read %s: %v", officialURL, err)
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return fail(err)
	}
	o := &official{}
	files := tar.NewReader(z)
	for {
		h, err := files.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail(err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			o.commit = h.PAXRecords["comment"]
			continue
		}
		// The first folder is the repository.
		_, path, _ := strings.Cut(h.Name, "/")
		path, inside := strings.CutPrefix(path, officialDir)
		folder, name, isText := strings.Cut(path, "/")
		name, isMarkdown := strings.CutSuffix(name, ".md")
		if !inside || !isText || !isMarkdown || strings.EqualFold(name, "README") || strings.Contains(name, "/") || h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(files, 1<<20))
		if err != nil {
			return fail(err)
		}
		text := escapedRE.ReplaceAllString(strings.ReplaceAll(string(b), "**", ""), "$1")
		if text = strings.TrimSpace(text); text != "" && name != "" {
			o.texts = append(o.texts, officialText{folder, name, text})
		}
	}
	if len(o.texts) == 0 {
		return fail(fmt.Errorf("it has no files in %s", officialDir))
	}
	sort.Slice(o.texts, func(i, j int) bool {
		return o.texts[i].folder+"/"+o.texts[i].name < o.texts[j].folder+"/"+o.texts[j].name
	})
	return o, nil
}

// short is the commit, as git shows it.
func (o *official) short() string {
	if len(o.commit) > 7 {
		return o.commit[:7]
	}
	return "main"
}

// Every document has these sections. A document can do without the others.
var alwaysThere = []string{"document-status", "copyright", "notice"}

// officialText compares every official text with the document. Line breaks,
// kinds of quotes and dashes, and hyphens at the end of a line make no
// difference. Every word and every other character does.
func (c *checker) officialText() {
	bad := wrong
	o, err := loadOfficial()
	if err != nil {
		if c.stage == draftStage {
			bad = look
		}
		c.add(bad, "The official OSTERA text could not be downloaded, so it is not checked:\n%v", err)
		return
	}
	from := len(c.found)
	words := wordsOf(c.pdf.pages)
	var all strings.Builder
	for _, w := range words {
		all.WriteString(w.text)
	}
	doc := loose(all.String())
	entries, at := c.contentsEntries()

	var right []string
	for _, t := range o.texts {
		if t.folder != "common" && t.folder != c.trackFolder(o) {
			continue
		}
		if kind, isNote := strings.CutSuffix(t.name, "-note"); isNote {
			if c.officialNote(t, kind, entries, at) {
				right = append(right, t.name)
			}
			continue
		}
		var parts []string
		for _, s := range placeholder.Split(t.text, -1) {
			parts = append(parts, regexp.QuoteMeta(loose(s)))
		}
		if regexp.MustCompile(strings.Join(parts, `.{0,200}?`)).MatchString(doc) {
			right = append(right, t.name)
			continue
		}
		start := sectionStart(c.pdf.pages, words, t.name)
		if start < 0 {
			if contains(alwaysThere, t.name) {
				c.add(wrong, "There is no section called %s, with the official text", t.title())
			}
			continue
		}
		c.add(wrong, "The %s section does not have the current official text:%s", t.title(), officialDifferences(t.text, words[start:]))
	}
	c.result(from, "The official OSTERA text is right and current:%s", strings.ReplaceAll(wrapList(right), "-", " "))
}

// trackFolder is where the texts for this kind of document are.
func (c *checker) trackFolder(o *official) string {
	switch c.reg.Types[c.v.Type].Track {
	case "standards":
		return "standards-track"
	case "informative":
		return "informational-track"
	case "organizational":
		return ""
	}
	// A Supplement has the track of its parent, and a document without a
	// record can have any, so it is the one that the document names.
	front := strings.ToLower(squash(strings.Join(c.pdf.pages[:min(3, len(c.pdf.pages))], "\n")))
	for _, t := range o.texts {
		if t.folder != "common" && strings.Contains(front, strings.ReplaceAll(t.folder, "-", "")) {
			return t.folder
		}
	}
	return "standards-track"
}

// officialNote checks the line below the heading of every annex, or every
// appendix. It returns whether there was one, and all of them are right.
func (c *checker) officialNote(t officialText, kind string, entries []match, at map[int]string) bool {
	seen, good := false, true
	note := loose(t.text)
	for _, x := range entries {
		title := x.groups[1]
		if !strings.HasPrefix(strings.ToLower(title), kind+" ") {
			continue
		}
		page := loose(at[pageNumber(x)])
		_, after, found := strings.Cut(page, loose(title))
		if !found {
			continue // the check of the table of contents says so
		}
		seen = true
		if !strings.HasPrefix(after, note) {
			good = false
			c.add(wrong, "%s does not have the official line below its heading:\n  %s", title, t.text)
		}
	}
	return seen && good
}

// loose is squash without hyphens, because a word can be split at the end
// of a line.
func loose(s string) string { return strings.ReplaceAll(squash(s), "-", "") }

// sectionStart finds the heading of a section, with or without a number,
// and returns the word after it, or -1. In the table of contents, a heading
// has a page number after it, so that one does not count.
func sectionStart(pages []string, words []pageWord, name string) int {
	heading := regexp.MustCompile(`(?i)^\s*(?:(?:[0-9]+|[A-Z])(?:\.[0-9]+)*\.?\s+)?` + strings.ReplaceAll(regexp.QuoteMeta(name), "-", `\s+`) + `\s*$`)
	next := 0
	for i, page := range pages {
		for _, l := range strings.Split(strings.ReplaceAll(page, "\u200b", ""), "\n") {
			n := len(strings.Fields(l))
			// wordsOf leaves out the page number.
			if n == 1 && (next >= len(words) || words[next].page != i+1) {
				continue
			}
			next += n
			if heading.MatchString(l) {
				return min(next, len(words))
			}
		}
	}
	return -1
}

// officialDifferences lists what is different, at most five of them.
func officialDifferences(text string, words []pageWord) string {
	const filled = "\x00" // a placeholder
	var want []pageWord
	for _, w := range strings.Fields(placeholder.ReplaceAllString(text, filled)) {
		want = append(want, pageWord{w, 0})
	}
	words = words[:min(len(words), len(want)*5/4+40)]
	same := func(list []pageWord) []pageWord { // the kinds of quotes and dashes
		out := make([]pageWord, len(list))
		for i, w := range list {
			out[i] = pageWord{squash(w.text), w.page}
		}
		return out
	}
	runs, all := diffWords(same(want), same(words))
	join := func(list []pageWord) string {
		var s []string
		for _, w := range list {
			s = append(s, w.text)
		}
		return shorten(strings.ReplaceAll(strings.Join(s, " "), filled, "[...]"), 160, false)
	}
	var b strings.Builder
	shown := 0
	for _, r := range runs {
		old := want[r.a0:r.a1]
		if r.b1 == len(words) { // what comes after the section
			if len(old) == 0 {
				continue
			}
			r.b1 = min(r.b1, r.b0+len(old))
		}
		if len(old) == 1 && strings.Contains(old[0].text, filled) && r.b1 > r.b0 {
			continue
		}
		if len(old) > 0 && loose(join(old)) == loose(join(words[r.b0:r.b1])) {
			continue // a word that is split at the end of a line
		}
		if shown++; shown > 5 {
			continue
		}
		page := words[min(r.b0, len(words)-1)].page
		if r.b0 == 0 {
			fmt.Fprintf(&b, "\n  page %d, at the start:", page)
		} else {
			fmt.Fprintf(&b, "\n  page %d, after \"%s\":", page, shorten(join(words[max(0, r.b0-8):r.b0]), 60, true))
		}
		if s := join(old); s != "" {
			fmt.Fprintf(&b, "\n    official: %s", s)
		} else {
			b.WriteString("\n    official: (nothing)")
		}
		if s := join(words[r.b0:r.b1]); s != "" {
			fmt.Fprintf(&b, "\n    PDF:      %s", s)
		} else {
			b.WriteString("\n    PDF:      (nothing)")
		}
	}
	if !all || shown == 0 {
		return " it is too different to list what changed"
	}
	if shown > 5 {
		fmt.Fprintf(&b, "\n  and %d more", shown-5)
	}
	return b.String()
}

// wrapList joins a list with commas, on lines that fit the screen.
func wrapList(list []string) string {
	var b strings.Builder
	width := 70
	for i, s := range list {
		if i < len(list)-1 {
			s += ","
		}
		if width+len(s) > 68 {
			b.WriteString("\n" + s)
			width = len(s)
			continue
		}
		b.WriteString(" " + s)
		width += len(s) + 1
	}
	return b.String()
}
