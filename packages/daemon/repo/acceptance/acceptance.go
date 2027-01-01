// Package acceptance reads what a project asks for before work counts as accepted (the acceptance section of its kaji.yaml), and checks the evidence that the description of a pull request brings.
//
// Note: why evidence is for one commit and the project decides, see .agents/notes/implemented/process/2027-01-01-merges-wait-for-evidence.md.
package acceptance

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"go.yaml.in/yaml/v3"
)

// Policy is the acceptance section of kaji.yaml.
type Policy struct {
	// Evidence refuses to merge a pull request whose description does not show that its newest commit was tried.
	Evidence bool `yaml:"evidence"`
	// ReviewLimit holds new work while more tasks than this are In Review on the task board; 0 is no limit.
	ReviewLimit int `yaml:"reviewLimit"`
}

// Parse reads the policy in a kaji.yaml.
func Parse(file []byte) (Policy, error) {
	var doc struct {
		Acceptance Policy `yaml:"acceptance"`
	}
	// A file that says nothing about it may be broken elsewhere, which is not for this to report.
	if !bytes.Contains(file, []byte("acceptance")) {
		return Policy{}, nil
	}
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return Policy{}, fmt.Errorf("the acceptance section of kaji.yaml cannot be read: %w", err)
	}
	if doc.Acceptance.ReviewLimit < 0 {
		return Policy{}, errors.New("kaji.yaml: acceptance.reviewLimit cannot be negative")
	}
	return doc.Acceptance, nil
}

// Stricter is what both policies ask for, so that a branch cannot lift the rule it is merged under.
func (p Policy) Stricter(q Policy) Policy {
	p.Evidence = p.Evidence || q.Evidence
	if p.ReviewLimit == 0 || q.ReviewLimit != 0 && q.ReviewLimit < p.ReviewLimit {
		p.ReviewLimit = q.ReviewLimit
	}
	return p
}

// Format is what a description has to have.
const Format = `## Acceptance

- Commit: <the newest commit of the pull request>
- Device: <where it ran, such as iPhone 18 Pro with iOS 27, or a Linux host with the daemon of this commit>
- Steps: <what was done there>
- Result: PASS
- Evidence: <address of a screenshot, recording or log, or the output in a code block below>`

// minCommit is how much of a commit has to be named.
const minCommit = 7

// fields are the lines of the section, in the order they are reported.
var fields = []string{"commit", "device", "steps", "result", "evidence"}

// Check reports what the description of a pull request lacks to show that head was tried on a real device or host and worked.
func Check(body, head string) error {
	s := read([]byte(body))
	var missing []string
	if !s.found {
		missing = append(missing, `there is no section "Acceptance"`)
	} else {
		for _, f := range fields {
			if s.values[f] == "" && (f != "evidence" || !s.shown) {
				missing = append(missing, f+" is missing")
			}
		}
		commit := strings.ToLower(s.values["commit"])
		switch {
		case commit == "":
		case head == "":
			missing = append(missing, "the newest commit of the pull request is not known")
		case len(commit) < minCommit || !strings.HasPrefix(strings.ToLower(head), commit):
			missing = append(missing, fmt.Sprintf("it is for commit %s, and the newest one is %s, which nobody tried", commit, head[:min(len(head), 12)]))
		}
		if r := s.values["result"]; r != "" && r != "PASS" {
			missing = append(missing, fmt.Sprintf("the result is %q, not PASS", r))
		}
		if s.values["evidence"] != "" && !s.shown {
			missing = append(missing, "evidence is the address of a screenshot, recording or log, or the output in a code block")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("the pull request has no acceptance evidence from a real device or host: %s. Try its newest commit there and write into its description:\n\n%s", strings.Join(missing, "; "), Format)
}

// section is the acceptance section of a description.
type section struct {
	found  bool
	values map[string]string
	// shown is set when it has something to look at: a link, a picture or a block of output.
	shown bool
}

var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

func read(src []byte) section {
	s := section{values: map[string]string{}}
	level := 0
	for n := markdown.Parser().Parse(text.NewReader(src)).FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok {
			if s.found && h.Level <= level {
				break
			}
			if !s.found && strings.EqualFold(strings.TrimSpace(plain(h, src)), "acceptance") {
				s.found, level = true, h.Level
			}
			continue
		}
		if s.found {
			s.add(n, src)
		}
	}
	return s
}

func (s *section) add(block ast.Node, src []byte) {
	_ = ast.Walk(block, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			s.shown = s.shown || len(bytes.TrimSpace(n.Lines().Value(src))) > 0
			return ast.WalkSkipChildren, nil
		case *ast.HTMLBlock:
			// GitHub writes a picture with a size as a tag. A comment shows nothing.
			s.shown = s.shown || shows(n.Lines().Value(src))
		case *ast.RawHTML:
			s.shown = s.shown || shows(n.Segments.Value(src))
		case *ast.Link:
			s.shown = s.shown || isWeb(n.Destination)
		case *ast.Image:
			s.shown = s.shown || isWeb(n.Destination)
		case *ast.AutoLink:
			s.shown = s.shown || isWeb(n.URL(src))
		case *ast.Paragraph, *ast.TextBlock:
			for line := range strings.Lines(plain(n, src)) {
				name, value, ok := strings.Cut(line, ":")
				name, value = strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)
				// The format itself is no answer.
				if ok && value != "" && !strings.HasPrefix(value, "<") && s.values[name] == "" {
					s.values[name] = value
				}
			}
			if last := n.LastChild(); last != nil && n.NextSibling() != nil && s.values["steps"] == "" && strings.EqualFold(strings.TrimSpace(plain(n, src)), "steps:") {
				// The steps are a list of their own below the word.
				s.values["steps"] = strings.TrimSpace(plain(n.NextSibling(), src))
			}
		}
		return ast.WalkContinue, nil
	})
}

func isWeb(link []byte) bool {
	return bytes.HasPrefix(link, []byte("https://")) || bytes.HasPrefix(link, []byte("http://"))
}

func shows(html []byte) bool {
	html = bytes.TrimSpace(html)
	return (bytes.HasPrefix(html, []byte("<img ")) || bytes.HasPrefix(html, []byte("<video "))) && bytes.Contains(html, []byte(`src="https://`))
}

// plain is the text of n without its marks, with the line breaks of the source.
func plain(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Text:
			b.Write(n.Segment.Value(src))
			if n.SoftLineBreak() || n.HardLineBreak() {
				b.WriteByte('\n')
			}
		case *ast.AutoLink:
			b.Write(n.URL(src))
		case *ast.Image:
			b.Write(n.Destination)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}
