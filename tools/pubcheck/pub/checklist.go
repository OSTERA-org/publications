// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// The checklist is what the Secretariat compares the final PDF with before
// it is published. Its values come from metadata.yaml. Everything that can
// be checked is checked (see checks.go), and called out.

// printChecklist writes what the PDF must say, and what looks wrong. It
// returns how many things are marked CHANGE.
func printChecklist(out io.Writer, reg *Registry, m *Metadata, v *Version, pdf []byte, now time.Time) int {
	w := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }
	row := func(label, value string) {
		if value != "" {
			w("  %-18s %s\n", label+":", strings.TrimSpace(value))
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
	row("Version", v.Version+", under the title and in the table")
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
	row("Copyright year", strconv.Itoa(now.Year()))
	row("Permanent address", m.CanonicalURL)
	row("Citation", v.Citation)

	w("\nChecked for you:\n\n")
	changes := printFindings(out, checkPDF(reg, m, v, pdf, now))
	printByHand(out)
	return changes
}

// printFindings writes what was found, and returns how many are CHANGE.
func printFindings(out io.Writer, list []finding) int {
	changes := 0
	for _, want := range []status{ok, look, wrong} { // what to fix goes last
		for _, c := range list {
			if c.status != want {
				continue
			}
			if c.status == wrong {
				changes++
			}
			fmt.Fprintf(out, "  %-7s %s\n", c.status, strings.ReplaceAll(c.text, "\n", "\n"+strings.Repeat(" ", 10)))
		}
	}

	return changes
}

func printByHand(out io.Writer) {
	w := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }
	w("\nThis tool cannot check these, so please look yourself:\n\n")
	w("  * the abstract\n")
	w("  * highlighted or colored text, tables, and pictures\n")
}

func peopleOrEmpty(list []Person) string {
	if len(list) == 0 {
		return ""
	}
	return people(list)
}

// status is the result of one check.
type status string

const (
	ok    status = "ok"     // it is right
	look  status = "LOOK"   // it may be right, and a person needs to decide
	wrong status = "CHANGE" // it is wrong, and stops the publication
)

type finding struct {
	status status
	text   string
}
