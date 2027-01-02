// Command advisories reports the security advisories that the repositories of Kaji's dependencies publish on GitHub and the OSV database does not have. It writes them as a local OSV database and lets OSV-Scanner compare the versions. `make advisories` runs it.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// ignoreFile is shared with `make vulnerabilities`.
const ignoreFile = ".github/osv-scanner.toml"

var errFound = errors.New("update these packages, or add the advisory to " + ignoreFile + " with a reason and an ignoreUntil date")

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: advisories <repository> <osv-scanner>")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, newClient(os.Getenv("GITHUB_TOKEN")), osvScanner(os.Args[2], os.Args[1]), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "advisories:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, c *client, scan scanner, out io.Writer) error {
	temp, err := os.MkdirTemp("", "advisories-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)

	// The packages in use. An empty database keeps the scanner from asking for one.
	empty := filepath.Join(temp, "empty")
	if err := writeDatabase(empty, nil); err != nil {
		return err
	}
	inventory, err := scan(ctx, empty, "--all-packages")
	if err != nil {
		return err
	}
	versions := map[pkg]string{}
	ours := 0
	for _, m := range inventory {
		if m.pkg.ecosystem != "Go" && m.pkg.ecosystem != "npm" || m.pkg.name == "stdlib" {
			continue // OSV has the advisories of the standard library.
		}
		newest, seen := versions[m.pkg]
		if !seen && unchecked(m.pkg.name) {
			ours++
		}
		// The newest version knows best where its repository is now.
		if !seen || compare(m.version, newest) > 0 {
			versions[m.pkg] = m.version
		}
	}
	if len(versions) == 0 {
		return errors.New("found no Go or npm packages")
	}
	all := sortedKeys(versions, comparePkg)

	used, uncovered, err := repositories(ctx, c, all, versions)
	if err != nil {
		return err
	}

	var mu sync.Mutex
	published := map[string][]advisory{}
	var missing []string
	err = each(ctx, 6, sortedKeys(used, strings.Compare), func(ctx context.Context, repo string) error {
		found, err := c.advisories(ctx, repo)
		mu.Lock()
		defer mu.Unlock()
		if errors.Is(err, errNotFound) {
			missing = append(missing, repo)
			return nil
		}
		published[repo] = found
		return err
	})
	if err != nil {
		return err
	}
	slices.Sort(missing)

	var records []record
	findings := map[key]finding{}
	count := 0
	for _, repo := range sortedKeys(published, strings.Compare) {
		count += len(published[repo])
		for _, a := range published[repo] {
			records = append(records, convert(a, repo, used[repo], all, findings)...)
		}
	}
	db := filepath.Join(temp, "db")
	if err := writeDatabase(db, records); err != nil {
		return err
	}
	matches, err := scan(ctx, db)
	if err != nil {
		return err
	}
	reports, err := confirm(ctx, c, matches, findings)
	if err != nil {
		return err
	}

	write(out, reports)
	if len(missing) > 0 {
		fmt.Fprintf(out, "GitHub has no repository %s.\n\n", strings.Join(missing, ", "))
	}
	if len(uncovered) > 0 {
		fmt.Fprintf(out, "Not covered, because no GitHub repository is known for them: %s.\n\n", strings.Join(uncovered, ", "))
	}
	fmt.Fprintf(out, "Checked %d advisories in %d repositories for %d packages, with %d requests. %d packages of %s were left out.\n", count, len(published), len(all)-ours-len(uncovered), c.requests.Load(), ours, strings.Join(uncheckedOwner, ", "))
	if len(reports) > 0 {
		return errFound
	}
	return nil
}

// repositories finds the GitHub repository of each package, and names the packages without one.
func repositories(ctx context.Context, c *client, all []pkg, versions map[pkg]string) (used map[string][]pkg, uncovered []string, err error) {
	var mu sync.Mutex
	used = map[string][]pkg{}
	err = each(ctx, 12, all, func(ctx context.Context, p pkg) error {
		if unchecked(p.name) {
			return nil
		}
		repo, err := c.repository(ctx, p, versions[p])
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case repo == "":
			uncovered = append(uncovered, p.name)
		case !unchecked(repo):
			used[repo] = append(used[repo], p)
		}
		return nil
	})
	slices.Sort(uncovered)
	for _, packages := range used {
		slices.SortFunc(packages, comparePkg)
	}
	return used, uncovered, err
}

