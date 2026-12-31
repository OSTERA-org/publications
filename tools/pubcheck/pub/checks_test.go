// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// jesFront is the metadata of jesPDF.
func jesFront() (*Registry, *Metadata, *Version) {
	reg, m, v := jcsFront()
	m.Number, m.Shortname, m.Title = 1001, "jes", "JSON Encryption Scheme (JES)"
	m.Keywords = []string{"DEMO", "Encryption", "JSON"}
	m.Obsoletes = []ExternalRef{{"IETF RFC 7516", "https://www.rfc-editor.org/info/rfc7516"}}
	m.CanonicalURL = "https://pub.ostera.org/jes/"
	v.Published, v.Citation = "2026-12-20", jesCitation
	v.Authors, v.Editors = []Person{{"Bret Jordan", "Individual"}}, []Person{{"Anders Rundgren", "Individual"}}
	return reg, m, v
}

// checked runs every check, and returns what was found with each status.
func checked(pdf []byte, now time.Time, change func(*Metadata, *Version)) (wrongs, looks []string, all string) {
	reg, m, v := jesFront()
	if change != nil {
		change(m, v)
	}
	for _, f := range checkPDF(reg, m, v, pdf, now) {
		all += string(f.status) + " " + f.text + "\n"
		switch f.status {
		case wrong:
			wrongs = append(wrongs, f.text)
		case look:
			looks = append(looks, f.text)
		}
	}
	return wrongs, looks, all
}

func TestGoodPDF(t *testing.T) {
	wrongs, _, all := checked(jesPDF(), publishNow, nil)
	if len(wrongs) != 0 {
		t.Errorf("a good PDF has something wrong:\n%s", all)
	}
	for _, s := range []string{"ok The title inside", "ok The citation", "ok The front matter", "ok The copyright year is 2027, which is this year", "ok The Document Status", "ok The revision history", "ok The draft file name", "ok The word draft", "ok Every document number", "ok No template text", "ok No comments"} {
		if !strings.Contains(all, s) {
			t.Errorf("missing %q:\n%s", s, all)
		}
	}
}

func TestWhatIsWrong(t *testing.T) {
	// Each of these gives exactly one thing that is wrong, with this text.
	history := historyPage("2026-12-20")
	in := func(text string) []byte {
		return testPDF(jesTitle, jesCover(), "1 Scope\n"+text+"\nMore text\nAnd more\n1", history)
	}
	replace := func(old, new string) []byte {
		if !strings.Contains(jesCover(), old) {
			t.Fatalf("the cover does not have %q", old)
		}
		return testPDF(jesTitle, strings.Replace(jesCover(), old, new, 1), history)
	}
	for name, c := range map[string]struct {
		pdf  []byte
		want string
	}{
		"draft title":           {testPDF("draft-ts-jordan-jes-02", jesCover(), history), "The title inside the PDF, which browsers show on the tab, is\n\"draft-ts-jordan-jes-02\""},
		"no title":              {testPDF("", jesCover(), history), "is empty"},
		"no version row":        {replace("Version\t1.0\n", ""), "The table on the cover page has no Version row. Add one, with: 1.0"},
		"wrong version row":     {replace("Version\t1.0\n", "Version\t1.1\n"), "PDF:           1.1\n  metadata.yaml: 1.0"},
		"wrong version above":   {replace("Version 1.0\n", "Version 1.1\n"), "The version at the top of the cover page is not"},
		"last year":             {replace("\u00a9 2027", "\u00a9 2026"), "The copyright year is 2026, but this year is 2027:\n  page 1:"},
		"no copyright":          {replace("Copyright \u00a9 2027 OSTERA", "All of it"), "There is no copyright line"},
		"address":               {replace("at https://pub.ostera.org/jes/.", "at somewhere."), "The Document Status section does not have the address"},
		"track":                 {replace("This Standards Track", "This Informative"), "says \"Informative document\""},
		"revision history":      {testPDF(jesTitle, jesCover(), historyPage("2026-12-01")), "The revision history, on page 2, does not have the publication date"},
		"draft file name":       {in("See draft-ts-jordan-jes-02 for more."), "The draft file name is still in the document:\n  page 2: See draft-ts-jordan-jes-02"},
		"draft name, no author": {in("See draft-ts-jes-01.pdf for more."), "The draft file name is still in the document"},
		"draft number":          {in("This is what draft 02 of the document says about all of these things in general."), "It still says that it is a draft:\n  page 2:"},
		"this draft":            {in("The authors of this draft would like to thank everyone who helped with it."), "It still says that it is a draft"},
		"draft notice":          {in("Draft: this document has not gone through every step that it needs to go through."), "It still says that it is a draft"},
		"draft in the header":   {testPDF(jesTitle, jesCover(), "JES Draft\nSome text\nMore\nAnd more\n1", history), "It still says that it is a draft:\n  page 2: JES Draft"},
		"draft on the cover":    {replace("Technical Specification\n", "Technical Specification (Draft)\n"), "It still says that it is a draft:\n  page 1"},
		"other type":            {in("Conforms to OSTERA STD 1001 in full."), "with another type"},
		"other version":         {in("Conforms to OSTERA TS 1001 version 2.0 in full."), "a version that does not exist"},
		"template":              {in("[ Up to 6 keywords in alphabetical order ]"), "Text from the template was not filled in"},
		"TBD":                   {in("The value is TBD."), "not finished"},
		"broken reference":      {in("As in Error! Reference source not found."), "broken reference"},
		"contents":              {testPDF(jesTitle, jesCover(), "Contents\n1 Scope\t3\n2 Terms\t4\n3 Rules\t4\n\n2", "1 Scope\ntext\n3", "2 Terms\ntext\n4", "3 Rules\ntext\n5", history), "The table of contents gives the wrong page, or another heading:\n  page 2: 3 Rules 4"},
		"comment":               {testPDFWith(jesTitle, "<</Subtype /Highlight>> <</Subtype /Link>>", "", jesCover(), history), "Comments or marks are left in the PDF: Highlight"},
		"private link":          {testPDFWith(jesTitle, "<</Subtype /Link /A <</URI (https://docs.google.com/document/d/x)>>>>", "", jesCover(), history), "https://docs.google.com/document/d/x"},
		"password":              {testPDFWith(jesTitle, "", " /Encrypt 1 0 R", jesCover(), history), "it is encrypted"},
	} {
		wrongs, _, all := checked(c.pdf, publishNow, nil)
		if name == "password" { // nothing else can be read
			if !strings.Contains(all, c.want) {
				t.Errorf("%s:\n%s", name, all)
			}
			continue
		}
		// TestOfficialText is for the official text.
		kept := wrongs[:0]
		for _, s := range wrongs {
			if !strings.Contains(s, "official text") {
				kept = append(kept, s)
			}
		}
		wrongs = kept
		if len(wrongs) != 1 || !strings.Contains(wrongs[0], c.want) {
			t.Errorf("%s: want one thing wrong, with %q, got:\n%s", name, c.want, all)
		}
	}
}

