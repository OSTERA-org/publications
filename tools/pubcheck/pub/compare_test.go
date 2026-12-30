// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func compared(t *testing.T, old, new []byte) *comparison {
	t.Helper()
	c, err := comparePDFs(old, new)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestComparePDFs(t *testing.T) {
	one := "1 Scope\nThis is the first line of the text,\nand this is the second one.\n1"
	two := "2 Terms\nThere are no terms.\n2"
	old := testPDF("Draft", one, two)

	if c := compared(t, old, old); !c.same || len(c.edits) != 0 {
		t.Errorf("the same file: %+v", c)
	}
	// A new export, with other line breaks, is not a change of the text.
	moved := testPDF("Draft", strings.Replace(one, "text,\nand", "text, and\n", 1), two)
	if c := compared(t, old, moved); c.same || c.added+c.removed != 0 || len(c.edits) != 1 || !strings.Contains(c.edits[0].where, "another layout or size, on page 1") {
		t.Errorf("other line breaks: %+v", c)
	}
	// Every kind of edit is listed, with its page and the text before it.
	c := compared(t, old, testPDF("Final", strings.Replace(one, "second", "last", 1), strings.Replace(two, "no terms", "no new terms", 1)))
	want := []pdfEdit{
		{where: "The title inside the PDF", old: "Draft", new: "Final"},
		{where: "Page 1", before: "line of the text, and this is the", old: "second", new: "last"},
		{where: "Page 2", before: "the last one. 2 Terms There are no", new: "new"},
	}
	if fmt.Sprint(c.edits) != fmt.Sprint(want) || c.removed != 1 || c.added != 2 {
		t.Errorf("got  %+v\nwant %+v", c.edits, want)
	}
	// Removed at the very end, and a removed page.
	c = compared(t, old, testPDF("Draft", one))
	if len(c.edits) != 2 || c.edits[0].where != "The number of pages" || c.edits[1].old != "2 Terms There are no terms." {
		t.Errorf("a removed page: %+v", c.edits)
	}
	// Completely different documents end, and say so.
	var x, y strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&x, "a%d\n", i)
		fmt.Fprintf(&y, "b%d\n", i)
	}
	if c := compared(t, testPDF("Draft", x.String()), testPDF("Draft", y.String())); !c.tooMany || !c.large() {
		t.Errorf("different documents: too many is %v", c.tooMany)
	}
}

// The runs always turn a into b.
func TestDiffWords(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 3000 {
		words := func() (list []pageWord) {
			for range r.Intn(14) {
				list = append(list, pageWord{string(rune('a' + r.Intn(4))), 1})
			}
			return
		}
		a, b := words(), words()
		runs, all := diffWords(a, b)
		var got []pageWord
		at := 0
		for _, x := range runs {
			got = append(got, a[at:x.a0]...)
			if len(got) != x.b0 {
				t.Fatalf("%v to %v: %v is in the wrong place", a, b, x)
			}
			got = append(got, b[x.b0:x.b1]...)
			at = x.a1
		}
		got = append(got, a[at:]...)
		if !all || fmt.Sprint(got) != fmt.Sprint(b) {
			t.Fatalf("%v to %v: got %v with %v", a, b, got, runs)
		}
	}
}

func TestPublishWritesTheChanges(t *testing.T) {
	root, _, _ := prepared(t, nil)
	name := "docs/jes/v1.0/OSTERA-TS-1001-2026-JES-v1.0-en.pdf"
	write(t, root, name, string(testPDF(jesTitle, jesCover(), "1 Scope\nUse `this`.\n1", historyPage("2026-12-20"))))
	var out bytes.Buffer
	if err := Publish(root, "", strings.NewReader("no\n"), &out, publishNow, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	list := readText(t, root, "changes-jes-v1.0.md")
	for _, s := range []string{
		"## Changes to JES v1.0 Before Publication\n",
		"[draft-ts-jordan-jes-02.pdf](http",
		"* **Publication date:** 2026-12-20\n",
		"\n```diff\n+ 1 Scope Use `this`.\n```\n",
	} {
		if !strings.Contains(list, s) {
			t.Errorf("the list is missing %q:\n%s", s, list)
		}
	}
	// When the draft cannot be downloaded, it says so, and does not stop.
	lookupSiteURL = "http://127.0.0.1:1"
	out.Reset()
	if err := Publish(root, "", strings.NewReader("no\n"), &out, publishNow, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "LOOK    It could not be compared") || !strings.Contains(out.String(), "Is the PDF final? (yes or no)") {
		t.Errorf("output:\n%s", out.String())
	}
}
