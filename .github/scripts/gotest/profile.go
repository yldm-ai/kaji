package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// TestEvent matches the subset of `go test -json` event fields needed for profiling.
type TestEvent struct {
	Action  string  `json:"Action"`
	Package string  `json:"Package"`
	Test    string  `json:"Test"`
	Elapsed float64 `json:"Elapsed"`
	Output  string  `json:"Output"`
}

// PackageTiming holds aggregated timing data for one package.
type PackageTiming struct {
	Package   string
	Elapsed   float64
	Action    string // pass, fail, skip
	Cached    bool
	TestCount int
}

// TestTiming holds timing data for one top-level test.
type TestTiming struct {
	Package string
	Test    string
	Elapsed float64
	Action  string
}

// ProfileReport summarizes a `go test -json` run.
type ProfileReport struct {
	Packages []PackageTiming
	Tests    []TestTiming
	Failed   []TestTiming
	TotalSec float64
	Cached   int
	Passed   int
	Skipped  int
}

// ParseProfile reads `go test -json` lines from r, optionally forwarding failure output
// to failOut, and returns a ranked ProfileReport.
func ParseProfile(r io.Reader, failOut io.Writer) ProfileReport {
	var rep ProfileReport
	pkgMap := map[string]*PackageTiming{}
	pkgOut := map[string][]string{}

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev TestEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Package == "" {
			continue
		}
		pt := pkgMap[ev.Package]
		if pt == nil {
			pt = &PackageTiming{Package: ev.Package}
			pkgMap[ev.Package] = pt
		}
		if ev.Action == "output" {
			if strings.Contains(ev.Output, "(cached)") && ev.Test == "" {
				pt.Cached = true
			}
			if failOut != nil {
				pkgOut[ev.Package] = append(pkgOut[ev.Package], ev.Output)
			}
			continue
		}
		switch ev.Action {
		case "pass", "fail", "skip":
			if ev.Test != "" {
				if !strings.Contains(ev.Test, "/") {
					pt.TestCount++
					tt := TestTiming{
						Package: ev.Package,
						Test:    ev.Test,
						Elapsed: ev.Elapsed,
						Action:  ev.Action,
					}
					rep.Tests = append(rep.Tests, tt)
					if ev.Action == "fail" {
						rep.Failed = append(rep.Failed, tt)
					}
				}
			} else {
				pt.Elapsed = ev.Elapsed
				pt.Action = ev.Action
				if ev.Action == "fail" && failOut != nil {
					for _, outLine := range pkgOut[ev.Package] {
						_, _ = io.WriteString(failOut, outLine)
					}
				}
				delete(pkgOut, ev.Package)
			}
		}
	}

	for _, pt := range pkgMap {
		if pt.Action == "" {
			continue
		}
		rep.Packages = append(rep.Packages, *pt)
		rep.TotalSec += pt.Elapsed
		switch pt.Action {
		case "pass":
			rep.Passed++
			if pt.Cached {
				rep.Cached++
			}
		case "skip":
			rep.Skipped++
		case "fail":
			rep.Failed = append(rep.Failed, TestTiming{Package: pt.Package, Elapsed: pt.Elapsed, Action: "fail"})
		}
	}

	slices.SortFunc(rep.Packages, func(a, b PackageTiming) int {
		if a.Elapsed != b.Elapsed {
			if a.Elapsed > b.Elapsed {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Package, b.Package)
	})
	slices.SortFunc(rep.Tests, func(a, b TestTiming) int {
		if a.Elapsed != b.Elapsed {
			if a.Elapsed > b.Elapsed {
				return -1
			}
			return 1
		}
		if a.Package != b.Package {
			return strings.Compare(a.Package, b.Package)
		}
		return strings.Compare(a.Test, b.Test)
	})
	return rep
}

// WriteProfileSummary prints a concise ranked timing table to w.
func WriteProfileSummary(w io.Writer, rep ProfileReport, topN int, modulePrefix string) {
	if topN <= 0 {
		topN = 15
	}
	fmt.Fprintf(w, "\n=== Go Test Profile Summary ===\n")
	fmt.Fprintf(w, "Packages: %d total (%d passed, %d cached, %d skipped, %d failed) | package-time sum: %.2fs\n",
		len(rep.Packages), rep.Passed, rep.Cached, rep.Skipped, countFailedPackages(rep), rep.TotalSec)

	fmt.Fprintf(w, "\nTop %d slowest packages:\n", min(topN, len(rep.Packages)))
	for i, p := range rep.Packages {
		if i >= topN {
			break
		}
		tag := p.Action
		if p.Cached {
			tag = "cached"
		}
		name := strings.TrimPrefix(p.Package, modulePrefix)
		fmt.Fprintf(w, "  %7.2fs  [%-6s]  (%3d tests)  %s\n", p.Elapsed, tag, p.TestCount, name)
	}

	if len(rep.Tests) > 0 {
		fmt.Fprintf(w, "\nTop %d slowest tests:\n", min(topN, len(rep.Tests)))
		for i, t := range rep.Tests {
			if i >= topN {
				break
			}
			name := strings.TrimPrefix(t.Package, modulePrefix)
			fmt.Fprintf(w, "  %7.2fs  [%-4s]  %s :: %s\n", t.Elapsed, t.Action, name, t.Test)
		}
	}
}

func countFailedPackages(rep ProfileReport) int {
	n := 0
	for _, p := range rep.Packages {
		if p.Action == "fail" {
			n++
		}
	}
	return n
}