func TestWhatIsNotWrong(t *testing.T) {
	// These may be right, so they do not stop the publication.
	for text, want := range map[string]string{
		"[X] A. Person, \"Things,\" Internet-Draft draft-person-things-04, Work in Progress.": "",
		"This uses JSON Schema Draft 07 to describe the data.":                                "",
		"An implementation can keep a draft of the message until it is sent to someone.":      "The word draft is in the text",
		"This document can be used with OSTERA TS 1000 as well.":                              "another OSTERA document",
		"See https://pub.ostera.org/jcs/ for more.":                                           "the address of another OSTERA document",
	} {
		pdf := testPDF(jesTitle, jesCover(), "1 Scope\n"+text+"\nMore text\nAnd more\n1", historyPage("2026-12-20"))
		wrongs, looks, all := checked(pdf, publishNow, nil)
		if len(wrongs) != 0 || want != "" && !strings.Contains(strings.Join(looks, "\n"), want) || want == "" && strings.Contains(strings.Join(looks, "\n"), "draft") {
			t.Errorf("%q:\n%s", text, all)
		}
	}
}

func TestDatesAndTheClock(t *testing.T) {
	// The same PDF is wrong a year later.
	if wrongs, _, all := checked(jesPDF(), publishNow.AddDate(1, 0, 0), nil); len(wrongs) != 1 || !strings.Contains(wrongs[0], "The copyright year is 2027, but this year is 2028") {
		t.Errorf("a year later:\n%s", all)
	}
	// A date that has not come yet is wrong.
	if _, _, all := checked(jesPDF(), time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), nil); !strings.Contains(all, "is in the future. Today is 2026-12-19") {
		t.Errorf("before the date:\n%s", all)
	}
	// A new version may mention the one before it.
	pdf := testPDF(jesTitle, jesCover(), "1 Scope\nThis replaces OSTERA TS 1001 version 0.9 in full.\nMore\nAnd more\n1", historyPage("2026-12-20"))
	if wrongs, looks, all := checked(pdf, publishNow, func(m *Metadata, v *Version) { m.Versions = append(m.Versions, Version{Version: "0.9"}) }); len(wrongs) != 0 || !strings.Contains(strings.Join(looks, "\n"), "an earlier version") {
		t.Errorf("an earlier version:\n%s", all)
	}
}

