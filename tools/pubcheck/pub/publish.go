// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 OSTERA

package pub

import (
	"bufio"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Publishing has two steps, because the approved draft and the published
// document are two different files: Prepare gets everything ready, the
// Secretariat checks and finishes the PDF, and then Publish publishes it.
// Neither of them changes anything in git: they never create a branch, add,
// commit, or push. They only read from it, and print the commands to use.

// Prepare starts the publication of one approved draft from its Working
// Group site. Given the short name of a work item, such as jcs, or the
// address of its page, such as https://wg.ostera.org/jss/work-items/jcs/,
// or of one of its draft pages, such as
// https://wg.ostera.org/jss/work-items/jcs/v1.0/02/, or nothing, in which
// case it asks for the short name, it:
//
//  1. finds the work item on wg.ostera.org, and reads its registry.json,
//  2. checks that the draft is ready: it is the latest draft of its
//     version, the version had a Working Group Last Call of at least 14 days
//     and a Public Review of at least 30 days, each closed and not
//     withdrawn, the draft was approved on or after its release, and its
//     number is reserved or assigned to this work item in registry.yaml
//     (or, when registry.yaml does not have it yet, it is the next free
//     number in its range, and is added),
//  3. asks for the publication date (the date in the document, suggesting
//     today), which cannot be before the approval, or before the last
//     Last Call or Public Review closed,
//  4. downloads the PDF, checks its SHA-512 sum against the working group
//     site, and saves it under its published name,
//  5. writes docs/<shortname>/metadata.yaml and the number's state in
//     registry.yaml (adding the number when it is new),
//  6. shows what to check in the PDF, and stops.
//
// It writes no checksums and no pages, so the PDF and
// metadata.yaml can still be changed. Publish does the rest. Only the PDF
// is published. The other formats stay on the working group site.
func Prepare(root, address string, in io.Reader, out io.Writer, now time.Time) error {
	ask := newAsker(in, out)
	say := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }

	p := &Problems{}
	reg := loadRegistry(root, p)
	if reg == nil {
		return fmt.Errorf("cannot read registry.yaml: fix it first")
	}

	// 1. The work item, from its Working Group site: from its short name,
	// or its page.
	target, item, err := workItemFor(address, reg, ask, true)
	if err != nil {
		return err
	}

	// 2. Is the draft ready?
	plan := planPublication(root, reg, target, item, now, p)
	if p.Len() > 0 {
		say("This draft cannot be published yet:\n\n")
		p.Print(out)
		return fmt.Errorf("%d problem(s) found; nothing was changed", p.Len())
	}

	say("Preparing %s, Version %s, from %s\n", plan.identifier, plan.version.Version, plan.draft.Name)
	say("  %s\n\n", target.draftPage(plan.version.Version, plan.draft.Draft))

	// 3. The publication date.
	if plan.version.Approved != nil {
		say("It was approved on %s. The publication date can be later.\n", plan.version.Approved.Date)
	}
	date := ask.text("Publication date, the date in the document (yyyy-mm-dd)", plan.date)
	if !validDate(date) {
		return fmt.Errorf("%q is not a date in yyyy-mm-dd form; nothing was changed", date)
	}
	if why := plan.tooEarly(date); why != "" {
		return fmt.Errorf("the publication date, %s, is %s; nothing was changed", date, why)
	}
	plan.date = date
	if d := citationDate(plan.draft.Citation); d != "" && d != date {
		say("\nThe citation of the draft has another date, %s, so its date is changed to\n%s in metadata.yaml. Change it in the PDF too, and ask the chairs to change\nit after citation: in the work item's registry.yaml.\n", d, date)
	}
	if dirty, err := changedFiles(root, publicationPaths(target.id)); err != nil {
		return err
	} else if len(dirty) > 0 {
		return fmt.Errorf("these files already have changes; commit or discard them first, and nothing was changed:\n  %s", strings.Join(dirty, "\n  "))
	}
	// 4. The PDF.
	pdfURL := target.fileURL(plan.version.Version, plan.pdf.Name)
	data, err := download(pdfURL)
	if err != nil {
		return err
	}
	sum := sha512.Sum512(data)
	if got := hex.EncodeToString(sum[:]); got != plan.pdf.Sha512 {
		return fmt.Errorf("%s does not match its SHA-512 sum on the working group site; nothing was changed", pdfURL)
	}
	pdfPath := filepath.Join(root, filepath.FromSlash(plan.pdfPath()))
	if err := os.MkdirAll(filepath.Dir(pdfPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(pdfPath, data, 0o644); err != nil {
		return err
	}

	// 5. Metadata, and registry.
	m := plan.metadata()
	if err := plan.write(root); err != nil {
		return err
	}

	// 6. What to check.
	say("\nDownloaded %s, and its SHA-512 sum matches.\nNothing is published yet.\n\n", plan.pdf.Name)
	say("The PDF, with its published name:\n  %s\n", plan.pdfPath())
	say("What the website will say about it:\n  %s\n\n", metadataPath(target.id))
	printChecklist(out, reg, m, &m.Versions[len(m.Versions)-1], data, now)
	say("\nTo change the PDF, edit it, or make a new one from the source document, and\nsave it over the file above. If you change anything that is on this list,\nchange it in metadata.yaml too.\n")
	say("\nDo not push any of this yet, because the PDF would be on the website before\nit is final.\n")
	say("\nWhen the PDF is final, run:\n\n  make publish ID=%s\n", target.id)
	say("\nTo stop instead, and undo everything:\n\n")
	sayUndo(root, say, target.id)
	return nil
}

// Publish finishes a publication that Prepare started, once the PDF is
// final. short is the short name of the document, or empty when only one is
// prepared. It:
//
//  1. finds the version in metadata.yaml that is not published yet,
//  2. checks that the PDF has its published name, and offers to rename it
//     when it does not,
//  3. checks the PDF, lists every change since the approved draft, and
//     stops when anything is wrong, unless force is set; then asks whether
//     the PDF is final,
//  4. runs update, which writes the checksums and the pages, and validate,
//  5. prints the git commands that put it on the website.
//
// Until it is pushed to main on GitHub, the PDF can still be replaced, and
// Publish run again.
func Publish(root, short string, in io.Reader, out io.Writer, now time.Time, force bool) error {
	ask := newAsker(in, out)
	say := func(format string, args ...any) { fmt.Fprintf(out, format, args...) }

	p := &Problems{}
	reg := loadRegistry(root, p)
	if reg == nil {
		return fmt.Errorf("cannot read registry.yaml: fix it first")
	}
	if short = strings.TrimSpace(short); strings.Contains(short, "/") {
		target, err := parseWorkItemURL(short)
		if err != nil {
			return err
		}
		short = target.id
	}
	// 1. The version that is prepared.
	doc, v, err := preparedVersion(root, short)
	if err != nil {
		return err
	}
	m := doc.Meta
	say("Publishing %s, Version %s\n\n", identifier(v.Type, m.Number), v.Version)

	// 2. The PDF, under its published name.
	folder := doc.Dir + "/" + versionDir(v.Version)
	name := artifactName(m, v, "", 0, m.AuthoritativeLanguage, "pdf")
	path := folder + "/" + name
	data, ok := readFile(root, path)
	if !ok {
		others, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(folder), "*.[pP][dD][fF]"))
		if len(others) != 1 {
			return fmt.Errorf("%s is missing; save the final PDF there", path)
		}
		say("The PDF in %s is called\n  %s\nbut its published name is\n  %s\n", folder, filepath.Base(others[0]), name)
		if !ask.yesDefault("Rename it?", true) {
			return fmt.Errorf("the PDF must have its published name; nothing was published")
		}
		if err := os.Rename(others[0], filepath.Join(root, filepath.FromSlash(path))); err != nil {
			return err
		}
		say("\n")
		data, _ = readFile(root, path)
	}
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		return fmt.Errorf("%s is not a PDF", path)
	}

	// 3. Is it final?
	say("The PDF:\n  %s\n\n", path)
	question := "Is the PDF final"
	n := printChecklist(out, reg, m, v, data, now)
	say("\n")
	changes, err := showChanges(root, out, m, v, data)
	if err != nil {
		return err
	}
	switch {
	case changes == 1:
		question += ", and is this 1 change right?"
	case changes > 1:
		question += fmt.Sprintf(", and are these %d changes right?", changes)
	default:
		question += "?"
	}
	if n > 0 {
		what := "1 thing is"
		if n > 1 {
			what = fmt.Sprintf("%d things are", n)
		}
		if !force {
			say("\n%s marked CHANGE, so this document cannot be published yet.\nFix the PDF or metadata.yaml, and run make publish again.\n", what)
			return fmt.Errorf("%s marked CHANGE; nothing was published", what)
		}
		question = "FORCE: " + what + " marked CHANGE. Publish it anyway?"
	}
	say("\n")
	if !ask.yes(question) {
		say("\nNothing was published. Change the PDF or metadata.yaml, and run make publish again.\n")
		return nil
	}

	// 4. The checksums, the pages, and validation.
	if _, up, err := Update(root); err != nil {
		return err
	} else if up.Len() > 0 {
		up.Print(out)
		return fmt.Errorf("%d problem(s) found; nothing is published", up.Len())
	}
	vp, _, err := Validate(root, publishedRef(root), false)
	if err != nil {
		return err
	}
	if vp.Len() > 0 {
		say("\n")
		vp.Print(out)
		return fmt.Errorf("%d problem(s) found; nothing is published", vp.Len())
	}
	say("\nWrote the checksums and the pages, and the repository is valid.\n")

	// 5. What to do next.
	files, err := changedFiles(root, publicationPaths(m.Shortname))
	if err != nil {
		return err
	}
	current, _ := git(root, "branch", "--show-current")
	branch := strings.TrimSpace(current)
	say("\nIt is not on the website yet. Next:\n\n")
	if len(files) > 0 {
		say("  git add %s\n", strings.Join(gitPaths(files, m.Shortname), " "))
		say("  git commit -m \"publish %s v%s\"\n", m.Shortname, v.Version)
	}
	if branch == "main" || branch == "" {
		say("  git push %s\n", remoteName(root))
	} else {
		say("  git push -u %s %s\n\nThen open a pull request on GitHub, and merge it.\n", remoteName(root), branch)
	}
	say("\nOnce it is on main on GitHub, this version of the PDF can never change.\n\nAfter that:\n\n")
	say("  * check %s\n", m.CanonicalURL)
	say("  * upload the final PDF to the OSTERA Portal\n")
	if m.WorkingGroup != "" {
		say("  * ask the chairs to record it with make published, for version %s of %s,\n    with the publication date, %s\n", v.Version, m.Shortname, v.Published)
	}
	return nil
}

