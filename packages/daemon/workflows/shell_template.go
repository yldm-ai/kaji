//go:build !js

package workflows

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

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
	envPrefix string
	renderRef string
	prefix    string
	part      *templatePart
	place     shellPlace
	delimiter string
}

type compiledShellTemplate struct {
	passthrough      bool
	hasQuotedHeredoc bool
	hasDynamicCheck  bool // true if any slot is placeName, placeArithmetic, or placeQuotedHeredoc
	staticRendered   string
	tail             string
	slots            []shellSlot
	envCount         int
}

var (
	shellTplCacheMu sync.RWMutex
	shellTplCache   = make(map[string]*compiledShellTemplate)
)

func getCompiledShellTemplate(command string) (*compiledShellTemplate, error) {
	shellTplCacheMu.RLock()
	st, ok := shellTplCache[command]
	shellTplCacheMu.RUnlock()
	if ok {
		return st, nil
	}

	ct := getCompiledTemplate(command)
	if len(ct.parts) == 0 {
		st = &compiledShellTemplate{passthrough: true}
		shellTplCacheMu.Lock()
		if len(shellTplCache) >= maxCompiledCacheEntries {
			clear(shellTplCache)
		}
		shellTplCache[command] = st
		shellTplCacheMu.Unlock()
		return st, nil
	}

	var script strings.Builder
	script.Grow(len(command) + len(ct.parts)*16)
	slots := make([]shellSlot, 0, len(ct.parts)/2+1)
	for i := range ct.parts {
		p := &ct.parts[i]
		if !p.isExpr {
			script.WriteString(p.literal)
			continue
		}
		name := shellVarPrefix + strconv.Itoa(len(slots)+1)
		slots = append(slots, shellSlot{
			at:        script.Len(),
			name:      name,
			envPrefix: name + "=",
			part:      p,
		})
		script.WriteString(name)
	}
	src := script.String()
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return nil, fmt.Errorf("the command of the step cannot be read: %w", err)
	}
	placeSlots(file, slots)

	st = &compiledShellTemplate{slots: slots}
	var out strings.Builder
	last := 0
	for i := range slots {
		s := &slots[i]
		s.prefix = src[last:s.at]
		last = s.at + len(s.name)
		ref := "${" + s.name + "}"
		switch s.place {
		case placeName:
			st.hasDynamicCheck = true
		case placeArithmetic:
			st.hasDynamicCheck = true
			s.renderRef = ref
			st.envCount++
		case placeQuotedHeredoc:
			st.hasQuotedHeredoc = true
			st.hasDynamicCheck = true
		case placeSingle:
			s.renderRef = `'"` + ref + `"'`
			st.envCount++
		case placeDollarSingle:
			s.renderRef = `'"` + ref + `"$'`
			st.envCount++
		case placeDouble:
			s.renderRef = ref
			st.envCount++
		default:
			if strings.Contains(s.part.rawKey, "webhook") {
				s.renderRef = `"` + ref + `"`
			} else {
				s.renderRef = ref
			}
			st.envCount++
		}
	}
	st.tail = src[last:]
	if !st.hasQuotedHeredoc {
		out.Grow(len(src) + len(slots)*8)
		for i := range slots {
			out.WriteString(slots[i].prefix)
			out.WriteString(slots[i].renderRef)
		}
		out.WriteString(st.tail)
		st.staticRendered = out.String()
	}

	shellTplCacheMu.Lock()
	if len(shellTplCache) >= maxCompiledCacheEntries {
		clear(shellTplCache)
	}
	shellTplCache[command] = st
	shellTplCacheMu.Unlock()
	return st, nil
}

func evalShellSlotValue(p *templatePart, c *evalContext, buf *strings.Builder) string {
	buf.Reset()
	p.write(buf, c)
	v := buf.String()
	if strings.IndexByte(v, 0) >= 0 {
		v = strings.ReplaceAll(v, "\x00", "")
	}
	return v
}

