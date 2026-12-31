// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testOfficial is the official text of the test documents.
var testOfficial = map[string]string{
	"official-text/common/copyright.md":                    "Copyright \u00a9 [ 2027 ] OSTERA and the persons identified as the authors.\n",
	"official-text/common/notice.md":                       "This document is provided \"as is\" with\nno **warranties**.\n",
	"official-text/common/normative-terms.md":              "The key word \"MUST\" in this document means that it is a requirement.\n",
	"official-text/common/annex-note.md":                   "(This annex is normative.)\n",
	"official-text/standards-track/document-status.md":     "This Standards Track document is a product of OSTERA. Its status is at [ https://pub.ostera.org/<doc>/ ].\n",
	"official-text/informational-track/document-status.md": "This Informational Track document is a product of OSTERA.\n",
	"official-text/README.md":                              "Not an official text.\n",
	"official-text/common/README.md":                       "Not an official text.\n",
	"latex/notice.md":                                      "Not an official text.\n",
}

// officialArchive is a repository, the way GitHub sends it.
func officialArchive(files map[string]string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": "8c2f7fe0123456789"}})
	for name, text := range files {
		w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "draft-document-templates-main/" + name, Mode: 0o644, Size: int64(len(text))})
		w.Write([]byte(text))
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

func TestReadOfficial(t *testing.T) {
	o, err := readOfficial(officialArchive(testOfficial))
	if err != nil {
		t.Fatal(err)
	}
	if o.short() != "8c2f7fe" || len(o.texts) != 6 {
		t.Errorf("commit %q, %d texts: %v", o.short(), len(o.texts), o.texts)
	}
	if _, err := readOfficial(officialArchive(map[string]string{"README.md": "x"})); err == nil {
		t.Errorf("no error without official-text")
	}
}

func TestOfficialText(t *testing.T) {
	history := historyPage("2026-12-20")
	terms := "3 Normative Terms\nThe key word \"MUST\" in this document means that it is\na requirement.\n2"
	contents := "Table of Contents\nAnnex A Rules ........ 4\nAnnex B More Rules ........ 5\n1 Scope ........ 2\n3 Normative Terms ........ 2\n3"
	replace := func(text, old, new string) string {
		if !strings.Contains(text, old) {
			t.Fatalf("%q is not there", old)
		}
		return strings.Replace(text, old, new, 1)
	}
	for name, c := range map[string]struct {
		pages []string
		want  string // empty when it is right
	}{
		"right":             {[]string{jesCover(), "1 Scope\nText.\n" + terms, history}, ""},
		"without the terms": {[]string{jesCover(), history}, ""},
		"one word":          {[]string{replace(jesCover(), "with\nno", "with\nfew"), history}, "The Notice section does not have the current official text:\n  page 1, after \"This document is provided \"as is\" with\":\n    official: no warranties.\n    PDF:      few warr-"},
		"a word is missing": {[]string{jesCover(), replace("1 Scope\nText.\n"+terms, "key ", ""), history}, "The Normative Terms section does not have the current official text:\n  page 2, after \"The\":\n    official: key\n    PDF:      (nothing)"},
		"no notice":         {[]string{replace(jesCover(), "Notice\n", ""), history}, ""},
		"no notice at all":  {[]string{jesCover()[:strings.Index(jesCover(), "Notice\n")], history}, "There is no section called Notice, with the official text"},
		"annexes":           {[]string{jesCover(), "1 Scope\n" + terms, contents, "Annex A Rules\n(This annex is normative.)\nText.\n4", "Annex B More Rules\n(This annex is normative.)\n5", history}, ""},
		"an annex":          {[]string{jesCover(), "1 Scope\n" + terms, contents, "Annex A Rules\n(This annex is normative.)\nText.\n4", "Annex B More Rules\nText.\n5", history}, "Annex B More Rules does not have the official line below its heading:\n  (This annex is normative.)"},
	} {
		wrongs, _, all := checked(testPDF(jesTitle, c.pages...), publishNow, nil)
		var found []string
		for _, s := range wrongs {
			if !strings.Contains(s, "copyright year") {
				found = append(found, s)
			}
		}
		if c.want == "" && len(found) > 0 || c.want != "" && (len(found) != 1 || !strings.Contains(found[0], c.want)) {
			t.Errorf("%s: want %q, got:\n%s", name, c.want, all)
		}
	}
}

