//go:build !js

package workflows

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkInputNames refuses names in vars that have no effect in wf, such as a mistyped one, which would otherwise be left out without a word. A name counts when wf declares it, and also when wf only reads it, as `${{ inputs.pr }}` does.
func checkInputNames(wf protocol.WorkflowSpec, vars map[string]string) error {
	if len(vars) == 0 {
		return nil
	}
	known, err := inputNames(wf)
	if err != nil {
		return err
	}
	var unknown []string
	for name := range vars {
		if _, ok := known[name]; !ok {
			unknown = append(unknown, strconv.Quote(name))
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	what, takes := "input", "no inputs"
	if len(unknown) > 1 {
		what = "inputs"
	}
	maps.DeleteFunc(known, func(_ string, listed bool) bool { return !listed })
	if len(known) > 0 {
		takes = strings.Join(slices.Sorted(maps.Keys(known)), ", ")
	}
	return fmt.Errorf("unknown %s %s: workflow %q takes %s", what, strings.Join(unknown, ", "), wf.ID, takes)
}

// inputNames are the names that wf declares as inputs or variables, and those that an expression anywhere in it reads. The value says whether a message lists the name.
func inputNames(wf protocol.WorkflowSpec) (map[string]bool, error) {
	names := map[string]bool{}
	for name := range wf.Inputs {
		names[name] = true
	}
	for name := range wf.Variables {
		names[name] = true
	}
	// The source repeats what the fields say, and has comments besides.
	wf.YAMLSource = ""
	raw, err := json.Marshal(wf)
	if err != nil {
		return nil, err
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	var walk func(key string, v any)
	walk = func(key string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, item := range v {
				walk(k, item)
			}
		case []any:
			for _, item := range v {
				walk(key, item)
			}
		case string:
			// A guard is an expression without braces around it.
			if key == "when" && !strings.Contains(v, "{{") {
				readNames(v, names)
				return
			}
			for _, m := range templateRe.FindAllStringSubmatch(v, -1) {
				readNames(m[1], names)
				// A variable named like the whole text between the braces comes before the expression (templatePart.write). Nobody means one by an expression or by what the run itself provides, so only a number is listed.
				if src := strings.TrimSpace(m[1]); !names[src] {
					toks, _ := tokenize(src)
					names[src] = len(toks) == 2 && toks[0].kind == tokNumber
				}
			}
		}
	}
	walk("", doc)
	return names, nil
}

// readNames adds the variables that the expression src reads to names. What is no expression is itself the name of a variable (templatePart.write).
func readNames(src string, names map[string]bool) {
	if _, err := getCompiledExpr(src); err != nil {
		names[strings.TrimSpace(src)] = true
		return
	}
	toks, _ := tokenize(src)
	for _, tok := range toks {
		if tok.kind != tokPath {
			continue
		}
		switch tok.text {
		case "true", "false", "null":
			continue
		}
		if p := compilePath(tok.text); p.ns == nsBare || p.ns == nsInputs || p.ns == nsEvent {
			names[p.key] = true
		}
	}
}
