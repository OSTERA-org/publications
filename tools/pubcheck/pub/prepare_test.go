// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// prepared is a repository with jes 1.0 prepared, and its folder.
func prepared(t *testing.T, change func(map[string]any)) (root, folder string, out *bytes.Buffer) {
	t.Helper()
	root = publishFixture(t)
	pdf := []byte("%PDF jes 02\n")
	item := jesItem(pdf)
	if change != nil {
		change(item)
	}
	srv := wgSite(t, "jes", item, map[string][]byte{"v1.0/draft-ts-jordan-jes-02.pdf": pdf})
	sites(t, testHub, nil, srv)
	out = &bytes.Buffer{}
	if err := Prepare(root, "jes", strings.NewReader("\n\n"), out, publishNow); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return root, filepath.Join(root, "docs", "jes", "v1.0"), out
}

func TestPrepareStopsBeforePublishing(t *testing.T) {
	root, folder, out := prepared(t, nil)
	if head, _ := git(root, "log", "-1", "--format=%s"); strings.TrimSpace(head) != "assign 1001" {
		t.Errorf("prepare committed something: %q", head)
	}
	entries, _ := os.ReadDir(folder)
	if len(entries) != 1 || entries[0].Name() != "OSTERA-TS-1001-2026-JES-v1.0-en.pdf" {
		t.Errorf("the folder should only have the PDF, with its published name: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "jes", "index.md")); err == nil {
		t.Errorf("prepare wrote a page")
	}
	for _, s := range []string{
		"docs/jes/v1.0/OSTERA-TS-1001-2026-JES-v1.0-en.pdf",
		"Title:             JSON Encryption Scheme (JES)",
		"Document type:     Technical Specification",
		"Document number:   OSTERA TS 1001",
		"Publication date:  2026-12-20",
		"CHANGE  The title inside the PDF",
		"ok      The citation has the right number, version, date, and address",
		"make publish ID=jes",
		"git clean -fd -- docs/jes",
	} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output is missing %q:\n%s", s, out.String())
		}
	}
}

func TestUndoInstructionsWork(t *testing.T) {
	root, _, out := prepared(t, nil)
	_, undo, _ := strings.Cut(out.String(), "undo everything:\n\n")
	for _, line := range strings.Split(strings.TrimSpace(undo), "\n") {
		if _, err := git(root, strings.Fields(line)[1:]...); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
	}
	if status, _ := git(root, "status", "--porcelain"); status != "" {
		t.Errorf("changes are left:\n%s", status)
	}
	if b, _ := git(root, "branch", "--list"); strings.TrimSpace(b) != "* main" {
		t.Errorf("branches: %q", b)
	}
}

