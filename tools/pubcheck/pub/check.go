// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// check-pdf checks any PDF, anywhere on the computer, outside of the
// publication process. It uses the checks of make publish, changes
// nothing, and sends the PDF nowhere. The Secretariat runs it with make
// check-pdf in this repository. The Working Groups run it with the same
// command in theirs, and so do the checks of their pull requests, so there
// is only one set of checks.

// registryURL is registry.yaml, for a computer without this repository.
var registryURL = "https://raw.githubusercontent.com/OSTERA-org/publications/main/registry.yaml"

// CheckOptions says which PDF to check, and what is known about it.
type CheckOptions struct {
	File   string // the PDF
	Stage  string // draft, final, or empty to go by the name of the file
	ID     string // the short name, or empty to find it
	WG     string // the Working Group, such as jss or its name, with Record
	Record string // a registry.json to use, and not the one on wg.ostera.org
	Root   string // this repository, or empty when it is not there
	GitHub bool   // also write warnings for GitHub Actions
	Tool   string // the version of this program
}

var (
	draftFileRE = regexp.MustCompile(`^draft-([a-z]{2,3})-(?:[a-z][a-z0-9]*-)?([a-z][a-z0-9]*)-([0-9]{2,})(?:[^0-9].*)?$`)
	finalFileRE = regexp.MustCompile(`^OSTERA-([A-Z]{2,3})-[0-9]{4,}-[0-9]{4}-([A-Za-z][A-Za-z0-9]*)-v([0-9]+(?:\.[0-9]+)+)\b`)
	statusURLRE = regexp.MustCompile(`https://pub\.ostera\.org/([a-z][a-z0-9]*)/`)
	coverDateRE = regexp.MustCompile(`Publication Date\s+([0-9]{4}-[0-9]{2}-[0-9]{2})`)
	coverVerRE  = regexp.MustCompile(`(?m)^\s*Version\s+([0-9]+(?:\.[0-9]+)+)\s*$`)
	versionInRE = regexp.MustCompile(`^v([0-9]+(?:\.[0-9]+)+)$`)
)

