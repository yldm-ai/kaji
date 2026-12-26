//go:build !js

package workflows

import (
	"fmt"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// shellVarPrefix begins the names of the environment variables that carry the values of a shell step's templates.
const shellVarPrefix = "KAJI_TEMPLATE_"

// shellPlace is where in a command a template stands, which decides how the shell reads a variable there.
type shellPlace int

const (
	placeWord shellPlace = iota
	placeDouble
	placeSingle
	placeDollarSingle
	placeArithmetic
	placeQuotedHeredoc
	placeName
)

type shellSlot struct {
	at        int
	name      string
	part      *templatePart
	value     string
	place     shellPlace
	delimiter string
}

// renderShell makes the command of a shell step. The value of a template may come from outside, so it never becomes text of the command: the command names an environment variable in its place and env sets it. Quotes around a template keep their meaning, and a value without quotes is still split into words, except for one of a webhook, which stays one argument.
func renderShell(command string, c *evalContext) (rendered string, env []string, err error) {
	if !strings.Contains(command, "{{") {
		return command, nil, nil
	}
	ct := getCompiledTemplate(command)
	if len(ct.parts) == 0 {
		return command, nil, nil
	}
	var script strings.Builder
	var slots []shellSlot
	for i := range ct.parts {
		p := &ct.parts[i]
		if !p.isExpr {
			script.WriteString(p.literal)
			continue
		}
		var value strings.Builder
		p.write(&value, c)
		s := shellSlot{at: script.Len(), name: shellVarPrefix + strconv.Itoa(len(slots)+1), part: p, value: strings.ReplaceAll(value.String(), "\x00", "")}
		script.WriteString(s.name)
		slots = append(slots, s)
	}
	src := script.String()
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return "", nil, fmt.Errorf("the command of the step cannot be read: %w", err)
	}
	placeSlots(file, slots)

	var out strings.Builder
	last := 0
	for _, s := range slots {
		out.WriteString(src[last:s.at])
		last = s.at + len(s.name)
		ref := "${" + s.name + "}"
		switch s.place {
		case placeName:
			return "", nil, fmt.Errorf("{{%s}} stands where the shell needs a name; use it as a word of the command", s.part.rawKey)
		case placeArithmetic:
			// The shell evaluates what a variable holds here once more.
			if n := strings.TrimSpace(s.value); n != "" {
				if _, err := strconv.ParseInt(n, 10, 64); err != nil {
					return "", nil, fmt.Errorf("{{%s}} stands in a calculation but is not a whole number", s.part.rawKey)
				}
			}
			out.WriteString(ref)
		case placeQuotedHeredoc:
			// Nothing is expanded here, so the value itself has to stand here. It is text for the command, unless it ends the text.
			for line := range strings.Lines(s.value) {
				if strings.TrimSpace(line) == s.delimiter {
					return "", nil, fmt.Errorf("the value of {{%s}} has the line %q, which ends the text it stands in", s.part.rawKey, s.delimiter)
				}
			}
			out.WriteString(s.value)
			continue
		case placeSingle:
			out.WriteString(`'"` + ref + `"'`)
		case placeDollarSingle:
			out.WriteString(`'"` + ref + `"$'`)
		case placeDouble:
			out.WriteString(ref)
		default:
			if strings.Contains(s.part.rawKey, "webhook") {
				ref = `"` + ref + `"`
			}
			out.WriteString(ref)
		}
		env = append(env, s.name+"="+s.value)
	}
	out.WriteString(src[last:])
	return out.String(), env, nil
}

// placeSlots finds the innermost part of the command around each slot.
func placeSlots(file *syntax.File, slots []shellSlot) {
	set := func(from, to syntax.Pos, place shellPlace, delimiter string) {
		for i := range slots {
			if s := &slots[i]; int(from.Offset()) <= s.at && s.at < int(to.Offset()) {
				// Quotes do not keep the shell from evaluating what stands in a calculation.
				if s.place == placeArithmetic && (place == placeSingle || place == placeDollarSingle || place == placeDouble) {
					continue
				}
				s.place, s.delimiter = place, delimiter
			}
		}
	}
	// A node is visited after the ones around it, so the last place set is the innermost.
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.SglQuoted:
			place := placeSingle
			if n.Dollar {
				place = placeDollarSingle
			}
			set(n.Pos(), n.End(), place, "")
		case *syntax.DblQuoted:
			set(n.Pos(), n.End(), placeDouble, "")
		case *syntax.CmdSubst, *syntax.ProcSubst:
			set(n.Pos(), n.End(), placeWord, "")
		case *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.LetClause, *syntax.CStyleLoop:
			set(n.Pos(), n.End(), placeArithmetic, "")
		case *syntax.BinaryTest:
			switch n.Op {
			case syntax.TsEql, syntax.TsNeq, syntax.TsLeq, syntax.TsGeq, syntax.TsLss, syntax.TsGtr:
				set(n.Pos(), n.End(), placeArithmetic, "")
			}
		case *syntax.UnaryTest:
			if n.Op == syntax.TsVarSet {
				set(n.X.Pos(), n.X.End(), placeName, "")
			}
		case *syntax.ParamExp:
			if n.Param != nil {
				set(n.Param.Pos(), n.Param.End(), placeName, "")
			}
			if n.Index != nil {
				set(n.Index.Pos(), n.Index.End(), placeArithmetic, "")
			}
			if n.Slice != nil {
				for _, x := range []syntax.ArithmExpr{n.Slice.Offset, n.Slice.Length} {
					if x != nil {
						set(x.Pos(), x.End(), placeArithmetic, "")
					}
				}
			}
		case *syntax.Assign:
			if n.Name != nil {
				set(n.Name.Pos(), n.Name.End(), placeName, "")
			}
			if n.Index != nil {
				set(n.Index.Pos(), n.Index.End(), placeArithmetic, "")
			}
		case *syntax.FuncDecl:
			if n.Name != nil {
				set(n.Name.Pos(), n.Name.End(), placeName, "")
			}
		case *syntax.Redirect:
			if n.Hdoc == nil {
				break
			}
			set(n.Word.Pos(), n.Word.End(), placeName, "")
			place, delimiter := placeDouble, ""
			for _, part := range n.Word.Parts {
				switch p := part.(type) {
				case *syntax.SglQuoted:
					place, delimiter = placeQuotedHeredoc, delimiter+p.Value
				case *syntax.DblQuoted:
					place = placeQuotedHeredoc
					for _, q := range p.Parts {
						if lit, ok := q.(*syntax.Lit); ok {
							delimiter += lit.Value
						}
					}
				case *syntax.Lit:
					if strings.Contains(p.Value, `\`) {
						place = placeQuotedHeredoc
					}
					delimiter += strings.ReplaceAll(p.Value, `\`, "")
				}
			}
			set(n.Hdoc.Pos(), n.Hdoc.End(), place, delimiter)
		}
		return true
	})
}
