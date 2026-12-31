# The Makefile

The `Makefile` in the root of this repository is the one way to run pubcheck, the tool that builds the site pages and checks the repository. Run every command from the root of the repository (the `publications` folder). Typing `make` on its own lists the commands.

For everyday publishing you need only two commands, always in this order:

```
make update
make validate
```

`make update` brings the repository up to date after you have changed it, and `make validate` checks that the result is correct and allowed.

The everyday changes to `registry.yaml` have their own commands, so it never needs to be edited by hand: `make add-wg` adds a Working Group, and `make reserve` and `make assign` add a document number. `make prepare` and `make publish` publish a document. `make check-pdf` checks any PDF at any time, and changes nothing. Each of them needs only a short name, such as `jcs`, or a Working Group id, such as `jss`. They look up everything else on wg.ostera.org, and ask their questions with a suggested answer in brackets (press Enter to accept it). All of them except `make prepare` run `make update` and `make validate` for you.

Give the short name with `ID=`, such as `make assign ID=jcs`, or leave it out, and the command asks for it. The other commands are described below for completeness.

## What You Need

* **Git and Make.** On a Mac, both come with the Xcode command line tools (`xcode-select --install`).
* **Go**, version 1.24 or later (`brew install go`). The first command you run takes a moment while Go builds pubcheck.
* **A copy of the repository made with `git clone`**, so that `make validate` can find the repository on GitHub.

## make update

**What it does.** It makes the repository consistent after a change, in three steps:

1. **Clutter.** It deletes the files the operating system leaves in folders: `.DS_Store` and `._<name>` (macOS), and `Thumbs.db` and `desktop.ini` (Windows). Git already ignores them, and pubcheck never reports them, but deleting them keeps the folders clean.
2. **Checksums.** It looks in every version folder (such as `docs/jcs/v1.0/`) and every corrections folder (`docs/jcs/corrections/`). Where the `SHA512SUMS` file is missing, or does not match the files in the folder, it writes it again. Folders that are already correct are left alone, so running it twice changes nothing the second time.
3. **Pages.** It writes everything the site shows, from `registry.yaml` and each `metadata.yaml`:
   * the page of each document and each version
   * `docs/catalog.json`, the list of published documents
   * the generated sections of `docs/index.md` and `docs/about.md`

Before writing any pages, it checks the YAML files. If one is wrong, it reports the problem and writes no pages. If a file in a folder is named wrongly, it reports that file and writes no checksums for that folder.

**When to use it.** After every change you make, before `make validate`. Adding files, editing a YAML file, or both: the same command covers them all.

**Why.** The checksums and the pages are derived from the files you add and the YAML you edit. Writing them by hand would be slow and easy to get wrong, and they must match exactly, or the Validate check on GitHub fails.

**What it does not do.** It never decides whether a change is allowed. If a published file was changed by mistake, `make update` records its new checksum like any other, and `make validate` then reports the changed file. Always run `make validate` after it.

## make validate

**What it does.** It checks the repository and changes nothing. It prints `repository is valid`, or a list of every problem it found, each with the file it is in. It works in two parts.

First, it checks the repository as it is now:

* the YAML files are complete and consistent: numbers are unique, every document type and Working Group exists, dates and versions are well formed, and folder names match what the YAML says
* each folder holds exactly the files its YAML lists, named by the naming rules, and nothing else
* each `SHA512SUMS` matches the files beside it
* the generated pages are current, meaning `make update` would not change them

Second, it compares your copy with the `main` branch on GitHub:

* no published file or checksum was changed or removed
* no document number was removed or renamed
* published versions were changed only in the ways the procedures allow
* number states only moved forward (reserved, assigned, active, or a reserved or assigned number retired)

To make that comparison, it looks through `git remote -v` for the remote whose address is `github.com/OSTERA-org/publications`, whatever that remote is called, fetches it, and compares against its `main` branch. It prints the branch it compares against.

**When to use it.** After `make update`, and again after fixing anything it reports, until it prints `repository is valid`. Then commit and open the pull request.

**Why.** The Validate check that GitHub runs on every pull request uses the same command. If it passes on your computer, it passes on GitHub, so you find problems before anyone else sees them.

**Options.** You should rarely need these:

| Command | Use |
| --- | --- |
| `make validate REMOTE=<name>` | Use the git remote called `<name>` instead of finding it automatically. |
| `make validate BASE=<branch or commit>` | Compare against something other than `main` on GitHub. |
| `make validate BASE=` | Skip the comparison and only check the repository as it is. |
| `make validate FORCE=1` | Show the problems found by the comparison as warnings instead of errors, for a deliberate exception. Every other check still applies. It is refused in GitHub Actions, so the Validate check on the pull request still fails, and the pull request must be merged by an organization admin on the bypass list of the main branch ruleset. |

If no remote points to the repository, it stops and prints the command that adds one.

## Publishing a Document

The approved draft and the published document are two different files, so publishing has two steps. `make prepare` gets everything ready and stops. You check the PDF, and change it or replace it if you need to. Then `make publish` finishes it.

Neither of them creates a branch, commits, or pushes. That is always up to you, and `make publish` ends with the git commands to use.

### make prepare ID=short name

**What it does.** It gets an approved draft from its Working Group site, and shows what to check. It writes no checksums and no pages. In order, it:

1. finds the work item on wg.ostera.org from its short name, reads its `registry.json`, and checks that the draft is ready: it is the latest draft of its version, the version had at least one Working Group Last Call of at least 14 days and at least one Public Review of at least 30 days, each closed and not withdrawn (shorter ones are fine too), the draft was approved on or after its release, and it has a PDF, authors or editors, a citation, and keywords. Its number must be reserved or assigned to this work item in `registry.yaml`, or be the next free number in its range, which is then added. If anything is missing, it lists it and changes nothing
2. asks for the publication date (the date in the document), suggesting today. It can be later than the approval, but it cannot be before it, and it must be after every Last Call and Public Review closed. The date in the citation is changed to the same date
3. downloads the PDF, checks its SHA-512 sum against the Working Group site, and saves the PDF with its published name, such as `OSTERA-TS-1000-2026-JCS-v1.0-en.pdf`. Only the PDF is published
4. writes `docs/<short name>/metadata.yaml` (new, or with the new version added and the version it replaces marked `superseded`) and the number's state in `registry.yaml` (`active`)
5. shows what the front matter of the PDF must say, and checks the PDF (see [What Is Checked](#what-is-checked))

**What to do next.** Compare the PDF with the list. To change it, edit it, or make a new one from the source document, and save it over the file. If you change something that is on the list, such as the date or the citation, change it in `metadata.yaml` too. To stop instead, run the commands it prints to undo everything.

**Options.** If two Working Groups have a work item with the same short name, give its page instead, such as `make prepare URL=https://wg.ostera.org/jss/work-items/jcs/`. The same works for `make reserve` and `make assign`.

### make publish ID=short name

**What it does.** It finishes what `make prepare` started. It takes everything from the PDF and `metadata.yaml` as they are now. In order, it:

1. checks that the PDF has its published name, and offers to rename it when it does not, for example because you saved it under another name, or changed the date to another year
2. checks the PDF again, and lists every change since the approved draft (see [What Changed Since the Approved Draft](#what-changed-since-the-approved-draft)). If anything is marked `CHANGE`, it stops there, and does not offer to publish
3. asks whether the PDF is final, and whether the changes are right. If you answer no, nothing changes, and you can run it again later
4. does what `make update` does, and then what `make validate` does
5. prints the git commands to use next, for the branch you are on

**When to use it.** When the PDF is final. Until it is on `main` on GitHub, you can still replace the PDF and run it again. After that, the PDF can never change.

**Options.** `make publish ID=jcs FORCE=1` publishes the document even when something is marked `CHANGE`. It still asks first. Use it only when what the tool found is right as it is.

### make check-pdf FILE=file

**What it does.** It checks any PDF, anywhere on your computer, with the same checks as `make publish`. It is not part of the publication process. It changes nothing, and it does not send the PDF anywhere.

```
make check-pdf FILE=~/Downloads/draft-ts-jordan-jcs-02.pdf
```

**When to use it.** At any time, for example while a draft is being written, or to try a new export before you replace the PDF that `make prepare` got.

**What it compares with.** It finds the short name in the name of the file, or in the address in the Document Status section. If the version is in `docs/<short name>/metadata.yaml`, a final PDF is compared with that. Otherwise, the PDF is compared with the work item on wg.ostera.org. If there is none, it says so, and does the checks that do not need it. The first lines of the result say what it used.

**The two stages.** A PDF whose name starts with `draft` is checked as a draft, and any other as a final document. For a draft, the publication date, the revision history, and the draft wording are not checked, a document number that is missing is fine, and last year in the copyright line is only `LOOK`. The number of another draft in the text, such as 01 in draft 02, is `CHANGE`.

**Options.** All of them are optional:

| Option | Use |
| --- | --- |
| `STAGE=final` or `STAGE=draft` | Choose the stage, for example to see what a draft still needs before it can be published |
| `ID=jcs` | Give the short name, when it cannot be found from the file |

The chairs have the same command in their Working Group repository. It uses this program, so there is only one set of checks. See [make release](#make-release).

### What Is Checked

The PDF is read by pubcheck itself, so nothing else needs to be installed. It reads the PDFs of Google Docs, Word, and LaTeX, but not a scanned document, or one with a password. Each check gives one of these:

| Mark | Meaning |
| --- | --- |
| `ok` | It is right |
| `LOOK` | It may be right, so a person needs to decide. It does not stop the publication |
| `CHANGE` | It is wrong. `make publish` stops until it is fixed |

| Check | What is marked `CHANGE` |
| --- | --- |
| Title inside the PDF | It is empty, or does not have the title or number. Browsers show it on the tab |
| Cover page | The title, document type, or version at the top is wrong. In the table, the category, number, version, date, Working Group, authors, editors, updated or obsoleted documents, citation, or keywords do not match `metadata.yaml`, are missing, or are extra. The table must have a Version row |
| Citation | It does not have the right title, authors, number, version, date, or address |
| Publication date | It is in the future |
| Official text | A section, such as Notice, Copyright, Document Status, or Normative Terms, does not have the current official text. See [The Official Text](#the-official-text) |
| Copyright | The year is not this year, from the clock of the computer, or there is no copyright line |
| Document Status | It does not have the permanent address, or has the wrong category |
| Revision history | It does not have the publication date |
| Draft file name | A name such as `draft-ts-jordan-jcs-01` is anywhere in the document |
| Draft wording | The word draft is on the cover page, or at the top or bottom of a page, or the text says "this draft", "working draft", or a number such as "draft 02". Any other use is `LOOK`. Drafts of other organizations, such as an Internet-Draft, are fine |
| Document numbers | This document has another type, or a version that does not exist. Another OSTERA document, or an earlier version, is `LOOK` |
| Leftovers | Template text in square brackets, TBD, TODO, FIXME, or a broken reference |
| Table of contents | A heading, figure, or table is not on the page it gives |
| Links | A link goes to Google Docs, a redirect, a private file, or a draft |
| Comments | Comments, highlights, or other marks are left in the PDF |

Page numbers in the results count from the first page of the file, as PDF viewers do.

### The Official Text

The official text is the wording that every document has to use. The master copy is in [official-text](https://github.com/OSTERA-org/draft-document-templates/tree/main/official-text) in the `draft-document-templates` repository. Every check downloads the newest one, and the result shows its commit.

* `common/` is for every document. `standards-track/` and `informational-track/` are for that kind of document
* the name of each file is the heading of its section, so `notice.md` is the text of the Notice section. `annex-note.md` and `appendix-note.md` are the line below the heading of every annex and appendix
* text between `[ ` and ` ]` is filled in by each document, such as the year or the address
* the Document Status, Copyright, and Notice sections must be in every document. The others are only checked when the document has that section
* line breaks, and the kinds of quotes and dashes, make no difference. Every word does. Each difference is listed with its page, the official words, and the words in the PDF

To change the official text, or to add one, change the files there. Nothing changes in pubcheck. If the text cannot be downloaded, a final document is marked `CHANGE`, because it was not checked, and a draft is marked `LOOK`.

### What Changed Since the Approved Draft

`make publish` downloads the approved draft from the Working Group site, which is the same draft that `make prepare` started from, checks its SHA-512 sum, and compares it with the final PDF. It lists:

* every word that was added or removed, with its page and the text just before it
* a new title inside the PDF, or another number of pages
* web links and pictures that were added, removed, or replaced
* pages with the same text, but another layout or size

Text that only moved to another line or page, and page numbers, are not listed as changed words. Colors are not compared, and neither is the layout of a page whose text changed, so look at those pages yourself.

The list is also written to `changes-<short name>-v<version>.md`, at the root of the repository, to copy into an issue on GitHub. It has the name and SHA-512 sum of the final PDF, so that it is clear which file it is about. Git ignores this file, so it is never published, and you can delete it at any time. Each `make publish` writes it again.

If more than 100 words changed, it says that this may need a new draft and a new approval. If the draft cannot be downloaded, it is marked `LOOK`, and you need to compare the files yourself. Neither one stops the publication.

## make add-wg ID=id

**What it does.** It adds a Working Group to `working_groups` in `registry.yaml`, as `active`. It asks for:

1. the Working Group id, as in `https://wg.ostera.org/<id>/`, such as `jss` or `stramien-taken`, unless it was given with `ID=`. It has lowercase letters and digits, starts with a letter, and may have single dashes between them
2. its name, suggesting it from the list of Working Groups on wg.ostera.org (its name and abbreviation, such as `JSON Signature Scheme (JSS)`), or else from the website settings of its repository

It shows the entry, asks before it adds it, runs `make update` and `make validate`, and prints the git steps, suggesting the branch `add-wg-<id>`.

**When to use it.** When a new Working Group is chartered, before its first work item gets a number or is published.

## make reserve ID=short name and make assign ID=short name

**What they do.** They add the next free document number for a work item to `numbers` in `registry.yaml`. `make reserve` adds it as `reserved`, and `make assign` as `assigned`. They find the work item on wg.ostera.org from its short name, such as `jcs`, and then ask for:

1. its type code, suggesting the type on its page, or `TS`. The type decides the range: `PD` is in the organizational range (1 to 999), and every other type in the technical range (1000 and up)
2. the date allocated, suggesting today. It can be earlier, but not in the future
3. when its Working Group is not in `registry.yaml` yet, whether to add it in the same change, suggesting its name

If the work item cannot be found, for example because its page is not on the website yet, they say so and ask the same questions, suggesting `TS`. If its page already gives a different number, they print a note, because the chairs need to change it.

The number is always the next one in the range: the highest number ever allocated in it, including retired numbers, plus one. They show the entry, ask before they add it, run `make update` and `make validate`, and print the git steps, suggesting the branch `reserve-<short name>-number` or `assign-<short name>-number`.

If the work item already has a reserved number, `make assign` offers to change it to `assigned`, and keeps its number and its allocated date.

**When to use them.** `make assign` when a document is ready to publish, or earlier when its chairs ask for the number. `make reserve` when someone needs to know the number early, for example for a grant or a regulator. After `make assign`, tell the chairs the number, so they can put it on the final draft.

## make test

**What it does.** It runs pubcheck's own tests.

**When to use it.** Only after changing pubcheck itself, in `tools/pubcheck/`. The publishing procedures never need it. GitHub runs it on every pull request as part of the Validate check.

## make release

**What it does.** It builds pubcheck for Mac, Windows, and Linux, in `tools/pubcheck/dist/`, with a `SHA512SUMS` file.

**When to use it.** Normally never. GitHub runs it after each push to `main` that changes `tools/pubcheck/`, when the tests pass (see `.github/workflows/pubcheck.yml`), and puts the programs on the [pubcheck release](https://github.com/OSTERA-org/publications/releases/tag/pubcheck). The `make` commands of the Working Groups, and the checks of their pull requests, download the newest one from there. So when you change a check here, the chairs have it too, with the same result.

## make generate

**What it does.** It is the last step of `make update` on its own: it writes the pages and lists, but does not delete clutter or write checksums.

**When to use it.** Normally never; use `make update`. It is kept for working on pubcheck itself.

## make checksums DIR=folder

**What it does.** It is the checksum step of `make update` for a single folder: it writes `SHA512SUMS` in that folder, for example `make checksums DIR=docs/jcs/v1.0`, whether or not it was already correct.

**When to use it.** Normally never; use `make update`. It is kept for working on pubcheck itself.

## make help

**What it does.** It lists the commands with a one line description of each. Typing `make` on its own does the same.

## How It Works

Each command runs `go run -C tools/pubcheck . <command>`, so Go builds pubcheck from the code in this repository whenever it has changed. Nothing needs to be installed apart from Git, Make, and Go. The code and its own documentation are in [tools/pubcheck](tools/pubcheck/README.md).
