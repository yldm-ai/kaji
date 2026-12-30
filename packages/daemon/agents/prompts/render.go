//go:build !js

// Package prompts is the daemon's saved prompt library (Alma prompt apps, Amp's editable built-in prompts): it resolves a prompt by name across the repository, the daemon and the built-in prompts, renders its Handlebars template with the prompt's fields and the workspace's git variables, and sends the result to a session.
package prompts

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aymerick/raymond"
	"github.com/aymerick/raymond/ast"
	"github.com/aymerick/raymond/parser"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxCachedTemplates = 512

type tplOpKind uint8

const (
	opLiteral tplOpKind = iota
	opVar
	opJumpIfFalse
	opJumpIfTrue
	opJump
)

type tplOp struct {
	kind   tplOpKind
	text   string
	varIdx int32
	jump   int
}

type fastTemplate struct {
	ops       []tplOp
	varNames  []string
	staticLen int
}

type cachedTpl struct {
	tpl  *raymond.Template
	prog *ast.Program
	fast *fastTemplate
}

var (
	tplCacheMu sync.RWMutex
	tplCache   = make(map[string]*cachedTpl, 32)
	// tplFaults are the texts that are no template, with what is wrong with each.
	tplFaults = make(map[string]error)
)

func isBuiltinHelperName(name string) bool {
	switch name {
	case "if", "unless", "with", "each", "log", "lookup", "equal", "this":
		return true
	}
	return false
}

func simplePathName(n ast.Node) (string, bool) {
	p, ok := n.(*ast.PathExpression)
	if !ok || p.Data || p.Scoped || p.Depth != 0 || len(p.Parts) != 1 {
		return "", false
	}
	name := p.Parts[0]
	// A name in brackets, {{[name]}}, is raymond's to read.
	if name == "this" || strings.HasPrefix(name, "[") {
		return "", false
	}
	return name, true
}

func internFastVar(ft *fastTemplate, name string) int32 {
	for i, existing := range ft.varNames {
		if existing == name {
			return int32(i)
		}
	}
	idx := int32(len(ft.varNames))
	ft.varNames = append(ft.varNames, name)
	return idx
}

func compileFastProgram(prog *ast.Program, ft *fastTemplate) bool {
	if prog == nil {
		return true
	}
	for _, stmt := range prog.Body {
		switch n := stmt.(type) {
		case *ast.ContentStatement:
			if n.Value != "" {
				ft.ops = append(ft.ops, tplOp{kind: opLiteral, text: n.Value})
				ft.staticLen += len(n.Value)
			}
		case *ast.CommentStatement:
			// Comments emit nothing.
		case *ast.MustacheStatement:
			if n.Expression == nil || len(n.Expression.Params) != 0 || n.Expression.Hash != nil {
				return false
			}
			name, ok := simplePathName(n.Expression.Path)
			if !ok || isBuiltinHelperName(name) {
				return false
			}
			ft.ops = append(ft.ops, tplOp{kind: opVar, varIdx: internFastVar(ft, name)})
		case *ast.BlockStatement:
			if n.Expression == nil || n.Expression.Hash != nil || len(n.Expression.Params) != 1 {
				return false
			}
			if (n.Program != nil && len(n.Program.BlockParams) != 0) || (n.Inverse != nil && len(n.Inverse.BlockParams) != 0) {
				return false
			}
			helper := n.Expression.HelperName()
			var kind tplOpKind
			switch helper {
			case "if":
				kind = opJumpIfFalse
			case "unless":
				kind = opJumpIfTrue
			default:
				return false
			}
			condName, ok := simplePathName(n.Expression.Params[0])
			if !ok {
				return false
			}
			branchIdx := len(ft.ops)
			ft.ops = append(ft.ops, tplOp{kind: kind, varIdx: internFastVar(ft, condName)})
			if !compileFastProgram(n.Program, ft) {
				return false
			}
			if n.Inverse != nil && len(n.Inverse.Body) > 0 {
				jumpIdx := len(ft.ops)
				ft.ops = append(ft.ops, tplOp{kind: opJump})
				ft.ops[branchIdx].jump = len(ft.ops)
				if !compileFastProgram(n.Inverse, ft) {
					return false
				}
				ft.ops[jumpIdx].jump = len(ft.ops)
			} else {
				ft.ops[branchIdx].jump = len(ft.ops)
			}
		default:
			return false
		}
	}
	return true
}