// ------------------------------------------------------------------------
// The cover pages of real documents
// ------------------------------------------------------------------------

// jcsFront is the metadata of the covers in testdata, which are the text of
// the first pages of JCS from Google Docs, and of the same cover page from
// LaTeX and from a word processor.
func jcsFront() (*Registry, *Metadata, *Version) {
	reg := &Registry{
		Types:         map[string]TypeDef{"TS": {Name: "Technical Specification", Track: "standards"}, "STD": {Name: "Standard", Track: "standards"}, "TN": {Name: "Technical Note", Track: "informative"}},
		WorkingGroups: map[string]WorkingGroup{"jss": {Name: "JSON Signature Scheme (JSS)", State: "active"}},
	}
	m := &Metadata{
		Number: 1000, Shortname: "jcs", Title: "JSON Canonicalization Scheme (JCS)", WorkingGroup: "jss", CanonicalURL: "https://pub.ostera.org/jcs/",
		Keywords:  []string{"Canonicalization", "Deterministic Serialization", "Digital Signatures", "ECMAScript", "JSON"},
		Obsoletes: []ExternalRef{{"RFC 8785", "https://www.rfc-editor.org/info/rfc8785"}},
		Versions: []Version{{
			Version: "1.0", Type: "TS", Published: "2026-11-24",
			Authors:  []Person{{"Anders Rundgren", "Individual"}, {"Bret Jordan", "Individual"}, {"Samuel Erdtman", "Spotify AB"}},
			Citation: `A. Rundgren, B. Jordan, and S. Erdtman, "JSON Canonicalization Scheme (JCS)," OSTERA, Geneva, Switzerland, OSTERA TS 1000, ver. 1.0, Nov. 24, 2026. [Online]. Available: https://pub.ostera.org/jcs/`,
		}},
	}
	return reg, m, &m.Versions[0]
}

var covers = []string{"cover-google-docs.txt", "cover-latex.txt", "cover-word.txt"}

// coverProblems checks a cover after a change to its text or metadata.
func coverProblems(t *testing.T, cover, old, new string, change func(*Metadata, *Version)) (problems []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", cover))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, old) {
		t.Fatalf("%s does not have %q", cover, old)
	}
	reg, m, v := jcsFront()
	if change != nil {
		change(m, v)
	}
	c := &checker{reg: reg, m: m, v: v, source: "metadata.yaml", pdf: pdfFacts{pages: strings.Split(strings.Replace(text, old, new, 1), "\f")}}
	c.cover()
	for _, f := range c.found {
		if f.status != ok {
			problems = append(problems, f.text)
		}
	}
	return problems
}

func TestCoverPages(t *testing.T) {
	none := func(*Metadata, *Version) {}
	for _, c := range []struct {
		name, old, new string
		change         func(*Metadata, *Version)
		want           string // empty when nothing is wrong
	}{
		{"as it is", "", "", none, ""},
		{"number", "OSTERA TS 1000", "OSTERA TS 1001", none, "The document number is different:\n  PDF:           OSTERA TS 1001\n  metadata.yaml: OSTERA TS 1000"},
		{"date", "2026-11-24", "2026-11-04", none, "The publication date is different:\n  PDF:           2026-11-04\n  metadata.yaml: 2026-11-24"},
		{"working group", "JSON Signature Scheme (JSS)", "JSON Signature (JSS)", none, "The working group is different:\n  PDF:           JSON Signature (JSS)"},
		{"author", "Bret Jordan, Individual", "Brett Jordan, Individual", none, "The authors are different"},
		{"obsoletes", "RFC 8785", "RFC 8784", none, "The obsoleted documents are different:\n  PDF:           RFC 8784"},
		{"extra", "RFC 8785", "RFC 8785, RFC 1", none, "The cover page has something that metadata.yaml does not have:\n  PDF:           , RFC 1"},
		{"citation", "ver. 1.0", "ver. 1.1", none, "The citation is different"},
		{"category", "Standards Track", "Informative", none, "The category is different"},
		{"keywords", "Deterministic Serialization", "Serialization", none, "The keywords are different"},
		{"title", "JSON Canonicalization Scheme (JCS)", "JSON Canonicalisation (JCS)", none, "The title at the top of the cover page is not"},
		{"type", "Technical Specification", "Technical Report", none, "The document type at the top of the cover page is not"},
		{"version", "Version 1.0", "Version 1.0.1", none, "The version at the top of the cover page is not exactly"},
		{"none", "RFC 8785", "None", func(m *Metadata, v *Version) { m.Obsoletes = nil }, ""},
		{"no table", "Category", "Klasse  ", none, "which starts with Category, was not found"},
		{"editors only in metadata", "", "", func(m *Metadata, v *Version) { v.Editors = []Person{{"A B", "C"}} }, "The editors are not on the cover page"},
		{"obsoletes only in the PDF", "", "", func(m *Metadata, v *Version) { m.Obsoletes = nil }, "obsoleted documents):\n  PDF:           RFC 8785"},
		{"one author missing", "", "", func(m *Metadata, v *Version) { v.Authors = v.Authors[:2] }, "PDF:           Samuel Erdtman, Spotify AB"},
	} {
		for _, cover := range covers {
			problems := coverProblems(t, cover, c.old, c.new, c.change)
			if c.want == "" && len(problems) == 0 || len(problems) == 1 && c.want != "" && strings.Contains(problems[0], c.want) {
				continue
			}
			t.Errorf("%s in %s: want %q, got:\n%s", c.name, cover, c.want, strings.Join(problems, "\n"))
		}
	}
}

