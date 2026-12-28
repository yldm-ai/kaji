//go:build !js

package prompts

import (
	"errors"
	"fmt"
	"strings"

	"github.com/aymerick/raymond"
	"github.com/aymerick/raymond/ast"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxRepeatedChars is how much text a template may write again, beyond writing each of its parts once, before it is refused. A rendered prompt has at most protocol.PromptBodyMaxChars, so only text that is thrown away can come near it.
const maxRepeatedChars = 1_000_000

// clipValue shortens a value that no rendered prompt has room for. A template may write it thousands of times before the prompt is refused as too long, which it still is: what is left of its text, and of the space on either side, has one character too many wherever it is written, and the text ends with a letter, so trimming does not make it fit.
func clipValue(v string) string {
	if len(v) <= protocol.PromptBodyMaxChars {
		return v
	}
	text := strings.TrimSpace(v)
	before, after, _ := strings.Cut(v, text)
	return clipText(before, " ") + clipText(text, "…") + clipText(after, " ")
}

// clipText ends text with last once it has as many characters as a rendered prompt may have.
func clipText(text, last string) string {
	n := 0
	for i := range text {
		if n == protocol.PromptBodyMaxChars {
			return text[:i] + last
		}
		n++
	}
	return text
}

var errTemplateRepeats = errors.New("the template repeats its parts too often: use fewer {{#each}} blocks, and fewer helpers in parentheses, inside each other")

// asTemplateError turns a panic of raymond into an error of the template. The library reports a fault of a template by a panic and catches only some of them: a helper with one value too many that nobody set, such as {{#if not draft}}, reads through a nil pointer, which would end the daemon.
func asTemplateError(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("the template cannot be rendered, check the values given to its helpers: %v", r)
	}
}

func execTemplate(tpl *raymond.Template, ctx map[string]any) (out string, err error) {
	defer asTemplateError(&err)
	return tpl.Exec(ctx)
}

// runsBlock reports whether raymond's helper name writes the block around it. The library knows that block only as the innermost one it is in, also when the helper is called without a block of its own.
func runsBlock(name string) bool {
	switch name {
	case "if", "unless", "with", "each", "equal":
		return true
	}
	return false
}

// checkTemplate refuses a template that raymond would never finish: a block helper written as a value inside a block, such as {{if b}} in {{#if a}}…{{/if}}, writes the block around it, which holds the helper again. Nothing can recover from the stack overflow this ends in, so it must not reach the library. Outside a block the same helper writes nothing.
func checkTemplate(prog *ast.Program, inBlock bool) error {
	if prog == nil {
		return nil
	}
	for _, stmt := range prog.Body {
		switch n := stmt.(type) {
		case *ast.MustacheStatement:
			if name := blockHelperIn(n.Expression); inBlock && name != "" {
				return helperAsValue(name, n.Line)
			}
		case *ast.PartialStatement:
			name := blockHelperIn(n.Name)
			for _, p := range n.Params {
				name = firstOf(name, blockHelperIn(p))
			}
			if name = firstOf(name, blockHelperIn(n.Hash)); inBlock && name != "" {
				return helperAsValue(name, n.Line)
			}
		case *ast.BlockStatement:
			// What stands in the head of a block already counts as inside this block, which it writes one more time.
			if err := checkTemplate(n.Program, true); err != nil {
				return err
			}
			if err := checkTemplate(n.Inverse, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func helperAsValue(name string, line int) error {
	return fmt.Errorf("line %d: {{%s …}} inside a block needs a block of its own: {{#%s …}}…{{/%s}}", line, name, name, name)
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// blockHelperIn names the first helper in n that writes the block around it, or "".
func blockHelperIn(n ast.Node) (name string) {
	eachHelper(n, func(helper string) {
		if name == "" && runsBlock(helper) {
			name = helper
		}
	})
	return name
}

// eachHelper calls f for every helper or value that n calls by name, those of the parentheses in it included.
func eachHelper(n ast.Node, f func(name string)) {
	switch n := n.(type) {
	case *ast.SubExpression:
		if n != nil {
			eachHelper(n.Expression, f)
		}
	case *ast.Expression:
		if n == nil {
			return
		}
		f(n.HelperName())
		for _, p := range n.Params {
			eachHelper(p, f)
		}
		eachHelper(n.Hash, f)
	case *ast.Hash:
		if n == nil {
			return
		}
		for _, pair := range n.Pairs {
			eachHelper(pair.Val, f)
		}
	}
}

// repeatedChars is the most text prog can write beyond writing each of its parts once, with entries values that are valueChars long together. It counts both branches of a condition, and a part that writes nothing as one character, so it bounds the work as well.
func repeatedChars(prog *ast.Program, times, entries, valueChars float64) float64 {
	if prog == nil {
		return 0
	}
	total := 0.0
	for _, stmt := range prog.Body {
		switch n := stmt.(type) {
		case *ast.ContentStatement:
			total += (times - 1) * float64(1+len(n.Value))
		case *ast.BlockStatement:
			runs := 0.0
			eachHelper(n.Expression, func(name string) {
				switch {
				case name == "each":
					runs += max(entries, 1)
				case runsBlock(name):
					runs++
				}
			})
			inner := times * max(runs, 1)
			total += times - 1 + repeatedChars(n.Program, inner, entries, valueChars) + repeatedChars(n.Inverse, inner, entries, valueChars)
		default:
			total += (times - 1) * (1 + valueChars)
		}
	}
	return total
}
