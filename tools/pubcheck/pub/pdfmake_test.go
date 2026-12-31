// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"fmt"
	"strings"
)

// testPDF makes a small PDF. In a page, each line is one line of text, and
// a tab starts the second column.
func testPDF(title string, pages ...string) []byte {
	return testPDFWith(title, "", "", pages...)
}

// testPDFWith also gives the last page annotations, and adds text to the
// trailer.
func testPDFWith(title, annots, trailer string, pages ...string) []byte {
	escape := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)", "\u00a9", "\\251").Replace
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	fmt.Fprintf(&b, "1 0 obj\n<</Title (%s)>>\nendobj\n", escape(title))
	b.WriteString("2 0 obj\n<</Type /Catalog /Pages 3 0 R>>\nendobj\n4 0 obj\n<</Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding /FirstChar 32 /Widths [" + strings.Repeat("600 ", 224) + "]>>\nendobj\n")
	var kids []string
	for i, page := range pages {
		var c strings.Builder
		c.WriteString("BT /F1 10 Tf\n")
		for k, line := range strings.Split(strings.TrimRight(page, "\n"), "\n") {
			for col, part := range strings.SplitN(line, "\t", 2) {
				if part != "" {
					fmt.Fprintf(&c, "1 0 0 1 %d %d Tm (%s) Tj\n", 40+col*160, 780-14*k, escape(part))
				}
			}
		}
		c.WriteString("ET\n")
		n := 10 + 2*i
		extra := ""
		if i == len(pages)-1 && annots != "" {
			extra = " /Annots [" + annots + "]"
		}
		fmt.Fprintf(&b, "%d 0 obj\n<</Type /Page /Parent 3 0 R /Contents %d 0 R%s>>\nendobj\n%d 0 obj\n<</Length %d>>\nstream\n%s\nendstream\nendobj\n", n, n+1, extra, n+1, c.Len(), c.String())
		kids = append(kids, fmt.Sprintf("%d 0 R", n))
	}
	fmt.Fprintf(&b, "3 0 obj\n<</Type /Pages /Resources <</Font <</F1 4 0 R>>>> /Count %d /Kids [%s]>>\nendobj\ntrailer\n<</Root 2 0 R /Info 1 0 R%s>>\n%%%%EOF\n", len(pages), strings.Join(kids, " "), trailer)
	return b.Bytes()
}

// coverPage is the cover page of the OSTERA templates. The rows that are
// empty are left out.
func coverPage(title, number, version, date, authors, editors, obsoletes, citation, keywords, address string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Technical Specification\n\n%s\n\nVersion %s\n\n", title, version)
	row := func(label, value string) {
		for value != "" {
			line := value
			if n := strings.Index(value, "\n"); n >= 0 {
				line, value = value[:n], value[n+1:]
			} else if len(value) > 60 {
				n := strings.LastIndex(value[:60], " ")
				line, value = value[:n], value[n+1:]
			} else {
				value = ""
			}
			fmt.Fprintf(&b, "%s\t%s\n", label, line)
			label = ""
		}
	}
	row("Category", "Standards Track")
	row("Document Number", number)
	row("Version", version)
	row("Publication Date", date)
	row("Working Group", "JSON Signature Scheme (JSS)")
	row("Authors", authors)
	row("Editors", editors)
	row("Obsoletes", obsoletes)
	row("Citation Format", citation)
	row("Abstract", "This document explains something.")
	row("Keywords", keywords)
	fmt.Fprintf(&b, "\nDocument Status\nThis Standards Track document is a product of OSTERA. Its status is\nat %s.\n\nCopyright\nCopyright \u00a9 2027 OSTERA and the persons identified as the authors.\n\nNotice\nThis document is provided \"as is\" with\nno warr-\nanties.\n", address)
	return b.String()
}

func historyPage(date string) string {
	return "Appendix 2 Changes\n\nRevision History\n" + date + " First version\n\n2\n"
}

const jesTitle = "OSTERA TS 1001: JSON Encryption Scheme (JES)"

func jesCover() string {
	return coverPage("JSON Encryption Scheme (JES)", "OSTERA TS 1001", "1.0", "2026-12-20", "Bret Jordan, Individual", "Anders Rundgren, Individual", "IETF RFC 7516", jesCitation, "DEMO, Encryption, JSON", "https://pub.ostera.org/jes/")
}

// jesPDF is a draft of JES that passes every check.
func jesPDF() []byte { return testPDF(jesTitle, jesCover(), historyPage("2026-12-20")) }