// gitPaths shortens a list of changed files for git add: the folder of the
// document stands for everything in it.
func gitPaths(files []string, short string) []string {
	folder := docsDir + "/" + short
	var list []string
	for _, f := range files {
		if strings.HasPrefix(strings.Trim(f, "\""), folder+"/") {
			f = folder
		}
		if !contains(list, f) {
			list = append(list, f)
		}
	}
	return list
}

func metadataPath(short string) string { return docsDir + "/" + short + "/metadata.yaml" }

// publicationPaths are the files and folders a publication may change.
// Before it starts, none of them may have changes; afterward, the changed
// ones are exactly what it commits.
func publicationPaths(short string) []string {
	return []string{"registry.yaml", docsDir + "/" + short, docsDir + "/catalog.json", docsDir + "/index.md", docsDir + "/about.md"}
}

// changedFiles lists the files under paths with changes that are not
// committed, including new files.
func changedFiles(root string, paths []string) ([]string, error) {
	changed, err := git(root, append([]string{"status", "--porcelain", "--untracked-files=all", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(strings.TrimRight(changed, "\n"), "\n") {
		if len(line) > 3 {
			files = append(files, strings.TrimSpace(line[3:]))
		}
	}
	sort.Strings(files)
	return files, nil
}

// publishedRef is what is already published: main as it was on GitHub at
// the last git pull or fetch, or else the local main, or else empty.
func publishedRef(root string) string {
	for _, ref := range []string{remoteName(root) + "/main", "main"} {
		if _, err := git(root, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return ref
		}
	}
	return ""
}

// sayUndo prints how to undo what Prepare did. git restore refuses a path
// that git does not know, so a new document is only deleted, and only the
// files of this publication are touched.
func sayUndo(root string, say func(string, ...any), short string) {
	known, _ := git(root, append([]string{"ls-tree", "-r", "--name-only", "HEAD", "--"}, publicationPaths(short)...)...)
	say("  git restore %s\n  git clean -fd %s\n", strings.Join(strings.Fields(known), " "), docsDir+"/"+short)
}

// preparedVersion finds the document with a version that is not published
// yet. short limits it to one document, and may be empty.
func preparedVersion(root, short string) (*Document, *Version, error) {
	base := publishedRef(root)
	if base == "" {
		base = "HEAD"
	}
	p := &Problems{}
	docs := loadDocuments(root, p)
	if p.Len() > 0 {
		var b strings.Builder
		p.Print(&b)
		return nil, nil, fmt.Errorf("metadata.yaml has problems; fix them first:\n%s", b.String())
	}
	var doc *Document
	var version *Version
	for i := range docs {
		d := &docs[i]
		if d.Meta == nil || (short != "" && d.Meta.Shortname != short) {
			continue
		}
		had := map[string]bool{}
		path := metadataPath(d.Meta.Shortname)
		if data, ok := gitShow(root, base, path); ok {
			if old := parseMetadata(path, data, &Problems{}); old != nil {
				for _, v := range old.Versions {
					had[v.Version] = isPublished(root, base, d.Meta.Shortname, v.Version)
				}
			}
		}
		for j := range d.Meta.Versions {
			if had[d.Meta.Versions[j].Version] {
				continue
			}
			if doc != nil {
				return nil, nil, fmt.Errorf("more than one version is prepared (%s %s, and %s %s); publish one at a time",
					doc.Meta.Shortname, version.Version, d.Meta.Shortname, d.Meta.Versions[j].Version)
			}
			doc, version = d, &d.Meta.Versions[j]
		}
	}
	if doc == nil {
		what := "nothing"
		if short != "" {
			what = "no new version of " + short
		}
		return nil, nil, fmt.Errorf("%s is prepared; run make prepare first", what)
	}
	return doc, version, nil
}

// ------------------------------------------------------------------------
// The working group site
// ------------------------------------------------------------------------

// workItemURL is the address the Secretariat gives: a work item page, and
// optionally one of its drafts.
type workItemURL struct {
	site, wg, id, version, draft string
}

var workItemURLRE = regexp.MustCompile(`^(https?://[^/]+)/(` + wgIDPattern + `)/work-items/([a-z][a-z0-9]*)(?:/v([0-9]+(?:\.[0-9]+){1,2})/([0-9]{2,}))?/?(?:index\.html|registry\.json)?$`)

func parseWorkItemURL(address string) (workItemURL, error) {
	m := workItemURLRE.FindStringSubmatch(strings.TrimSpace(address))
	if m == nil {
		return workItemURL{}, fmt.Errorf("%q is not the address of a work item or a draft on a working group site, such as https://wg.ostera.org/jss/work-items/jcs/", address)
	}
	return workItemURL{site: m[1], wg: m[2], id: m[3], version: m[4], draft: m[5]}, nil
}

func (u workItemURL) page() string                 { return fmt.Sprintf("%s/%s/work-items/%s/", u.site, u.wg, u.id) }
func (u workItemURL) registryURL() string          { return u.page() + "registry.json" }
func (u workItemURL) draftPage(v, d string) string { return fmt.Sprintf("%sv%s/%s/", u.page(), v, d) }
func (u workItemURL) fileURL(v, name string) string {
	return fmt.Sprintf("%sv%s/%s", u.page(), v, name)
}

// wgItem is the registry.json of a work item, as its working group site
// publishes it.
type wgItem struct {
	Name     string      `json:"name"`
	Number   string      `json:"number"`
	Type     string      `json:"type"`
	Summary  string      `json:"summary"`
	Versions []wgVersion `json:"versions"`
}

type wgVersion struct {
	Version   string      `json:"version"`
	Started   string      `json:"started"`
	Approved  *wgApproval `json:"approved"`
	Published string      `json:"published"`
	Drafts    []wgDraft   `json:"drafts"`
}

// wgApproval is the draft of a version the working group approved, and
// when.
type wgApproval struct {
	Draft string `json:"draft"`
	Date  string `json:"date"`
}

type wgDraft struct {
	Draft        string        `json:"draft"`
	Name         string        `json:"name"`
	Released     string        `json:"released"`
	Authors      []Person      `json:"authors"`
	Editors      []Person      `json:"editors"`
	SupplementTo *ExternalRef  `json:"supplement_to"`
	Updates      []ExternalRef `json:"updates"`
	Obsoletes    []ExternalRef `json:"obsoletes"`
	Citation     string        `json:"citation"`
	Keywords     []string      `json:"keywords"`
	LastCall     *wgStep       `json:"last_call"`
	PublicReview *wgStep       `json:"public_review"`
	Files        []wgFile      `json:"files"`
}

type wgStep struct {
	Opens     string `json:"opens"`
	Closes    string `json:"closes"`
	Withdrawn string `json:"withdrawn"`
}

type wgFile struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	Sha512 string `json:"sha512"`
	Folder bool   `json:"folder"`
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

func download(url string) ([]byte, error) { return downloadWith(httpClient, url) }

func downloadWith(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cannot read %s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func fetchWorkItem(url string) (*wgItem, error) {
	data, err := download(url)
	if err != nil {
		return nil, fmt.Errorf("%v (is the working group site up to date, and is this the right address?)", err)
	}
	var item wgItem
	if err := json.Unmarshal(data, &item); err != nil {
		return nil, fmt.Errorf("cannot read %s: %v", url, err)
	}
	return &item, nil
}

// ------------------------------------------------------------------------
// The plan
// ------------------------------------------------------------------------

type publication struct {
	target     workItemURL
	item       *wgItem
	version    wgVersion
	draft      wgDraft
	pdf        wgFile
	number     int
	typ        string
	identifier string
	date       string
	stateFrom  string    // the number's state before, or "" when it is new
	allocated  string    // the allocated date of a new number
	meta       *Metadata // the metadata.yaml before, or nil for a new document
	superseded []string  // versions changed from published to superseded
}

var numberIDRE = regexp.MustCompile(`^OSTERA ([A-Z]{2,3}) ([0-9]{4,})$`)

// planPublication finds the draft to publish and checks that it is ready.
// Every problem is added to p.
func planPublication(root string, reg *Registry, t workItemURL, item *wgItem, now time.Time, p *Problems) *publication {
	src := t.registryURL()
	pl := &publication{target: t, item: item}

	if len(item.Versions) == 0 {
		p.Addf(src, "the work item has no versions")
		return pl
	}
	vi := len(item.Versions) - 1
	if t.version != "" {
		vi = -1
		for i, v := range item.Versions {
			if v.Version == t.version {
				vi = i
			}
		}
		if vi < 0 {
			p.Addf(src, "the work item has no version %s", t.version)
			return pl
		}
	}
	pl.version = item.Versions[vi]
	v := pl.version
	if v.Published != "" {
		p.Addf(src, "version %s was already published on %s", v.Version, v.Published)
	}
	if len(v.Drafts) == 0 {
		p.Addf(src, "version %s has no drafts", v.Version)
		return pl
	}
	pl.draft = v.Drafts[len(v.Drafts)-1]
	if t.draft != "" && t.draft != pl.draft.Draft {
		p.Addf(src, "draft %s is not the latest draft of version %s; the latest is draft %s, and only the latest draft can be published", t.draft, v.Version, pl.draft.Draft)
	}
	d := pl.draft
	label := fmt.Sprintf("%s (version %s, draft %s)", d.Name, v.Version, d.Draft)
	today := now.Format("2006-01-02")

	// Working Methods: at least one Working Group Last Call of at least 14
	// days and at least one Public Review of at least 30 days, each closed
	// and not withdrawn, on any draft of the version. Shorter ones may come
	// before them, so they are not counted, but they are not a problem.
	hadLastCall, hadPublicReview := false, false
	for _, x := range v.Drafts {
		if fullStep(x.LastCall, 14, today) {
			hadLastCall = true
		}
		if fullStep(x.PublicReview, 30, today) {
			hadPublicReview = true
		}
	}
	if !hadLastCall {
		p.Addf(src, "version %s has no Working Group Last Call of at least 14 days that has closed and was not withdrawn", v.Version)
	}
	if !hadPublicReview {
		p.Addf(src, "version %s has no Public Review of at least 30 days that has closed and was not withdrawn", v.Version)
	}

	// The approval: the working group must have approved this draft, the
	// latest of its version, on or after the day it was released. The Last
	// Call, the Public Review, and the approval can be in any order.
	switch {
	case v.Approved == nil || v.Approved.Date == "":
		p.Addf(src, "version %s has not been approved (approved: is empty; the chairs record it with make approved)", v.Version)
	case v.Approved.Draft != d.Draft:
		p.Addf(src, "version %s: draft %s was approved, not %s; the latest draft must be approved", v.Version, v.Approved.Draft, label)
	case d.Released != "" && v.Approved.Date < d.Released:
		p.Addf(src, "version %s was approved on %s, before %s was released on %s", v.Version, v.Approved.Date, label, d.Released)
	}

	// The PDF.
	for _, f := range d.Files {
		if !f.Folder && strings.EqualFold(f.Format, "pdf") {
			pl.pdf = f
		}
	}
	if pl.pdf.Name == "" || pl.pdf.Sha512 == "" {
		p.Addf(src, "%s has no PDF with a SHA-512 sum", label)
	}

	// The cover page fields that a publication needs.
	if len(d.Authors) == 0 && len(d.Editors) == 0 {
		p.Addf(src, "%s lists no authors and no editors", label)
	}
	if strings.TrimSpace(d.Citation) == "" {
		p.Addf(src, "%s has no citation", label)
	}
	if len(d.Keywords) == 0 {
		p.Addf(src, "%s has no keywords", label)
	}
	for _, list := range [][]ExternalRef{d.Updates, d.Obsoletes} {
		for _, r := range list {
			if !strings.HasPrefix(r.URL, "https://") {
				p.Addf(src, "%s: %s needs a url starting with https:// to be published", label, r.ID)
			}
		}
	}

	// The number.
	m := numberIDRE.FindStringSubmatch(item.Number)
	if m == nil && item.Number == "" {
		// The chairs did not record it, but the Secretariat assigned it.
		for _, e := range reg.Numbers {
			if e.Shortname == t.id {
				m = []string{"", item.Type, strconv.Itoa(e.Number)}
			}
		}
	}
	if m == nil {
		p.Addf(src, "the work item has no document number; assign one first with make assign ID=%s", t.id)
		return pl
	}
	pl.typ = m[1]
	pl.number, _ = strconv.Atoi(m[2])
	pl.identifier = identifier(pl.typ, pl.number)
	if pl.typ != item.Type {
		p.Addf(src, "the number %s does not match the type %s", item.Number, item.Type)
	}
	found := false
	for _, e := range reg.Numbers {
		if e.Number == pl.number {
			found = true
			pl.stateFrom = e.State
			if e.Shortname != t.id {
				p.Addf("registry.yaml", "number %d belongs to %s, not to %s", pl.number, e.Shortname, t.id)
			}
			if e.State == "retired" {
				p.Addf("registry.yaml", "number %d is retired", pl.number)
			}
		} else if e.Shortname == t.id {
			p.Addf("registry.yaml", "%s has number %d in registry.yaml, but the work item gives %s", t.id, e.Number, item.Number)
		}
	}
	if !found {
		// A number the Secretariat gave the chairs but did not record. It
		// can be added now, but only when it is the next free number.
		switch rangeName, next, err := nextNumber(reg, pl.typ); {
		case err != nil:
			p.Addf("registry.yaml", "number %d is not in registry.yaml, and %v", pl.number, strings.TrimSuffix(err.Error(), "; nothing was changed"))
		case next != pl.number:
			p.Addf("registry.yaml", "number %d is not in registry.yaml, and it is not the next free number in the %s range, which is %d; assign it first with make assign", pl.number, rangeName, next)
		default:
			pl.allocated = today
		}
	}
	if _, ok := reg.WorkingGroups[t.wg]; !ok {
		p.Addf("registry.yaml", "Working Group %s is not listed under working_groups; add it first with make add-wg", t.wg)
	}
	if d.SupplementTo != nil {
		if numberIDRE.FindStringSubmatch(d.SupplementTo.ID) == nil {
			p.Addf(src, "%s: supplement_to must be an OSTERA document, such as \"OSTERA TS 1001\", to be published", label)
		}
	}

	// The document, if it was published before.
	mpath := docsDir + "/" + t.id + "/metadata.yaml"
	if data, err := os.ReadFile(filepath.Join(root, mpath)); err == nil {
		pl.meta = parseMetadata(mpath, data, p)
		if pl.meta != nil {
			for _, x := range pl.meta.Versions {
				if x.Version == v.Version {
					p.Addf(mpath, "version %s is already published", v.Version)
				}
			}
		}
	}

	pl.date = today
	return pl
}

// tooEarly says why date cannot be the publication date, or returns
// nothing. A document can be approved before its Last Call or Public Review
// closes, on the condition that it does not change, but it is not published
// until after they close.
func (pl *publication) tooEarly(date string) string {
	v := pl.version
	if v.Approved != nil && date < v.Approved.Date {
		return "before the approval on " + v.Approved.Date
	}
	for _, d := range v.Drafts {
		for _, s := range []struct {
			name string
			step *wgStep
		}{{"Working Group Last Call", d.LastCall}, {"Public Review", d.PublicReview}} {
			if s.step != nil && s.step.Withdrawn == "" && date <= s.step.Closes {
				return fmt.Sprintf("not after the %s of draft %s, which closed on %s", s.name, d.Draft, s.step.Closes)
			}
		}
	}
	return ""
}

// fullStep reports whether a Working Group Last Call or Public Review lasted
// at least days days, has closed before today, and was not withdrawn.
func fullStep(r *wgStep, days int, today string) bool {
	return r != nil && r.Withdrawn == "" && r.Closes != "" && r.Closes < today && daysBetween(r.Opens, r.Closes) >= days
}

func daysBetween(opens, closes string) int {
	a, err1 := time.Parse("2006-01-02", opens)
	b, err2 := time.Parse("2006-01-02", closes)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours()/24) + 1
}

var citationDateRE = regexp.MustCompile(`\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec)[a-z]*\.? ([0-9]{1,2}), ([0-9]{4})\b`)

// citationDate reads a date such as "Nov. 24, 2026" from an IEEE citation.
func citationDate(citation string) string {
	m := citationDateRE.FindStringSubmatch(citation)
	if m == nil {
		return ""
	}
	month := m[1]
	if month == "Sept" {
		month = "Sep"
	}
	t, err := time.Parse("Jan 2 2006", month+" "+m[2]+" "+m[3])
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// withCitationDate replaces the date of a citation with date, because the
// citation of the approved draft was written before the publication date
// was known. A citation without a date stays as it is.
func withCitationDate(citation, date string) string {
	at := citationDateRE.FindStringIndex(citation)
	t, err := time.Parse("2006-01-02", date)
	if at == nil || err != nil {
		return citation
	}
	months := []string{"Jan.", "Feb.", "Mar.", "Apr.", "May", "June", "July", "Aug.", "Sept.", "Oct.", "Nov.", "Dec."}
	return citation[:at[0]] + fmt.Sprintf("%s %d, %d", months[t.Month()-1], t.Day(), t.Year()) + citation[at[1]:]
}

// newVersion is the version entry this publication adds.
func (pl *publication) newVersion() Version {
	d := pl.draft
	return Version{
		Version:     pl.version.Version,
		Type:        pl.typ,
		Status:      "published",
		Published:   pl.date,
		DevelopedBy: "working_group",
		Languages:   []string{"en"},
		Formats:     []string{"pdf"},
		Authors:     d.Authors,
		Editors:     d.Editors,
		Citation:    withCitationDate(strings.Join(strings.Fields(d.Citation), " "), pl.date),
		Corrections: []Correction{},
	}
}

// metadata returns the metadata.yaml after this publication.
func (pl *publication) metadata() *Metadata {
	d := pl.draft
	m := &Metadata{
		SchemaVersion:         1,
		AuthoritativeLanguage: "en",
		AuthoritativeFormat:   "pdf",
	}
	if pl.meta != nil {
		copied := *pl.meta
		m = &copied
		m.Versions = append([]Version{}, pl.meta.Versions...)
	}
	m.Number = pl.number
	m.Shortname = pl.target.id
	m.Title = pl.item.Name
	m.WorkingGroup = pl.target.wg
	m.Summary = strings.Join(strings.Fields(pl.item.Summary), " ")
	m.CanonicalURL = docURL(pl.target.id)
	m.Keywords = append([]string{}, d.Keywords...)
	sort.Slice(m.Keywords, func(i, j int) bool { return strings.ToLower(m.Keywords[i]) < strings.ToLower(m.Keywords[j]) })
	m.Obsoletes = d.Obsoletes
	m.Updates = d.Updates
	m.Supplements = nil
	if d.SupplementTo != nil {
		if x := numberIDRE.FindStringSubmatch(d.SupplementTo.ID); x != nil {
			n, _ := strconv.Atoi(x[2])
			m.Supplements = &n
		}
	}
	pl.superseded = nil
	for i := range m.Versions {
		if m.Versions[i].Status == "published" {
			m.Versions[i].Status = "superseded"
			pl.superseded = append(pl.superseded, m.Versions[i].Version)
		}
	}
	m.Versions = append(m.Versions, pl.newVersion())
	return m
}

func (pl *publication) pdfPath() string {
	v := pl.newVersion()
	return docsDir + "/" + pl.target.id + "/" + versionDir(v.Version) + "/" + artifactName(pl.metadata(), &v, "", 0, "en", "pdf")
}

// write writes metadata.yaml, and the number's state in registry.yaml.
func (pl *publication) write(root string) error {
	mpath := filepath.Join(root, docsDir, pl.target.id, "metadata.yaml")
	if err := os.WriteFile(mpath, []byte(formatMetadata(pl.metadata())), 0o644); err != nil {
		return err
	}
	if pl.stateFrom == "active" {
		return nil
	}
	rpath := filepath.Join(root, "registry.yaml")
	data, err := os.ReadFile(rpath)
	if err != nil {
		return err
	}
	var updated []byte
	if pl.stateFrom == "" {
		entry := fmt.Sprintf("  - number: %d\n    shortname: %s\n    state: active\n    allocated: %s\n", pl.number, pl.target.id, pl.allocated)
		updated, err = insertEntry(data, "numbers", entry, "[]")
	} else {
		updated, err = setNumberState(data, pl.number, pl.stateFrom, "active")
	}
	if err != nil {
		return err
	}
	return os.WriteFile(rpath, updated, 0o644)
}

// ------------------------------------------------------------------------
// Questions, and git
// ------------------------------------------------------------------------

type asker struct {
	in  *bufio.Reader
	out io.Writer
}

func newAsker(in io.Reader, out io.Writer) *asker { return &asker{bufio.NewReader(in), out} }

// text asks a question with a default, and returns the answer, or the
// default when the answer is empty.
func (a *asker) text(question, def string) string {
	if def == "" {
		fmt.Fprintf(a.out, "%s: ", question)
	} else {
		fmt.Fprintf(a.out, "%s [%s]: ", question, def)
	}
	line, _ := a.in.ReadString('\n')
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	return def
}

// yesDefault asks a yes or no question, with def as the answer when the
// answer is empty. Anything else that is not yes is no.
func (a *asker) yesDefault(question string, def bool) bool {
	d := "no"
	if def {
		d = "yes"
	}
	fmt.Fprintf(a.out, "%s (yes or no) [%s]: ", question, d)
	line, _ := a.in.ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	if line == "" {
		return def
	}
	return line == "y" || line == "yes"
}

// yes asks a yes or no question; anything but yes is no.
func (a *asker) yes(question string) bool {
	fmt.Fprintf(a.out, "%s (yes or no) [no]: ", question)
	line, _ := a.in.ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

// remoteName is the name of the git remote for the publications
// repository on GitHub, or "origin".
func remoteName(root string) string {
	out, err := git(root, "remote", "-v")
	if err != nil {
		return "origin"
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.Contains(strings.ToLower(f[1]), "ostera-org/publications") {
			return f[0]
		}
	}
	return "origin"
}