// CheckPDF checks one PDF and writes what it found. The error is for a PDF
// that could not be checked, and not for something wrong in it.
func CheckPDF(o CheckOptions, out io.Writer, now time.Time) error {
	w := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }
	data, err := os.ReadFile(o.File)
	if err != nil {
		return err
	}
	facts, err := inspectPDF(data)
	if err != nil && len(facts.pages) == 0 && facts.title == "" {
		return fmt.Errorf("cannot read %s as a PDF: %v", o.File, err)
	}
	reg, err := registryFor(o.Root)
	if err != nil {
		return err
	}

	// What the name of the file says.
	base := filepath.Base(o.File)
	typ, id, version := "", o.ID, ""
	c := &checker{reg: reg, m: &Metadata{}, v: &Version{}, now: now, stage: finalStage}
	why := "The name of the file does not start with draft-"
	if x := draftFileRE.FindStringSubmatch(base); x != nil {
		c.stage, c.draft, typ = draftStage, x[3], strings.ToUpper(x[1])
		id = firstOf(id, x[2])
	} else if strings.HasPrefix(strings.ToLower(base), "draft") {
		c.stage = draftStage
	} else if x := finalFileRE.FindStringSubmatch(base); x != nil {
		typ, version = x[1], x[3]
		id = firstOf(id, strings.ToLower(x[2]))
	}
	if c.stage == draftStage {
		why = "The name of the file starts with draft"
	}
	switch o.Stage {
	case "":
	case "draft":
		c.stage, why = draftStage, ""
	case "final":
		c.stage, why = finalStage, ""
	default:
		return fmt.Errorf("the stage is draft or final, and not %q", o.Stage)
	}

	// What the document says.
	front := strings.Join(facts.pages[:min(3, len(facts.pages))], "\n")
	if x := statusURLRE.FindStringSubmatch(front); x != nil {
		id = firstOf(id, x[1])
	}
	if abs, err := filepath.Abs(o.File); err == nil && version == "" {
		if x := versionInRE.FindStringSubmatch(filepath.Base(filepath.Dir(abs))); x != nil {
			version = x[1]
		}
	}

	compared := c.useRecord(o, id, typ, version, base, facts)
	if c.stage == finalStage && c.v.Published == "" {
		if x := coverDateRE.FindStringSubmatch(front); x != nil {
			c.v.Published = x[1]
			c.v.Citation = withCitationDate(c.v.Citation, x[1])
		}
	}

	w("Checking %s\n\n", o.File)
	if c.stage == draftStage {
		w("  Stage:          draft")
	} else {
		w("  Stage:          final, ready to be published")
	}
	if why != "" {
		w(" (%s)", why)
	}
	w("\n  Compared with:  %s\n", compared)
	if official, err := loadOfficial(); err == nil {
		w("  Official text:  draft-document-templates, commit %s\n", official.short())
	}
	w("  Checked by:     pubcheck %s\n\n", firstOf(o.Tool, "(your copy of publications)"))

	found := c.run(data)
	changes := printFindings(out, found)
	looks := 0
	for _, f := range found {
		if f.status == look {
			looks++
		}
	}
	w("\n%s to change, %s to look at. Nothing was changed, and the PDF was not sent anywhere.\n", things(changes), things(looks))
	if o.GitHub {
		return writeGitHub(o.File, found, out)
	}
	return nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func things(n int) string {
	if n == 1 {
		return "1 thing"
	}
	return fmt.Sprintf("%d things", n)
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func registryFor(root string) (*Registry, error) {
	p := &Problems{}
	if root != "" {
		if reg := loadRegistry(root, p); reg != nil {
			return reg, nil
		}
		return nil, fmt.Errorf("cannot read registry.yaml; run make validate to see why")
	}
	data, err := download(registryURL)
	if err != nil {
		return nil, err
	}
	if reg := parseRegistry("registry.yaml", data, p); reg != nil {
		return reg, nil
	}
	return nil, fmt.Errorf("cannot read %s", registryURL)
}

// useRecord finds the record of the document, and says which one it is. A
// published version is compared with its metadata.yaml, and anything else
// with its work item.
func (c *checker) useRecord(o CheckOptions, id, typ, version, base string, facts pdfFacts) string {
	c.m.Shortname, c.v.Type, c.v.Version = id, typ, version
	if id == "" {
		return "nothing, because its short name is not known; give it with ID=jcs"
	}
	c.m.CanonicalURL = docURL(id)
	for _, e := range c.reg.Numbers {
		if e.Shortname == id && e.State != "retired" {
			c.m.Number = e.Number
		}
	}

	if version == "" && len(facts.pages) > 0 {
		if x := coverVerRE.FindStringSubmatch(facts.pages[0]); x != nil {
			version = x[1]
		}
	}
	c.v.Version = version
	c.m.Versions = []Version{*c.v}
	if o.Root != "" && o.Record == "" && c.stage == finalStage {
		path := docsDir + "/" + id + "/metadata.yaml"
		if data, err := os.ReadFile(filepath.Join(o.Root, path)); err == nil {
			if m := parseMetadata(path, data, &Problems{}); m != nil {
				for i := range m.Versions {
					if v := &m.Versions[i]; v.Version == version {
						c.m, c.v, c.source = m, v, "metadata.yaml"
						// Its copyright year is the one it was published in.
						if t, err := time.Parse("2006-01-02", v.Published); err == nil && isFile(filepath.Join(o.Root, docsDir, id, versionDir(version), sumsFile)) {
							c.now = t
						}
						return path + ", version " + version
					}
				}
			}
		}
	}

	var target workItemURL
	var item *wgItem
	where := "the work item"
	if o.Record != "" {
		data, err := os.ReadFile(o.Record)
		if err == nil {
			err = json.Unmarshal(data, &item)
		}
		if err != nil || item == nil {
			return fmt.Sprintf("nothing, because the record of %s could not be read (%v)", id, err)
		}
		target = workItemURL{wg: o.WG, id: id}
		where = "the registry.yaml of " + id
	} else {
		var err error
		if target, item, err = findWorkItem(id, c.reg); err != nil {
			return fmt.Sprintf("nothing, because %v", err)
		}
		where = target.page()
	}

	pl := &publication{target: target, item: item, typ: firstOf(item.Type, typ), number: c.m.Number}
	if x := numberIDRE.FindStringSubmatch(item.Number); x != nil {
		pl.number, _ = strconv.Atoi(x[2])
	}
	// The version and the draft: the draft with the name of the file, or
	// else the version that the file says, or else the newest one.
	name := strings.TrimSuffix(base, filepath.Ext(base))
	vi, di := -1, -1
	for i, v := range item.Versions {
		if v.Version == version {
			vi = i
		}
	}
	for i, v := range item.Versions {
		for k, d := range v.Drafts {
			if (d.Name == name || c.draft != "" && d.Draft == c.draft) && (vi < 0 || vi == i) {
				vi, di = i, k
			}
		}
	}
	if vi < 0 {
		vi = len(item.Versions) - 1
	}
	if vi < 0 || len(item.Versions[vi].Drafts) == 0 {
		return fmt.Sprintf("nothing, because %s has no drafts yet", where)
	}
	pl.version = item.Versions[vi]
	note := ""
	if di < 0 {
		di = len(pl.version.Drafts) - 1
		if c.draft != "" {
			note = fmt.Sprintf(", because draft %s is not there yet", c.draft)
		}
	}
	pl.draft = pl.version.Drafts[di]
	if c.stage == finalStage { // the citation of a draft keeps its own date
		pl.date = pl.version.Published
	}
	c.m = pl.metadata()
	c.v = &c.m.Versions[len(c.m.Versions)-1]
	c.source = "registry.yaml"
	return fmt.Sprintf("%s, version %s, draft %s%s", where, pl.version.Version, pl.draft.Draft, note)
}

// writeGitHub shows what was found on the pull request, as warnings, which
// never make the check fail, and in the summary of the job.
func writeGitHub(file string, found []finding, out io.Writer) error {
	escape := strings.NewReplacer("%", "%25", "\r", "", "\n", "%0A").Replace
	property := strings.NewReplacer("%", "%25", "\r", "", "\n", "%0A", ":", "%3A", ",", "%2C").Replace
	for _, f := range found {
		if f.status != ok {
			fmt.Fprintf(out, "::warning file=%s,title=%s::%s\n", property(file), property(string(f.status)+" in the PDF"), escape(f.text))
		}
	}
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return nil
	}
	s, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	fmt.Fprintf(s, "### %s\n\nThese are only warnings. They do not stop the draft.\n\n~~~text\n", filepath.Base(file))
	printFindings(s, found)
	fmt.Fprintf(s, "~~~\n\n")
	return s.Close()
}
