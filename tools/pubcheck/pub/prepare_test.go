// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// prepared is a repository with jes 1.0 prepared, and its folder.
func prepared(t *testing.T, change func(map[string]any)) (root, folder string, out *bytes.Buffer) {
	t.Helper()
	root = publishFixture(t)
	pdf := jesPDF()
	item := jesItem(pdf)
	if change != nil {
		change(item)
	}
	srv := wgSite(t, "jes", item, map[string][]byte{"v1.0/draft-ts-jordan-jes-02.pdf": pdf})
	sites(t, testHub, nil, srv)
	out = &bytes.Buffer{}
	if err := Prepare(root, "jes", strings.NewReader("2026-12-20\n"), out, publishNow); err != nil {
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
		"ok      The citation has the right title, authors, number, version, date, and address",
		"ok      The front matter matches metadata.yaml",
		"make publish ID=jes",
		"git clean -fd docs/jes",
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
}

func TestPublishTheEditedPDF(t *testing.T) {
	root, folder, _ := prepared(t, nil)
	// The final PDF is a new file, saved under a name of its own.
	old := filepath.Join(folder, "OSTERA-TS-1001-2026-JES-v1.0-en.pdf")
	final := testPDF(jesTitle, jesCover(), "1 Scope\nA typo was fixed.\n1", historyPage("2026-12-20"))
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "My final export.pdf"), final, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Publish(root, "", strings.NewReader("\nyes\n"), &out, publishNow, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got, _ := os.ReadFile(old); !bytes.Equal(got, final) {
		t.Errorf("the published PDF is not the final one")
	}
	for _, s := range []string{"Rename it?", "Changed since the approved draft, draft-ts-jordan-jes-02.pdf", "added:   1 Scope A typo was fixed.", "are these 2 changes right?", "ok      The title inside the PDF is \"OSTERA TS 1001: JSON Encryption Scheme (JES)\""} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output is missing %q:\n%s", s, out.String())
		}
	}
	if p := validate(root); p.Len() != 0 {
		t.Errorf("problems: %+v", p.list)
	}

	// Until it is on GitHub, the PDF can still be replaced, even after a
	// commit on a branch.
	if _, err := git(root, "switch", "-q", "-c", "my-branch"); err != nil {
		t.Fatal(err)
	}
	commitAsPrinted(t, root, out.String())
	if status, _ := git(root, "status", "--porcelain"); status != "" {
		t.Errorf("not everything was committed:\n%s", status)
	}
	if err := os.WriteFile(old, append(final, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Publish(root, "jes", strings.NewReader("yes\n"), &out, publishNow, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if p := validate(root); p.Len() != 0 {
		t.Errorf("problems after replacing the PDF: %+v", p.list)
	}
	if !strings.Contains(out.String(), "git push -u origin my-branch") || !strings.Contains(out.String(), "open a pull request") {
		t.Errorf("on a branch, the output should say to open a pull request:\n%s", out.String())
	}
}

func TestPublishAfterChangingTheDate(t *testing.T) {
	// A date in another year changes the published name too. The PDF still
	// has the old date in four places, so it is not published.
	root, folder, _ := prepared(t, nil)
	edit(t, root, "docs/jes/metadata.yaml", "    published: 2026-12-20\n", "    published: 2027-01-05\n")
	var out bytes.Buffer
	err := Publish(root, "", strings.NewReader("\nyes\n"), &out, publishNow, false)
	if err == nil || !strings.Contains(err.Error(), "3 things are marked CHANGE; nothing was published") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(folder, "OSTERA-TS-1001-2027-JES-v1.0-en.pdf")); err != nil {
		t.Error(err)
	}
}

func TestPublishStopsUnlessForced(t *testing.T) {
	root, folder, _ := prepared(t, nil)
	name := filepath.Join(folder, "OSTERA-TS-1001-2026-JES-v1.0-en.pdf")
	if err := os.WriteFile(name, testPDF("draft-ts-jordan-jes-02", jesCover(), historyPage("2026-12-20")), 0o644); err != nil {
		t.Fatal(err)
	}
	// It does not ask, and does not offer a way around it.
	var out bytes.Buffer
	err := Publish(root, "", strings.NewReader("yes\nyes\n"), &out, publishNow, false)
	if err == nil || !strings.Contains(err.Error(), "1 thing is marked CHANGE; nothing was published") {
		t.Errorf("got %v", err)
	}
	if strings.Contains(out.String(), "(yes or no)") || strings.Contains(out.String(), "FORCE") {
		t.Errorf("output:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(folder, "SHA512SUMS")); err == nil {
		t.Errorf("the checksums were written")
	}
	// With force, it still asks, and then it is published.
	out.Reset()
	if err := Publish(root, "", strings.NewReader("yes\n"), &out, publishNow, true); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "FORCE: 1 thing is marked CHANGE. Publish it anyway?") {
		t.Errorf("output:\n%s", out.String())
	}
	if p := validate(root); p.Len() != 0 {
		t.Errorf("problems: %+v", p.list)
	}
}

func TestPublishNeedsPrepare(t *testing.T) {
	root := publishFixture(t)
	var out bytes.Buffer
	if err := Publish(root, "jes", strings.NewReader("yes\n"), &out, publishNow, false); err == nil || !strings.Contains(err.Error(), "run make prepare first") {
		t.Errorf("nothing prepared: %v", err)
	}
	root, folder, _ := prepared(t, nil)
	name := filepath.Join(folder, "OSTERA-TS-1001-2026-JES-v1.0-en.pdf")
	if err := os.WriteFile(name, []byte("PK a Word file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, "", strings.NewReader("yes\n"), &out, publishNow, false); err == nil || !strings.Contains(err.Error(), "is not a PDF") {
		t.Errorf("not a PDF: %v", err)
	}
	os.Remove(name)
	if err := Publish(root, "", strings.NewReader("yes\n"), &out, publishNow, false); err == nil || !strings.Contains(err.Error(), "is missing") {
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

// Everything that make prepare wrote was committed and pushed to main too
// early. It is not published yet, so make publish still finishes it, with
// another PDF. After that, the PDF can never change.
func TestPublishAfterPushingTooEarly(t *testing.T) {
	root, _, _ := prepared(t, nil)
	commit := func(message string) {
		t.Helper()
		if _, err := git(root, "add", "-A"); err != nil {
			t.Fatal(err)
		}
		if _, err := git(root, "-c", "user.name=t", "-c", "user.email=t@example.org", "commit", "-qm", message); err != nil {
			t.Fatal(err)
		}
	}
	commit("too early")
	name := "docs/jes/v1.0/OSTERA-TS-1001-2026-JES-v1.0-en.pdf"
	final := string(testPDF(jesTitle, jesCover(), "1 Scope\nA typo was fixed.\n1", historyPage("2026-12-20")))
	write(t, root, name, final)
	var out bytes.Buffer
	if err := Publish(root, "jes", strings.NewReader("yes\n"), &out, publishNow, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	commit("publish jes v1.0")
	p := &Problems{}
	if err := checkHistory(root, "HEAD~1", p); err != nil || p.Len() != 0 {
		t.Errorf("%v %+v", err, p.list)
	}
	if err := Publish(root, "jes", strings.NewReader("yes\n"), &out, publishNow, false); err == nil || !strings.Contains(err.Error(), "no new version of jes is prepared") {
		t.Errorf("published twice: %v", err)
	}
	write(t, root, name, final+"\n")
	if err := checkHistory(root, "HEAD", p); err != nil || p.Len() != 1 {
		t.Errorf("a published PDF was changed: %v %+v", err, p.list)
	}
}

// The approval can come before the Public Review closes, but the
// publication cannot.
func TestPublicationDate(t *testing.T) {
	for date, want := range map[string]string{
		"2026-11-04": "before the approval on 2026-11-05",
		"2026-11-30": "not after the Public Review of draft 02, which closed on 2026-11-30",
		"2026-12-01": "",
		"":           "", // today
	} {
		root := publishFixture(t)
		pdf := jesPDF()
		item := jesItem(pdf)
		item["versions"].([]any)[0].(map[string]any)["approved"] = map[string]any{"draft": "02", "date": "2026-11-05"}
		sites(t, testHub, nil, wgSite(t, "jes", item, map[string][]byte{"v1.0/draft-ts-jordan-jes-02.pdf": pdf}))
		var out bytes.Buffer
		err := Prepare(root, "jes", strings.NewReader(date+"\n"), &out, publishNow)
		if want == "" {
			if date == "" {
				date = publishNow.Format("2006-01-02")
			}
			if err != nil || !strings.Contains(readText(t, root, "docs/jes/metadata.yaml"), "    published: "+date+"\n") || citationDate(strings.Join(strings.Fields(readText(t, root, "docs/jes/metadata.yaml")), " ")) != date {
				t.Errorf("%s: %v\n%s", date, err, out.String())
			}
		} else if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", date, err, want)
		}
	}
}