// renderShell makes the command of a shell step. The value of a template may come from outside, so it never becomes text of the command: the command names an environment variable in its place and env sets it. Quotes around a template keep their meaning, and a value without quotes is still split into words, except for one of a webhook, which stays one argument.
func renderShell(command string, c *evalContext) (rendered string, env []string, err error) {
	if !strings.Contains(command, "{{") {
		return command, nil, nil
	}
	st, err := getCompiledShellTemplate(command)
	if err != nil {
		return "", nil, err
	}
	if st.passthrough {
		return command, nil, nil
	}

	var valBuf strings.Builder
	if !st.hasDynamicCheck {
		if st.envCount > 0 {
			env = make([]string, st.envCount)
			for i := range st.slots {
				s := &st.slots[i]
				val := evalShellSlotValue(s.part, c, &valBuf)
				env[i] = s.envPrefix + val
			}
		}
		return st.staticRendered, env, nil
	}

	if st.envCount > 0 {
		env = make([]string, 0, st.envCount)
	}
	if !st.hasQuotedHeredoc {
		for i := range st.slots {
			s := &st.slots[i]
			switch s.place {
			case placeName:
				return "", nil, fmt.Errorf("{{%s}} stands where the shell needs a name; use it as a word of the command", s.part.rawKey)
			case placeArithmetic:
				val := evalShellSlotValue(s.part, c, &valBuf)
				// The shell evaluates what a variable holds here once more.
				if n := strings.TrimSpace(val); n != "" {
					if _, err := strconv.ParseInt(n, 10, 64); err != nil {
						return "", nil, fmt.Errorf("{{%s}} stands in a calculation but is not a whole number", s.part.rawKey)
					}
				}
				env = append(env, s.envPrefix+val)
			default:
				val := evalShellSlotValue(s.part, c, &valBuf)
				env = append(env, s.envPrefix+val)
			}
		}
		return st.staticRendered, env, nil
	}

	var texts []heredocText
	var out strings.Builder
	out.Grow(len(command) + len(st.slots)*16)
	for i := range st.slots {
		s := &st.slots[i]
		out.WriteString(s.prefix)
		switch s.place {
		case placeName:
			return "", nil, fmt.Errorf("{{%s}} stands where the shell needs a name; use it as a word of the command", s.part.rawKey)
		case placeArithmetic:
			val := evalShellSlotValue(s.part, c, &valBuf)
			if n := strings.TrimSpace(val); n != "" {
				if _, err := strconv.ParseInt(n, 10, 64); err != nil {
					return "", nil, fmt.Errorf("{{%s}} stands in a calculation but is not a whole number", s.part.rawKey)
				}
			}
			out.WriteString(s.renderRef)
			env = append(env, s.envPrefix+val)
		case placeQuotedHeredoc:
			val := evalShellSlotValue(s.part, c, &valBuf)
			// Nothing is expanded here, so the value itself has to stand here.
			from := out.Len()
			out.WriteString(val)
			texts = append(texts, heredocText{slot: s, from: from, to: out.Len()})
		default:
			val := evalShellSlotValue(s.part, c, &valBuf)
			out.WriteString(s.renderRef)
			env = append(env, s.envPrefix+val)
		}
	}
	out.WriteString(st.tail)
	rendered = out.String()
	for _, t := range texts {
		if t.endsText(rendered) {
			return "", nil, fmt.Errorf("the value of {{%s}} makes the line %q, which ends the text it stands in", t.slot.part.rawKey, t.slot.delimiter)
		}
	}
	return rendered, env, nil
}

// heredocText is a value that stands as itself in a text whose delimiter is quoted, from byte from to byte to of the rendered command.
type heredocText struct {
	slot     *shellSlot
	from, to int
}

// endsText reports whether one of the lines the value is part of, with what stands before and after it, is the delimiter.
func (t heredocText) endsText(command string) bool {
	from := strings.LastIndexByte(command[:t.from], '\n') + 1
	to := len(command)
	if i := strings.IndexByte(command[t.to:], '\n'); i >= 0 {
		to = t.to + i
	}
	for line := range strings.Lines(command[from:to]) {
		if strings.TrimSpace(line) == t.slot.delimiter {
			return true
		}
	}
	return false
}

// placeSlots finds the innermost part of the command around each slot.
func placeSlots(file *syntax.File, slots []shellSlot) {
	set := func(from, to syntax.Pos, place shellPlace, delimiter string) {
		lo, hi := int(from.Offset()), int(to.Offset())
		for i := range slots {
			s := &slots[i]
			if s.at >= hi {
				break
			}
			if lo <= s.at {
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
				if x := n.Slice.Offset; x != nil {
					set(x.Pos(), x.End(), placeArithmetic, "")
				}
				if x := n.Slice.Length; x != nil {
					set(x.Pos(), x.End(), placeArithmetic, "")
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