// ------------------------------------------------------------------------
// Reading PDFs
// ------------------------------------------------------------------------

func TestReadPDF(t *testing.T) {
	facts, err := inspectPDF(testPDF("Name (X)", "Left\tRight (a) \\ b\n\nNext \u00a9 line", "Second page"))
	if err != nil {
		t.Fatal(err)
	}
	if facts.title != "Name (X)" || len(facts.pages) != 2 || !strings.Contains(facts.pages[1], "Second page") {
		t.Errorf("got %+v", facts)
	}
	lines := strings.Split(facts.pages[0], "\n")
	if f := strings.Fields(lines[0]); strings.Join(f, " ") != "Left Right (a) \\ b" || !strings.Contains(lines[0], "Left   ") {
		t.Errorf("the columns are %q", lines[0])
	}
	if !strings.Contains(facts.pages[0], "Next \u00a9 line") {
		t.Errorf("the page is %q", facts.pages[0])
	}

	for name, c := range map[string]struct {
		pdf  string
		want string
	}{
		"not a PDF": {"PK a Word file", "it is not a PDF"},
		"no text":   {string(testPDF("x", "")), "no text"},
		"no pages":  {"%PDF-1.4\n1 0 obj\n<</Title (x)>>\nendobj\n", "no pages"},
		"cut short": {string(testPDF("x", "Some text")[:200]), ""},
	} {
		if _, err := inspectPDF([]byte(c.pdf)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := inspectPDF(testPDFWith("x", "", " /Encrypt 1 0 R", "Some text")); !errors.Is(err, errEncrypted) {
		t.Errorf("encrypted: got %v", err)
	}
}

func TestReadPDFNeverPanics(t *testing.T) {
	// Any damage gives an error or some text, and always comes back.
	good := jesPDF()
	for i := 0; i < len(good); i += 7 {
		bad := append([]byte{}, good...)
		bad[i] ^= 0x2a
		inspectPDF(bad)
		inspectPDF(good[:i])
	}
}

func TestReadCompressedPDF(t *testing.T) {
	// Object streams, a character map, two byte codes, and a ligature.
	zip := func(body string) string {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write([]byte(body))
		w.Close()
		return z.String()
	}
	stream := func(n int, dict, body string) string {
		z := zip(body)
		return fmt.Sprintf("%d 0 obj\n<<%s /Filter /FlateDecode /Length %d>>\nstream\n%s\nendstream\nendobj\n", n, dict, len(z), z)
	}
	objects := []string{"<</Title <FEFF00410042>>>", "<</Pages 3 0 R>>", "<</Kids [5 0 R]>>",
		"<</Subtype /Type0 /ToUnicode 8 0 R /DescendantFonts [<</DW 500 /W [1 [600 700] 3 4 800]>>]>>", "<</Contents 7 0 R /Resources <</Font <</F 4 0 R>>>>>>"}
	index, body := "", ""
	for i, o := range objects {
		index += fmt.Sprintf("%d %d ", i+1, len(body))
		body += o + " "
	}
	pdf := "%PDF-1.5\n" + stream(6, fmt.Sprintf("/Type /ObjStm /N 5 /First %d", len(index)), index+body) +
		stream(7, "", "BT /F 10 Tf 40 700 Td <000100020003> Tj ET") +
		stream(8, "", "1 beginbfchar <0001> <0058> endbfchar 1 beginbfrange <0002> <0002> [<FB01>] <0003> <0004> <0079> endbfrange") +
		stream(9, "/Type /XRef /Root 2 0 R /Info 1 0 R", "")
	facts, err := inspectPDF([]byte(pdf))
	if err != nil || facts.title != "AB" || len(facts.pages) != 1 || strings.TrimSpace(facts.pages[0]) != "Xfiy" {
		t.Errorf("got %+v, %v", facts, err)
	}
}
