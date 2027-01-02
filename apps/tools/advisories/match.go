package main

import (
	"cmp"
	"fmt"
	"strings"

	"golang.org/x/mod/module"
)

type pkg struct{ ecosystem, name string }

func comparePkg(a, b pkg) int {
	return cmp.Or(strings.Compare(a.ecosystem, b.ecosystem), strings.Compare(a.name, b.name))
}

// target is a package that an entry of an advisory may be about.
type target struct {
	pkg pkg
	// review says why a person has to decide whether the entry is about the package at all.
	review string
	// path is what the advisory names when it lies below the module. It may be a module of its own, which only the proxy knows.
	path string
}

// targets finds the packages that an entry is about. repo is the repository of the advisory, used has the packages that come from it, and all every package of Kaji.
func (v vulnerability) targets(repo string, used, all []pkg) []target {
	name := strings.TrimSpace(v.Package.Name)
	ecosystem, known := map[string]string{"go": "Go", "npm": "npm", "other": "", "": ""}[strings.ToLower(strings.TrimSpace(v.Package.Ecosystem))]
	if !known {
		return nil
	}
	fits := func(p pkg) bool { return ecosystem == "" || p.ecosystem == ecosystem }
	var found []target
	for _, p := range all {
		if fits(p) && strings.EqualFold(p.name, name) {
			found = append(found, target{pkg: p})
		}
	}
	// Names in npm are exact: another name is another package.
	if len(found) > 0 || ecosystem == "npm" && name != "" {
		return found
	}
	domain, _, slash := strings.Cut(name, "/")
	isPath := slash && strings.Contains(domain, ".")
	var above []target
	for _, p := range used {
		if !fits(p) {
			continue
		}
		if !isPath {
			review := "the advisory names no package"
			if name != "" {
				review = fmt.Sprintf("the advisory names %q", name)
			}
			found = append(found, target{pkg: p, review: review})
			continue
		}
		if p.ecosystem != "Go" {
			continue
		}
		ours, theirs := withoutMajor(p.name), withoutMajor(name)
		switch {
		case ours == theirs:
			found = append(found, target{pkg: p})
		case strings.HasPrefix(theirs, ours+"/"), strings.HasPrefix(theirs, strings.ToLower(p.name)+"/"):
			above = append(above, target{pkg: p, path: name})
		case strings.HasPrefix(ours, theirs+"/"), theirs == "github.com/"+repo:
			found = append(found, target{pkg: p, review: "the advisory is about " + name})
		}
	}
	// A package lies in the module with the longest path above it.
	longest := 0
	for _, t := range above {
		longest = max(longest, len(withoutMajor(t.pkg.name)))
	}
	for _, t := range above {
		if len(withoutMajor(t.pkg.name)) == longest {
			found = append(found, t)
		}
	}
	return found
}

func withoutMajor(path string) string {
	path = strings.ToLower(path)
	if prefix, _, ok := module.SplitPathVersion(path); ok {
		return prefix
	}
	return path
}

// between are the paths from t.path up to the module that may be modules of their own. There are none when the advisory names the module itself, also in another major version.
func (t target) between() []string {
	var paths []string
	ours := withoutMajor(t.pkg.name)
	for path := t.path; path != "" && withoutMajor(path) != ours; path = path[:strings.LastIndex(path, "/")] {
		paths = append(paths, path)
	}
	return paths
}

// record is an advisory in the OSV format, https://ossf.github.io/osv-schema/.
type record struct {
	SchemaVersion string     `json:"schema_version"`
	ID            string     `json:"id"`
	Aliases       []string   `json:"aliases"`
	Modified      string     `json:"modified"`
	Published     string     `json:"published,omitempty"`
	Summary       string     `json:"summary"`
	Affected      []affected `json:"affected"`
}

type affected struct {
	Package struct {
		Ecosystem string `json:"ecosystem"`
		Name      string `json:"name"`
	} `json:"package"`
	Ranges []events `json:"ranges"`
}

type events struct {
	Type   string              `json:"type"`
	Events []map[string]string `json:"events"`
}

// finding is what a record says about one package.
type finding struct {
	target
	advisory advisory
	patched  string
}

// key names a finding by the ID of its record and the package.
type key struct {
	id  string
	pkg pkg
}

// convert makes one record of every entry of an advisory, so that a match tells which entry it comes from. The ID of the advisory is an alias of its records, and OSV-Scanner ignores by alias too.
func convert(a advisory, repo string, used, all []pkg, findings map[key]finding) []record {
	if a.Withdrawn != "" {
		return nil
	}
	entries := a.Vulnerabilities
	if len(entries) == 0 {
		entries = []vulnerability{{}}
	}
	var records []record
	for i, v := range entries {
		targets := v.targets(repo, used, all)
		if len(targets) == 0 {
			continue
		}
		spans, readable := parseRange(v.Range, v.Patched)
		if !readable {
			spans = []span{{low: "0"}}
		}
		r := record{SchemaVersion: "1.7.0", ID: fmt.Sprintf("%s#%d", a.ID, i), Aliases: []string{a.ID}, Modified: a.Updated, Published: a.Published, Summary: a.Summary}
		if a.CVE != "" {
			r.Aliases = append(r.Aliases, a.CVE)
		}
		for _, t := range targets {
			if !readable {
				t.review = strings.TrimPrefix(t.review+", and ", ", and ") + fmt.Sprintf("the affected versions %q cannot be read", v.Range)
			}
			findings[key{r.ID, t.pkg}] = finding{target: t, advisory: a, patched: v.Patched}
			r.Affected = append(r.Affected, affectedVersions(t.pkg, spans))
		}
		records = append(records, r)
	}
	return records
}

func affectedVersions(p pkg, spans []span) affected {
	var a affected
	a.Package.Ecosystem, a.Package.Name = p.ecosystem, p.name
	for _, s := range spans {
		e := []map[string]string{{"introduced": s.low}}
		switch {
		case s.high != "" && s.last:
			e = append(e, map[string]string{"last_affected": s.high})
		case s.high != "":
			e = append(e, map[string]string{"fixed": s.high})
		}
		a.Ranges = append(a.Ranges, events{Type: "SEMVER", Events: e})
	}
	return a
}