func TestOfficialTextIsNotThere(t *testing.T) {
	old := officialURL
	officialURL = "http://127.0.0.1:1/none"
	defer func() { officialURL = old }()
	if wrongs, _, all := checked(jesPDF(), publishNow, nil); len(wrongs) != 1 || !strings.Contains(wrongs[0], "could not be downloaded") {
		t.Errorf("a final document must not pass without the check:\n%s", all)
	}
}

func TestCheckPDF(t *testing.T) {
	root := publishFixture(t)
	dir := t.TempDir()
	put := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pdf := jesPDF()
	item := jesItem(pdf)
	record, _ := json.Marshal(item)
	recordPath := put("registry.json", record)
	sites(t, testHub, nil, wgSite(t, "jes", item, nil))
	draftPDF := func(note string) []byte {
		return testPDF("draft-ts-jordan-jes-02", jesCover(), "1 Scope\n"+note+"\nMore\n2")
	}

	regServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := os.ReadFile(filepath.Join(root, "registry.yaml"))
		w.Write(data)
	}))
	defer regServer.Close()
	old := registryURL
	registryURL = regServer.URL
	defer func() { registryURL = old }()

	for name, c := range map[string]struct {
		o    CheckOptions
		want []string
		not  []string
	}{
		"final": {CheckOptions{File: put("OSTERA-TS-1001-2026-JES-v1.0-en.pdf", pdf), Root: root},
			[]string{"Stage:          final", "/jss/work-items/jes/, version 1.0, draft 02", "commit 8c2f7fe", "ok      The front matter matches registry.yaml", "0 things to change"}, []string{"CHANGE"}},
		"any name": {CheckOptions{File: put("test.pdf", pdf), Root: root},
			[]string{"Stage:          final", "version 1.0, draft 02", "0 things to change"}, nil},
		"draft, without the repository": {CheckOptions{File: put("v1.0/draft-ts-jordan-jes-02.pdf", draftPDF("Text")), Record: recordPath, WG: "jss"},
			[]string{"Stage:          draft", "the registry.yaml of jes, version 1.0, draft 02", "ok      It does not have the number of another draft", "0 things to change"}, []string{"CHANGE", "revision history"}},
		"draft with the wrong number": {CheckOptions{File: put("b/draft-ts-jordan-jes-02.pdf", draftPDF("This is draft-ts-jordan-jes-01.")), Record: recordPath, WG: "jss", GitHub: true},
			[]string{"CHANGE  This is draft 02, but it has the number of another draft", "1 thing to change", "::warning file=", "title=CHANGE in the PDF::This is draft 02, but it has the number of another draft:%0A"}, nil},
		"draft as final": {CheckOptions{File: put("c/draft-ts-jordan-jes-02.pdf", draftPDF("Text")), Root: root, Stage: "final"},
			[]string{"Stage:          final", "CHANGE  The title inside the PDF"}, nil},
		"a new draft": {CheckOptions{File: put("draft-ts-jordan-jes-03.pdf", draftPDF("Text")), Record: recordPath, WG: "jss"},
			[]string{"draft 02, because draft 03 is not there yet"}, nil},
		"not a work item": {CheckOptions{File: put("draft-tn-abc-01.pdf", testPDF("x", "Something")), Root: root},
			[]string{"Compared with:  nothing, because no Working Group", "There is no section called Notice"}, nil},
	} {
		var out bytes.Buffer
		if err := CheckPDF(c.o, &out, publishNow); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, s := range c.want {
			if !strings.Contains(out.String(), s) {
				t.Errorf("%s: missing %q:\n%s", name, s, out.String())
			}
		}
		for _, s := range c.not {
			if strings.Contains(out.String(), s) {
				t.Errorf("%s: has %q:\n%s", name, s, out.String())
			}
		}
	}
	for _, o := range []CheckOptions{{File: filepath.Join(dir, "none.pdf"), Root: root}, {File: recordPath, Root: root}, {File: put("d.pdf", pdf), Root: root, Stage: "last"}} {
		if err := CheckPDF(o, &bytes.Buffer{}, publishNow); err == nil {
			t.Errorf("no error for %+v", o)
		}
	}
}
