// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"strings"
	"testing"
)

// The download buttons and the location on GitHub are on both pages, and
// the files come before the details.
func TestDownloadButtons(t *testing.T) {
	_, m, v := jcsFront()
	v.Status, v.Languages, v.Formats = "published", []string{"en"}, []string{"pdf"}
	m.AuthoritativeLanguage, m.AuthoritativeFormat = "en", "pdf"
	m.Versions = []Version{*v}
	reg, _, _ := jcsFront()
	d := Document{Dir: "docs/jcs", Meta: m}
	s := &site{reg: reg, docs: []Document{d}}
	inOrder := func(name, page string, want ...string) {
		t.Helper()
		rest := page
		for _, x := range want {
			_, after, found := strings.Cut(rest, x)
			if !found {
				t.Errorf("%s: %q is missing, or not in this order:\n%s", name, x, page)
				return
			}
			rest = after
		}
	}
	inOrder("version", versionPage(s, d, &m.Versions[0]),
		"## Download\n", "[Download PDF](/jcs/v1.0/OSTERA-TS-1000-", "{: .button .button--primary download=\"\"}", "[Open in Browser](/jcs/v1.0/OSTERA-TS-1000-", "SHA512SUMS",
		"## Document Details\n", "**Permanent Address:** <https://pub.ostera.org/jcs/v1.0/>\n* **GitHub Location:** <https://github.com/OSTERA-org/publications/tree/main/docs/jcs/v1.0>", "## Verifying a File")
	inOrder("document", documentPage(s, d),
		"## Download\n", "[Download Version 1.0 PDF](/jcs/v1.0/OSTERA-TS-1000-", "## Document Details\n", "**GitHub Location:** <https://github.com/OSTERA-org/publications/tree/main/docs/jcs>", "## Versions")

	m.Versions[0].Status = "withdrawn"
	inOrder("withdrawn", versionPage(s, d, &m.Versions[0]), "has been withdrawn", "## Download\n", ".button--secondary download")
	if page := documentPage(s, d); strings.Contains(page, "## Download") {
		t.Errorf("a withdrawn version is offered as the latest:\n%s", page)
	}
}