func compileFastTemplate(prog *ast.Program) *fastTemplate {
	ft := &fastTemplate{ops: make([]tplOp, 0, len(prog.Body)*2)}
	if !compileFastProgram(prog, ft) {
		return nil
	}
	return ft
}

// parseTemplate is parser.Parse, which leaves a goroutine behind for each text that it gives up on: its lexer waits forever for somebody to take the next token. A text that is no template is therefore parsed only once.
func parseTemplate(body string) (*ast.Program, error) {
	tplCacheMu.RLock()
	fault := tplFaults[body]
	tplCacheMu.RUnlock()
	if fault != nil {
		return nil, fault
	}
	prog, err := parser.Parse(body)
	if err != nil {
		tplCacheMu.Lock()
		if len(tplFaults) >= maxCachedTemplates {
			clear(tplFaults)
		}
		tplFaults[body] = err
		tplCacheMu.Unlock()
	}
	return prog, err
}

func cachedTemplate(body string) (ct *cachedTpl, err error) {
	defer asTemplateError(&err)
	tplCacheMu.RLock()
	ct, ok := tplCache[body]
	tplCacheMu.RUnlock()
	if ok {
		return ct, nil
	}
	prog, err := parseTemplate(body)
	if err != nil {
		return nil, err
	}
	if err := checkTemplate(prog, false); err != nil {
		return nil, err
	}
	parsed, err := raymond.Parse(body)
	if err != nil {
		return nil, err
	}
	// raymond's stock log helper writes its argument to the process log; a template must not reach the daemon's log, so here it renders nothing.
	parsed.RegisterHelper("log", func(string) string { return "" })
	entry := &cachedTpl{
		tpl:  parsed,
		prog: prog,
		fast: compileFastTemplate(prog),
	}
	tplCacheMu.Lock()
	if existing, ok := tplCache[body]; ok {
		tplCacheMu.Unlock()
		return existing, nil
	}
	if len(tplCache) >= maxCachedTemplates {
		clear(tplCache)
	}
	tplCache[body] = entry
	tplCacheMu.Unlock()
	return entry, nil
}

type resolvedFieldVal struct {
	name   string
	str    string
	b      bool
	isBool bool
}

type resolvedSlot struct {
	str    string
	b      bool
	isBool bool
	set    bool
}

func execFastTemplate(ft *fastTemplate, fields []resolvedFieldVal, vars map[string]string) string {
	nVars := len(ft.varNames)
	var stackSlots [16]resolvedSlot
	var slots []resolvedSlot
	if nVars <= len(stackSlots) {
		slots = stackSlots[:nVars]
	} else {
		slots = make([]resolvedSlot, nVars)
	}
	extra := 0
	// Populate fields first (last field with a given name wins, matching map overwrite semantics).
	for i := range fields {
		f := &fields[i]
		for vi, name := range ft.varNames {
			if name == f.name {
				slots[vi] = resolvedSlot{str: f.str, b: f.b, isBool: f.isBool, set: true}
				break
			}
		}
	}
	for vi, name := range ft.varNames {
		sl := &slots[vi]
		if !sl.set {
			sl.str = clipValue(vars[name])
		}
		if sl.isBool {
			extra += 5
		} else {
			extra += len(sl.str)
		}
	}

	var sb strings.Builder
	sb.Grow(ft.staticLen + extra)
	ops := ft.ops
	for pc := 0; pc < len(ops); {
		op := &ops[pc]
		switch op.kind {
		case opLiteral:
			sb.WriteString(op.text)
			pc++
		case opVar:
			sl := &slots[op.varIdx]
			if sl.isBool {
				if sl.b {
					sb.WriteString("true")
				} else {
					sb.WriteString("false")
				}
			} else if sl.str != "" {
				sb.WriteString(sl.str)
			}
			pc++
		case opJumpIfFalse:
			sl := &slots[op.varIdx]
			truthy := len(sl.str) > 0
			if sl.isBool {
				truthy = sl.b
			}
			if !truthy {
				pc = op.jump
			} else {
				pc++
			}
		case opJumpIfTrue:
			sl := &slots[op.varIdx]
			truthy := len(sl.str) > 0
			if sl.isBool {
				truthy = sl.b
			}
			if truthy {
				pc = op.jump
			} else {
				pc++
			}
		case opJump:
			pc = op.jump
		}
	}
	return sb.String()
}