// report is a finding that is confirmed for a version in use.
type report struct {
	finding
	version string
}

// confirm leaves out what OSV has, and what is about another module. It comes after the scan, because only a few advisories match and each of them takes a request.
func confirm(ctx context.Context, c *client, matches []match, findings map[key]finding) ([]report, error) {
	var reports []report
	ids := map[string]bool{}
	for _, m := range matches {
		if m.id == "" {
			continue
		}
		f, ok := findings[key{m.id, m.pkg}]
		if !ok {
			return nil, fmt.Errorf("osv-scanner reports %s for %s, which is not in the database", m.id, m.pkg.name)
		}
		reports = append(reports, report{f, m.version})
		ids[f.advisory.ID] = true
	}
	if err := ask(ctx, ids, c.inOSV); err != nil {
		return nil, err
	}
	reports = slices.DeleteFunc(reports, func(r report) bool { return ids[r.advisory.ID] })

	modules := map[string]bool{}
	for _, r := range reports {
		for _, path := range r.between() {
			modules[path] = true
		}
	}
	if err := ask(ctx, modules, c.isModule); err != nil {
		return nil, err
	}
	reports = slices.DeleteFunc(reports, func(r report) bool {
		return slices.ContainsFunc(r.between(), func(path string) bool { return modules[path] })
	})

	// Two entries of an advisory can match the same version. One that is certain comes first and stays.
	slices.SortFunc(reports, func(a, b report) int {
		return cmp.Or(comparePkg(a.pkg, b.pkg), strings.Compare(a.version, b.version), strings.Compare(a.advisory.ID, b.advisory.ID), strings.Compare(a.review, b.review))
	})
	return slices.CompactFunc(reports, func(a, b report) bool {
		return a.pkg == b.pkg && a.version == b.version && a.advisory.ID == b.advisory.ID
	}), nil
}

// ask replaces the value of every key with the answer to it.
func ask(ctx context.Context, questions map[string]bool, get func(context.Context, string) (bool, error)) error {
	var mu sync.Mutex
	return each(ctx, 8, sortedKeys(questions, strings.Compare), func(ctx context.Context, q string) error {
		yes, err := get(ctx, q)
		mu.Lock()
		defer mu.Unlock()
		questions[q] = yes
		return err
	})
}

func write(out io.Writer, reports []report) {
	certain, review := reports[:0:0], reports[:0:0]
	for _, r := range reports {
		if r.review == "" {
			certain = append(certain, r)
		} else {
			review = append(review, r)
		}
	}
	for _, part := range []struct {
		title   string
		reports []report
	}{{"Advisories about versions in use", certain}, {"Advisories that a person has to look at", review}} {
		if len(part.reports) == 0 {
			continue
		}
		ids := map[string]bool{}
		for _, r := range part.reports {
			ids[r.advisory.ID] = true
		}
		fmt.Fprintf(out, "%s: %d\n", part.title, len(ids))
		for i, r := range part.reports {
			if i == 0 || r.pkg != part.reports[i-1].pkg || r.version != part.reports[i-1].version {
				fmt.Fprintf(out, "\n%s %s\n", r.pkg.name, r.version)
			}
			fixed := "no fixed version named"
			if r.patched != "" {
				fixed = "fixed in " + r.patched
			}
			fmt.Fprintf(out, "  %s, %s, %s\n", r.advisory.URL, oneLine(r.advisory.Severity), oneLine(fixed))
			if r.review != "" {
				fmt.Fprintf(out, "    %s\n", oneLine(r.review))
			}
		}
		fmt.Fprintln(out)
	}
}

// oneLine keeps the text of an advisory from breaking the output, or from starting a line that GitHub Actions takes for a command.
func oneLine(text string) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	return text
}

func sortedKeys[K comparable, V any](m map[K]V, compare func(a, b K) int) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compare)
	return keys
}