func TestPublishTheEditedPDF(t *testing.T) {
	root, folder, _ := prepared(t, nil)
	// The final PDF is a new file, saved under a name of its own.
	old := filepath.Join(folder, "OSTERA-TS-1001-2026-JES-v1.0-en.pdf")
	final := []byte("%PDF-1.4\n1 0 obj\n<</Title (OSTERA TS 1001: JSON Encryption Scheme \\(JES\\))>>\nendobj\ntrailer <</Info 1 0 R>>\n")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "My final export.pdf"), final, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Publish(root, "", strings.NewReader("\nyes\nyes\n"), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got, _ := os.ReadFile(old); !bytes.Equal(got, final) {
		t.Errorf("the published PDF is not the final one")
	}
	for _, s := range []string{"Rename it?", "It was changed after draft-ts-jordan-jes-02.pdf", "ok      The title inside the PDF is \"OSTERA TS 1001: JSON Encryption Scheme (JES)\""} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output is missing %q:\n%s", s, out.String())
		}
	}
	if p := validate(root); p.Len() != 0 {
		t.Errorf("problems: %+v", p.list)
	}
	if status, _ := git(root, "status", "--porcelain"); status != "" {
		t.Errorf("not everything was committed:\n%s", status)
	}

	// Until it is merged, the PDF can still be replaced.
	if err := os.WriteFile(old, append(final, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Publish(root, "jes", strings.NewReader("yes\nyes\n"), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if p := validate(root); p.Len() != 0 {
		t.Errorf("problems after replacing the PDF: %+v", p.list)
	}
}

func TestPublishAfterChangingTheDate(t *testing.T) {
	// A date in another year changes the published name too.
	root, folder, _ := prepared(t, nil)
	edit(t, root, "docs/jes/metadata.yaml", "    published: 2026-12-20\n", "    published: 2027-01-05\n")
	var out bytes.Buffer
	if err := Publish(root, "", strings.NewReader("\nyes\nyes\n"), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(folder, "OSTERA-TS-1001-2027-JES-v1.0-en.pdf")); err != nil {
		t.Error(err)
	}
	if !strings.Contains(out.String(), "CHANGE  The citation has 2026-12-20, but the publication date is 2027-01-05") {
		t.Errorf("the citation was not called out:\n%s", out.String())
	}
}

func TestPublishNeedsPrepare(t *testing.T) {
	root := publishFixture(t)
	var out bytes.Buffer
	if err := Publish(root, "jes", strings.NewReader("yes\nyes\n"), &out); err == nil || !strings.Contains(err.Error(), "run make prepare first") {
		t.Errorf("on main: %v", err)
	}
	if _, err := git(root, "switch", "-c", "other"); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, "jes", strings.NewReader("yes\nyes\n"), &out); err == nil || !strings.Contains(err.Error(), "no new version of jes is prepared") {
		t.Errorf("on another branch: %v", err)
	}
	root, folder, _ := prepared(t, nil)
	name := filepath.Join(folder, "OSTERA-TS-1001-2026-JES-v1.0-en.pdf")
	if err := os.WriteFile(name, []byte("PK a Word file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, "", strings.NewReader("yes\nyes\n"), &out); err == nil || !strings.Contains(err.Error(), "is not a PDF") {
		t.Errorf("not a PDF: %v", err)
	}
	os.Remove(name)
	if err := Publish(root, "", strings.NewReader("yes\nyes\n"), &out); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("no PDF: %v", err)
	}
}

func TestPrepareUsesTheAssignedNumber(t *testing.T) {
	// The Secretariat assigned the number, but the chairs did not record it.
	_, _, out := prepared(t, func(item map[string]any) { item["number"] = "" })
	if !strings.Contains(out.String(), "Document number:   OSTERA TS 1001") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestPDFTitle(t *testing.T) {
	stream := func(body string) string {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write([]byte(body))
		w.Close()
		return z.String()
	}
	objects := "7 0 9 20 <</Creator (x)>>     <</Title (Inside a stream)>>"
	compressed := fmt.Sprintf("%%PDF-1.5\n5 0 obj\n<</Type /ObjStm /N 2 /First 9 /Filter /FlateDecode>>\nstream\n%s\nendstream\nendobj\n6 0 obj\n<</Type /XRef /Info 9 0 R>>", stream(objects))
	for name, c := range map[string]struct {
		pdf, want string
		found     bool
	}{
		"plain":        {"%PDF\n1 0 obj\n<</Title (Name \\(X\\) (y) \\101)>>\nendobj\ntrailer<</Info 1 0 R>>", "Name (X) (y) A", true},
		"utf-16":       {"%PDF\n1 0 obj\n<</Title <FEFF00410042>>>\nendobj\ntrailer<</Info 1 0 R>>", "AB", true},
		"edited later": {"%PDF\n1 0 obj\n<</Title (old)>>\nendobj\ntrailer<</Info 1 0 R>>\n1 0 obj\n<</Title (new)>>\nendobj\ntrailer<</Info 1 0 R>>", "new", true},
		"compressed":   {compressed, "Inside a stream", true},
		"empty":        {"%PDF\n1 0 obj\n<</Title ()>>\nendobj\ntrailer<</Info 1 0 R>>", "", false},
		"none":         {"%PDF\n", "", false},
		"bookmark":     {"%PDF\n1 0 obj\n<</Author (x)>>\nendobj\n2 0 obj\n<</Title (Chapter)>>\nendobj\ntrailer<</Info 1 0 R>>", "", false},
	} {
		if got, found := pdfTitle([]byte(c.pdf)); got != c.want || found != c.found {
			t.Errorf("%s: got %q, %v; want %q, %v", name, got, found, c.want, c.found)
		}
	}
}