// Render fills p's body with the field values (a field without one takes its default) and the built-in variables vars. Templates are data: they get raymond's stock block helpers ({{#if}}, {{#unless}}, {{#each}}, {{#with}}) and nothing that reaches the file system, the log or the network. Values are inserted as written, without HTML escaping. A required field left empty fails with a *protocol.MissingPromptFieldsError, and a rendered text over protocol.PromptBodyMaxChars fails too.
func Render(p protocol.SavedPrompt, values map[string]string, vars map[string]string) (string, error) {
	hasTemplate := strings.Contains(p.Body, "{{")
	var ct *cachedTpl
	var ctErr error
	useFast := false
	if hasTemplate {
		ct, ctErr = cachedTemplate(p.Body)
		useFast = ctErr == nil && ct.fast != nil
	}

	var ctx map[string]any
	var stackFields [16]resolvedFieldVal
	var fastFields []resolvedFieldVal
	if hasTemplate {
		if useFast {
			if len(p.Fields) <= len(stackFields) {
				fastFields = stackFields[:0]
			} else {
				fastFields = make([]resolvedFieldVal, 0, len(p.Fields))
			}
		} else {
			ctx = make(map[string]any, len(vars)+len(p.Fields))
			for k, v := range vars {
				ctx[k] = raymond.SafeString(clipValue(v))
			}
		}
	}
	var missing []string
	for _, f := range p.Fields {
		v, ok := values[f.Name]
		if !ok {
			v = f.DefaultOn(time.Now())
		}
		v = strings.TrimSpace(v)
		switch f.EffectiveType() {
		case protocol.PromptFieldBool:
			b := false
			if v != "" {
				parsed, err := strconv.ParseBool(v)
				if err != nil {
					return "", fmt.Errorf("field %s: %q is not true or false", f.Name, v)
				}
				b = parsed
			}
			if hasTemplate {
				if useFast {
					fastFields = append(fastFields, resolvedFieldVal{name: f.Name, b: b, isBool: true})
				} else {
					ctx[f.Name] = b
				}
			}
			continue
		case protocol.PromptFieldNumber:
			if v != "" {
				if _, err := strconv.ParseFloat(v, 64); err != nil {
					return "", fmt.Errorf("field %s: %q is not a number", f.Name, v)
				}
			}
		case protocol.PromptFieldDate:
			if v != "" {
				if _, err := time.Parse(time.DateOnly, v); err != nil {
					return "", fmt.Errorf("field %s: %q is not a day such as 2026-12-31", f.Name, v)
				}
			}
		case protocol.PromptFieldFile, protocol.PromptFieldImage:
			v = strings.Join(protocol.PromptFieldPaths(v), ", ")
		case protocol.PromptFieldSelect:
			if v != "" && !slices.Contains(f.Options, v) {
				return "", fmt.Errorf("field %s: %q is not one of %s", f.Name, v, strings.Join(f.Options, ", "))
			}
		}
		if v == "" && f.Required {
			missing = append(missing, f.Name)
		}
		if hasTemplate {
			if useFast {
				fastFields = append(fastFields, resolvedFieldVal{name: f.Name, str: clipValue(v)})
			} else {
				ctx[f.Name] = raymond.SafeString(clipValue(v))
			}
		}
	}
	if len(missing) > 0 {
		return "", &protocol.MissingPromptFieldsError{Fields: missing}
	}
	var out string
	if !hasTemplate {
		out = strings.TrimSpace(p.Body)
	} else if useFast {
		out = strings.TrimSpace(execFastTemplate(ct.fast, fastFields, vars))
	} else {
		if ctErr != nil {
			return "", fmt.Errorf("prompt %s: %w", p.Name, ctErr)
		}
		valueChars := 0
		for k, v := range ctx {
			valueChars += len(k) + len(raymond.Str(v))
		}
		if repeatedChars(ct.prog, 1, float64(len(ctx)), float64(valueChars)) > maxRepeatedChars {
			return "", fmt.Errorf("prompt %s: %w", p.Name, errTemplateRepeats)
		}
		rendered, err := execTemplate(ct.tpl, ctx)
		if err != nil {
			return "", fmt.Errorf("prompt %s: %w", p.Name, err)
		}
		out = strings.TrimSpace(rendered)
	}
	if len(out) > protocol.PromptBodyMaxChars {
		if utf8.RuneCountInString(out) > protocol.PromptBodyMaxChars {
			return "", fmt.Errorf("prompt %s renders more than %d characters", p.Name, protocol.PromptBodyMaxChars)
		}
	}
	return out, nil
}

// TemplateUses reports whether body mentions the variable name, so variables that need git or the forge are only read for templates that use them.
func TemplateUses(body, name string) bool { return strings.Contains(body, name) }
