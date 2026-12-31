//go:build !js

package cmdutil

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/mattn/go-runewidth"
	"github.com/tidwall/gjson"
	"go.yaml.in/yaml/v3"
)

// Global output options, mirroring Paseo's `-o/--format`, `-q/--quiet` and `--no-headers`.
var (
	FlagFormat    string
	FlagQuiet     bool
	FlagNoHeaders bool
)

const (
	FormatTable = "table"
	FormatJSON  = "json"
	FormatYAML  = "yaml"
)

// OutputFormat resolves the effective format; --json is an alias for --format json.
func OutputFormat() string {
	if FlagJSONOut {
		return FormatJSON
	}
	f := strings.ToLower(strings.TrimSpace(FlagFormat))
	if f == "" {
		return FormatTable
	}
	return f
}

func ValidateOutputFlags() error {
	switch OutputFormat() {
	case FormatTable, FormatJSON, FormatYAML:
		return nil
	default:
		return fmt.Errorf("unsupported --format %q (use table, json or yaml)", FlagFormat)
	}
}

// ValidateStreamFormat refuses YAML for a command that prints while something goes on: it has text or one JSON document per line.
func ValidateStreamFormat(command string) error {
	if OutputFormat() == FormatYAML {
		return fmt.Errorf("%s prints text or, with --json, one JSON document per line, but not yaml", command)
	}
	return nil
}

// StructuredOutput reports whether the command should print machine-readable data instead of human text.
func StructuredOutput() bool {
	return OutputFormat() != FormatTable
}

func PrintOutput(v any, human func()) {
	writeOutput(os.Stdout, v, human)
}

// PrintOutputIDs prints a result whose identifiers --quiet cannot find by itself, such as a list inside an object.
func PrintOutputIDs(v any, ids []string, human func()) {
	if FlagQuiet && !StructuredOutput() {
		for _, id := range ids {
			PrintText(id + "\n")
		}
		return
	}
	PrintOutput(v, human)
}

// PrintDone reports a finished action on one thing: its name and ID as data, or the sentence for people.
func PrintDone(action, id, sentence string) {
	res := map[string]any{"action": action}
	if id != "" {
		res["id"] = id
	}
	PrintOutput(res, func() { fmt.Println(sentence) })
}

// StoppedAt is the error of a command that did several things in turn and ended at one that failed. left is how many it did not try. The command prints what it did before.
func StoppedAt(what string, err error, left int) error {
	if left > 0 {
		return fmt.Errorf("%s: %w (%d more not tried)", what, err, left)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// outputErr is why the first part of the output that did not arrive could not be written.
var outputErr atomic.Pointer[error]

// Stdout is the standard output for what a command prints outside of PrintOutput, such as the lines of a follower. It notes what does not arrive, which fmt.Print tells nobody.
var Stdout io.Writer = notedWriter{stdout{}}

// stdout is what os.Stdout is at the time of a write.
type stdout struct{}

// stdoutMu lets a write of another goroutine, such as the progress of a run, end before os.Stdout is exchanged.
var stdoutMu sync.RWMutex

func (stdout) Write(b []byte) (int, error) {
	stdoutMu.RLock()
	defer stdoutMu.RUnlock()
	return os.Stdout.Write(b)
}

func exchangeStdout(f *os.File) (before *os.File) {
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	before, os.Stdout = os.Stdout, f
	return before
}

// PrintText prints a text that the user asked for, such as a file or a conversation, and notes when it does not arrive.
func PrintText(text string) {
	_, _ = io.WriteString(Stdout, text)
}

// noteWritten keeps why a result is not whole where it went, as on a full disk. The command would otherwise end as if a script could use it.
func noteWritten(err error) {
	if err != nil {
		err = fmt.Errorf("write the result: %w", err)
		outputErr.CompareAndSwap(nil, &err)
	}
}

// notedWriter notes what does not arrive in the writer behind it.
type notedWriter struct{ io.Writer }

func (w notedWriter) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	noteWritten(err)
	return n, err
}

// OutputError returns why a result could not be written, once. A command that prints until it is stopped asks after each part and ends, because the rest would be lost as well.
func OutputError() error {
	if err := outputErr.Swap(nil); err != nil {
		return *err
	}
	return nil
}

var (
	jsonV1Opts       = jsonv1.DefaultOptionsV1()
	jsonIndentV1Opts = jsonv2.JoinOptions(jsonV1Opts, jsontext.WithIndent("  "))
	jsonBufPool      = sync.Pool{
		New: func() any {
			return &pooledJSONEncoder{}
		},
	}
)

type pooledJSONEncoder struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

func (p *pooledJSONEncoder) encode(v any, opts jsonv2.Options) ([]byte, error) {
	p.buf.Reset()
	if p.enc == nil {
		p.enc = jsontext.NewEncoder(&p.buf, opts)
	} else {
		p.enc.Reset(&p.buf, opts)
	}
	if err := jsonv2.MarshalEncode(p.enc, v, opts); err != nil {
		return nil, err
	}
	return p.buf.Bytes(), nil
}

func writeOutput(w io.Writer, v any, human func()) {
	// The daemon answers an empty list with null, which would break a script that iterates the output.
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.IsNil() {
		v = []any{}
	}
	switch OutputFormat() {
	case FormatJSON:
		pe := jsonBufPool.Get().(*pooledJSONEncoder)
		b, err := pe.encode(v, jsonIndentV1Opts)
		if err != nil {
			if pe.buf.Cap() <= 1<<20 {
				jsonBufPool.Put(pe)
			}
			noteWritten(err)
			return
		}
		_, err = w.Write(b)
		noteWritten(err)
		if pe.buf.Cap() <= 1<<20 {
			jsonBufPool.Put(pe)
		}
		return
	case FormatYAML:
		b, err := ToYAML(v)
		if err == nil {
			_, err = w.Write(b)
		}
		noteWritten(err)
		return
	}
	if FlagQuiet {
		ids := quietIDs(v)
		if rv := reflect.ValueOf(v); len(ids) > 0 || (rv.Kind() == reflect.Slice && rv.Len() == 0) {
			for _, id := range ids {
				_, err := fmt.Fprintln(w, id)
				noteWritten(err)
			}
			return
		}
	}
	if f, ok := w.(*os.File); ok {
		forPeople(f, human)
		return
	}
	human()
}

// ToYAML renders through JSON first so YAML keys match the protocol's json tags.
func ToYAML(v any) ([]byte, error) {
	pe := jsonBufPool.Get().(*pooledJSONEncoder)
	raw, err := pe.encode(v, jsonV1Opts)
	if err != nil {
		if pe.buf.Cap() <= 1<<20 {
			jsonBufPool.Put(pe)
		}
		return nil, err
	}
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	generic, err := decodeYAMLValue(dec)
	if pe.buf.Cap() <= 1<<20 {
		jsonBufPool.Put(pe)
	}
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(generic)
}

// decodeYAMLValue reads one JSON value from dec into plain Go values, preserving whole numbers as integers so YAML does not format large counts in scientific notation.
func decodeYAMLValue(dec *jsontext.Decoder) (any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case '{':
		m := make(map[string]any)
		for dec.PeekKind() != '}' {
			kTok, err := dec.ReadToken()
			if err != nil {
				return nil, err
			}
			key := kTok.String()
			val, err := decodeYAMLValue(dec)
			if err != nil {
				return nil, err
			}
			m[key] = val
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return m, nil
	case '[':
		s := make([]any, 0)
		for dec.PeekKind() != ']' {
			val, err := decodeYAMLValue(dec)
			if err != nil {
				return nil, err
			}
			s = append(s, val)
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return s, nil
	case '"':
		return tok.String(), nil
	case 't', 'f':
		return tok.Bool(), nil
	case 'n':
		return nil, nil
	case '0':
		if n, err := tok.Int(); err == nil {
			return n, nil
		}
		if n, err := tok.Uint(); err == nil {
			return n, nil
		}
		if f, err := tok.Float(); err == nil {
			return f, nil
		}
		return tok.String(), nil
	default:
		return nil, fmt.Errorf("unexpected JSON token kind %q", tok.Kind())
	}
}

// quietKeys are the fields that identify a result, the most specific first: a script's ID names it, its workspace only says where it runs.
var quietKeys = []string{"id", "scriptId", "sessionId", "requestId", "permissionId", "terminalId", "pluginId", "mirrorId", "runId", "winnerWorkspaceId", "workspaceId", "projectId"}

// quietListKeys identify an entry of a list that has none of quietKeys. A single result with such a field is often text the user asked for, such as a file.
var quietListKeys = []string{"groupId", "hash", "seq", "token", "identifier", "number", "path", "name"}

var (
	quietKeyRank     = makeKeyRankMap(quietKeys)
	quietListKeyRank = makeKeyRankMap(quietListKeys)
	quietNestedRank  = map[string]int{"session": 0, "workspace": 1, "project": 2}
	quietActionRank  = map[string]int{"deleted": 0, "removed": 1}
)

func makeKeyRankMap(keys []string) map[string]int {
	m := make(map[string]int, len(keys))
	for i, k := range keys {
		m[k] = i
	}
	return m
}

func gjsonScalarID(v gjson.Result, stringOnly bool) (string, bool) {
	switch v.Type {
	case gjson.String:
		if v.Str != "" {
			return v.Str, true
		}
	case gjson.Number:
		if !stringOnly {
			return v.Raw, true
		}
	}
	return "", false
}

func pickQuietFromGJSONObject(obj gjson.Result, isListElem bool) string {
	bestPrimaryRank := len(quietKeys)
	var bestPrimary string
	bestNestedRank := len(quietNestedRank)
	var bestNested string
	bestListRank := len(quietListKeys)
	var bestList string
	bestActionRank := len(quietActionRank)
	var bestAction string
	hasLines := false

	obj.ForEach(func(k, v gjson.Result) bool {
		key := k.Str
		if !isListElem && key == "lines" {
			hasLines = true
			return false
		}
		if rank, ok := quietKeyRank[key]; ok && rank < bestPrimaryRank {
			if id, valid := gjsonScalarID(v, false); valid {
				bestPrimaryRank = rank
				bestPrimary = id
				if rank == 0 && isListElem && strings.TrimSpace(id) != "" {
					return false
				}
			}
			return true
		}
		if rank, ok := quietNestedRank[key]; ok && rank < bestNestedRank && v.IsObject() {
			if id, valid := gjsonScalarID(v.Get("id"), false); valid {
				bestNestedRank = rank
				bestNested = id
			}
			return true
		}
		if isListElem {
			if rank, ok := quietListKeyRank[key]; ok && rank < bestListRank {
				if id, valid := gjsonScalarID(v, false); valid {
					bestListRank = rank
					bestList = id
				}
			}
			return true
		}
		if rank, ok := quietActionRank[key]; ok && rank < bestActionRank {
			if id, valid := gjsonScalarID(v, true); valid {
				bestActionRank = rank
				bestAction = id
			}
		}
		return true
	})

	if hasLines {
		return ""
	}
	primary := bestPrimary
	if primary == "" {
		primary = bestNested
	}
	if isListElem {
		if id := FirstNonEmpty(primary, bestList); id != "" {
			return strings.Clone(id)
		}
		return ""
	}
	if primary != "" {
		return strings.Clone(primary)
	}
	if bestAction != "" {
		return strings.Clone(bestAction)
	}
	return ""
}

type stdJSONMarshaler interface {
	MarshalJSON() ([]byte, error)
}

var (
	stdJSONMarshalerType  = reflect.TypeFor[stdJSONMarshaler]()
	jsonv2MarshalerType   = reflect.TypeFor[jsonv2.Marshaler]()
	jsonv2MarshalerToType = reflect.TypeFor[jsonv2.MarshalerTo]()
	quietStructPlanCache  sync.Map // reflect.Type -> *quietStructPlan
)

type quietScalarKind uint8

const (
	quietScalarInvalid quietScalarKind = iota
	quietScalarString
	quietScalarInt
	quietScalarUint
)

type quietFieldRef struct {
	rank       int
	index      int
	path       []int // non-nil when accessed via an anonymous embedded struct
	nestedIdx  int   // >= 0 when reading nested struct's "id" field
	nestedPtr  bool
	isPtr      bool
	omitEmpty  bool
	stringOnly bool
	kind       quietScalarKind
}

type quietStructPlan struct {
	fallback bool
	hasLines bool
	primary  []quietFieldRef // quietKeys + quietNestedRank in priority order
	list     []quietFieldRef // quietListKeys in priority order
	action   []quietFieldRef // quietActionRank in priority order
}

func hasCustomJSONMarshaler(t reflect.Type) bool {
	if t.Implements(stdJSONMarshalerType) || t.Implements(jsonv2MarshalerType) || t.Implements(jsonv2MarshalerToType) {
		return true
	}
	if t.Kind() != reflect.Pointer {
		pt := reflect.PointerTo(t)
		if pt.Implements(stdJSONMarshalerType) || pt.Implements(jsonv2MarshalerType) || pt.Implements(jsonv2MarshalerToType) {
			return true
		}
	}
	return false
}

func classifyQuietScalar(t reflect.Type) (quietScalarKind, bool) {
	isPtr := false
	if t.Kind() == reflect.Pointer {
		isPtr = true
		t = t.Elem()
	}
	if hasCustomJSONMarshaler(t) {
		return quietScalarInvalid, false
	}
	switch t.Kind() {
	case reflect.String:
		return quietScalarString, isPtr
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return quietScalarInt, isPtr
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return quietScalarUint, isPtr
	default:
		return quietScalarInvalid, false
	}
}

func parseQuietJSONTag(f reflect.StructField) (name string, omitEmpty bool, skip bool, unsupported bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false, true, false
	}
	name = f.Name
	if tag == "" {
		return name, false, false, false
	}
	parts := strings.Split(tag, ",")
	if parts[0] != "" {
		name = parts[0]
	}
	for _, opt := range parts[1:] {
		switch opt {
		case "omitempty", "omitzero":
			omitEmpty = true
		case "string", "inline", "unknown":
			unsupported = true
		}
	}
	return name, omitEmpty, false, unsupported
}

func findNestedIDField(t reflect.Type) (quietFieldRef, bool, bool) {
	nestedPtr := false
	if t.Kind() == reflect.Pointer {
		nestedPtr = true
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || hasCustomJSONMarshaler(t) {
		return quietFieldRef{}, false, false
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Anonymous {
			return quietFieldRef{}, false, false
		}
		name, omitEmpty, skip, unsupported := parseQuietJSONTag(f)
		if skip {
			continue
		}
		if unsupported {
			return quietFieldRef{}, false, false
		}
		if name != "id" {
			continue
		}
		kind, isPtr := classifyQuietScalar(f.Type)
		if kind == quietScalarInvalid {
			return quietFieldRef{}, false, false
		}
		return quietFieldRef{
			nestedIdx: i,
			nestedPtr: nestedPtr,
			isPtr:     isPtr,
			omitEmpty: omitEmpty,
			kind:      kind,
		}, true, true
	}
	// Struct has no "id" field (cleanly absent, no fallback needed).
	return quietFieldRef{}, false, true
}

func getQuietStructPlan(t reflect.Type) *quietStructPlan {
	if cached, ok := quietStructPlanCache.Load(t); ok {
		return cached.(*quietStructPlan)
	}
	plan := buildQuietStructPlan(t)
	actual, _ := quietStructPlanCache.LoadOrStore(t, plan)
	return actual.(*quietStructPlan)
}

func buildQuietStructPlan(t reflect.Type) *quietStructPlan {
	plan := &quietStructPlan{}
	if t.Kind() != reflect.Struct || hasCustomJSONMarshaler(t) {
		plan.fallback = true
		return plan
	}
	var primary, nested, list, action []quietFieldRef
	seenNames := make(map[string]struct{})
	var walk func(st reflect.Type, prefix []int) bool
	walk = func(st reflect.Type, prefix []int) bool {
		for i := 0; i < st.NumField(); i++ {
			f := st.Field(i)
			if !f.IsExported() {
				continue
			}
			if f.Anonymous {
				ft := f.Type
				if ft.Kind() != reflect.Struct || hasCustomJSONMarshaler(ft) || f.Tag.Get("json") != "" {
					return false
				}
				nextPrefix := append(slices.Clone(prefix), i)
				if !walk(ft, nextPrefix) {
					return false
				}
				continue
			}
			name, omitEmpty, skip, unsupported := parseQuietJSONTag(f)
			if skip {
				continue
			}
			if unsupported {
				return false
			}
			if _, dup := seenNames[name]; dup {
				// Shadowed/conflicting field names across embeddings: let JSON fallback resolve exact precedence.
				return false
			}
			seenNames[name] = struct{}{}
			var path []int
			if len(prefix) > 0 {
				path = append(slices.Clone(prefix), i)
			}
			if name == "lines" {
				plan.hasLines = true
				continue
			}
			if rank, ok := quietKeyRank[name]; ok {
				kind, isPtr := classifyQuietScalar(f.Type)
				if kind == quietScalarInvalid {
					return false
				}
				primary = append(primary, quietFieldRef{
					rank:      rank,
					index:     i,
					path:      path,
					nestedIdx: -1,
					isPtr:     isPtr,
					omitEmpty: omitEmpty,
					kind:      kind,
				})
				continue
			}
			if rank, ok := quietNestedRank[name]; ok {
				ref, found, supported := findNestedIDField(f.Type)
				if !supported {
					return false
				}
				if found {
					ref.rank = len(quietKeys) + rank
					ref.index = i
					ref.path = path
					nested = append(nested, ref)
				}
				continue
			}
			if rank, ok := quietListKeyRank[name]; ok {
				kind, isPtr := classifyQuietScalar(f.Type)
				if kind == quietScalarInvalid {
					return false
				}
				list = append(list, quietFieldRef{
					rank:      rank,
					index:     i,
					path:      path,
					nestedIdx: -1,
					isPtr:     isPtr,
					omitEmpty: omitEmpty,
					kind:      kind,
				})
				continue
			}
			if rank, ok := quietActionRank[name]; ok {
				kind, isPtr := classifyQuietScalar(f.Type)
				if kind == quietScalarInvalid {
					return false
				}
				if kind == quietScalarString {
					action = append(action, quietFieldRef{
						rank:       rank,
						index:      i,
						path:       path,
						nestedIdx:  -1,
						isPtr:      isPtr,
						omitEmpty:  omitEmpty,
						stringOnly: true,
						kind:       kind,
					})
				}
			}
		}
		return true
	}
	if !walk(t, nil) {
		plan.fallback = true
		return plan
	}
	slices.SortFunc(primary, func(a, b quietFieldRef) int { return cmp.Compare(a.rank, b.rank) })
	slices.SortFunc(nested, func(a, b quietFieldRef) int { return cmp.Compare(a.rank, b.rank) })
	slices.SortFunc(list, func(a, b quietFieldRef) int { return cmp.Compare(a.rank, b.rank) })
	slices.SortFunc(action, func(a, b quietFieldRef) int { return cmp.Compare(a.rank, b.rank) })
	plan.primary = append(primary, nested...)
	plan.list = list
	plan.action = action
	return plan
}

func readQuietField(sv reflect.Value, ref quietFieldRef) (string, bool) {
	var fv reflect.Value
	switch len(ref.path) {
	case 0:
		fv = sv.Field(ref.index)
	case 2:
		fv = sv.Field(ref.path[0]).Field(ref.path[1])
	default:
		fv = sv.FieldByIndex(ref.path)
	}
	if ref.nestedIdx >= 0 {
		if ref.nestedPtr {
			if fv.IsNil() {
				return "", false
			}
			fv = fv.Elem()
		}
		fv = fv.Field(ref.nestedIdx)
	}
	if ref.isPtr {
		if fv.IsNil() {
			return "", false
		}
		fv = fv.Elem()
	}
	switch ref.kind {
	case quietScalarString:
		s := fv.String()
		if s == "" {
			return "", false
		}
		return s, true
	case quietScalarInt:
		n := fv.Int()
		if ref.omitEmpty && n == 0 {
			return "", false
		}
		return strconv.FormatInt(n, 10), true
	case quietScalarUint:
		n := fv.Uint()
		if ref.omitEmpty && n == 0 {
			return "", false
		}
		return strconv.FormatUint(n, 10), true
	default:
		return "", false
	}
}

func hasNonSpace(s string) bool {
	if s == "" {
		return false
	}
	if (s[0] > ' ' && s[0] < 0x7f) || (s[len(s)-1] > ' ' && s[len(s)-1] < 0x7f) {
		return true
	}
	return strings.TrimSpace(s) != ""
}

func (p *quietStructPlan) extract(sv reflect.Value, isListElem bool) string {
	var primary string
	for _, ref := range p.primary {
		if id, ok := readQuietField(sv, ref); ok {
			primary = id
			break
		}
	}
	if isListElem {
		if hasNonSpace(primary) {
			return primary
		}
		for _, ref := range p.list {
			if id, ok := readQuietField(sv, ref); ok {
				if hasNonSpace(id) {
					return id
				}
			}
		}
		return ""
	}
	if primary != "" {
		return primary
	}
	for _, ref := range p.action {
		if id, ok := readQuietField(sv, ref); ok {
			return id
		}
	}
	return ""
}

func quietIDsFast(v any) ([]string, bool) {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, true
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct:
		plan := getQuietStructPlan(rv.Type())
		if plan.fallback || plan.hasLines {
			return nil, false
		}
		if id := plan.extract(rv, false); id != "" {
			return []string{id}, true
		}
		return nil, true
	case reflect.Slice, reflect.Array:
		n := rv.Len()
		if n == 0 {
			return nil, true
		}
		elemType := rv.Type().Elem()
		elemPtr := false
		if elemType.Kind() == reflect.Pointer {
			elemPtr = true
			elemType = elemType.Elem()
		}
		if elemType.Kind() != reflect.Struct {
			return nil, false
		}
		plan := getQuietStructPlan(elemType)
		if plan.fallback {
			return nil, false
		}
		if len(plan.primary) == 0 && len(plan.list) == 0 {
			return nil, true
		}
		out := make([]string, 0, n)
		for i := 0; i < n; i++ {
			el := rv.Index(i)
			if elemPtr {
				if el.IsNil() {
					continue
				}
				el = el.Elem()
			}
			if id := plan.extract(el, true); id != "" {
				out = append(out, id)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

// quietIDs extracts the identifier of each result for --quiet output.
func quietIDs(v any) []string {
	if v == nil {
		return nil
	}
	if ss, ok := v.([]string); ok {
		return slices.Clone(ss)
	}
	if ids, ok := quietIDsFast(v); ok {
		return ids
	}
	pe := jsonBufPool.Get().(*pooledJSONEncoder)
	raw, err := pe.encode(v, jsonV1Opts)
	if err != nil {
		if pe.buf.Cap() <= 1<<20 {
			jsonBufPool.Put(pe)
		}
		return nil
	}
	defer func() {
		if pe.buf.Cap() <= 1<<20 {
			jsonBufPool.Put(pe)
		}
	}()
	root := gjson.ParseBytes(raw)
	switch {
	case root.IsArray():
		var out []string
		root.ForEach(func(_, el gjson.Result) bool {
			switch {
			case el.Type == gjson.String:
				out = append(out, strings.Clone(el.Str))
			case el.IsObject():
				if id := pickQuietFromGJSONObject(el, true); id != "" {
					out = append(out, id)
				}
			}
			return true
		})
		return out
	case root.IsObject():
		if id := pickQuietFromGJSONObject(root, false); id != "" {
			return []string{id}
		}
	}
	return nil
}

// PrintTable writes aligned columns, honoring --no-headers.
func PrintTable(headers []string, rows [][]string) {
	writeTable(Stdout, headers, rows)
}

// PrintList prints the table of a list, or none, a sentence such as "No boards.", when it has no rows.
func PrintList(headers []string, rows [][]string, none string) {
	if len(rows) == 0 {
		fmt.Fprintln(Stdout, none)
		return
	}
	PrintTable(headers, rows)
}

var (
	tableBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 4096)
			return &b
		},
	}
	tableWidthPool = sync.Pool{
		New: func() any {
			s := make([]int, 0, 512)
			return &s
		},
	}
)

const tableSpaces = "                                                                "

func appendSpaces(dst []byte, n int) []byte {
	for n > len(tableSpaces) {
		dst = append(dst, tableSpaces...)
		n -= len(tableSpaces)
	}
	if n > 0 {
		dst = append(dst, tableSpaces[:n]...)
	}
	return dst
}

// terminalColumns measures text as a terminal shows it, where a Chinese, Japanese or Korean character takes two columns. Characters of ambiguous width count as one whatever the locale says.
var terminalColumns = &runewidth.Condition{StrictEmojiNeutral: true}

// isFastWide reports true for contiguous 3-byte BMP CJK/Kana/Hangul/Fullwidth ranges that are unconditionally double-width (width 2, non-combining) under terminalColumns.
func isFastWide(r rune) bool {
	return (r >= 0x3400 && r <= 0x9FFF) ||
		(r >= 0x3041 && r <= 0x3096) ||
		(r >= 0x30A1 && r <= 0x30FA) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xFF01 && r <= 0xFF60)
}

// Columns returns the terminal columns that s takes.
func Columns(s string) int {
	w := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x7f {
			w++
			i++
			continue
		}
		if c >= 0xE3 && c <= 0xEF && i+2 < len(s) && s[i+1]&0xc0 == 0x80 && s[i+2]&0xc0 == 0x80 {
			r := rune(c&0x0f)<<12 | rune(s[i+1]&0x3f)<<6 | rune(s[i+2]&0x3f)
			if isFastWide(r) {
				w += 2
				i += 3
				continue
			}
		}
		return terminalColumns.StringWidth(s)
	}
	return w
}

// cellColumns returns the terminal columns s takes, whether s is pure ASCII, and false if s contains control bytes that require tabwriter's special handling (\t, \n, \v, \f, \xff).
func cellColumns(s string) (width int, isASCII bool, ok bool) {
	width, isASCII, ok, _ = cellScan(s, false)
	return width, isASCII, ok
}

// cellScan scans s once for column width, ASCII-ness, tabwriter control bytes, and (when checkDrives is true) terminal-driving control characters.
func cellScan(s string, checkDrives bool) (width int, isASCII bool, ok bool, dirty bool) {
	ascii := true
	needRunewidth := false
	w := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x7f {
			w++
			i++
			continue
		}
		if c >= 0xE3 && c <= 0xEF && i+2 < len(s) && s[i+1]&0xc0 == 0x80 && s[i+2]&0xc0 == 0x80 {
			r := rune(c&0x0f)<<12 | rune(s[i+1]&0x3f)<<6 | rune(s[i+2]&0x3f)
			if isFastWide(r) {
				ascii = false
				w += 2
				i += 3
				continue
			}
		}
		if c < 0x20 {
			if checkDrives && c != '\n' && c != '\t' {
				return 0, false, false, true
			}
			if c == '\t' || c == '\n' || c == '\v' || c == '\f' {
				return 0, false, false, false
			}
			needRunewidth = true
			i++
			continue
		}
		if c == 0x7f {
			if checkDrives {
				return 0, false, false, true
			}
			needRunewidth = true
			i++
			continue
		}
		if c == 0xff {
			return 0, false, false, false
		}
		ascii = false
		needRunewidth = true
		if checkDrives && c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			return 0, false, false, true
		}
		i++
	}
	if ascii {
		return len(s), true, true, false
	}
	if !needRunewidth {
		return w, false, true, false
	}
	return terminalColumns.StringWidth(s), false, true, false
}

func scanLastCell(s string, checkDrives bool) (ok bool, dirty bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != 0x7f && c != 0xc2 && c != 0xff {
			continue
		}
		if c < 0x20 {
			if checkDrives && c != '\n' && c != '\t' {
				return false, true
			}
			if c == '\t' || c == '\n' || c == '\v' || c == '\f' {
				return false, false
			}
			continue
		}
		if c == 0x7f {
			if checkDrives {
				return false, true
			}
			continue
		}
		if c == 0xff {
			return false, false
		}
		if checkDrives && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			return false, true
		}
	}
	return true, false
}

func writeTable(w io.Writer, headers []string, rows [][]string) {
	ok, dirty := writeTableFast(w, headers, rows, true)
	if ok {
		return
	}
	if dirty {
		rows = plainRows(rows)
		if ok, _ = writeTableFast(w, headers, rows, false); ok {
			return
		}
	} else {
		rows = plainRows(rows)
	}
	writeTableTabwriter(w, headers, rows)
}

// plainRows is rows with PlainText in every cell. It copies only what changes.
func plainRows(rows [][]string) [][]string {
	copied := false
	for i, r := range rows {
		own := false
		for j, c := range r {
			plain := PlainText(c)
			if plain == c {
				continue
			}
			if !copied {
				rows, copied = slices.Clone(rows), true
			}
			if !own {
				rows[i], own = slices.Clone(r), true
			}
			rows[i][j] = plain
		}
	}
	return rows
}

func writeTableFast(w io.Writer, headers []string, rows [][]string, checkRowDrives bool) (bool, bool) {
	cols := 0
	if !FlagNoHeaders {
		cols = len(headers)
	} else if len(rows) > 0 {
		cols = len(rows[0])
	}
	if cols == 0 {
		if !FlagNoHeaders {
			_, _ = io.WriteString(w, "\n")
		}
		for range rows {
			_, _ = io.WriteString(w, "\n")
		}
		return true, false
	}
	var widthsBuf [16]int
	var widths []int
	if cols <= len(widthsBuf) {
		widths = widthsBuf[:cols]
	} else {
		widths = make([]int, cols)
	}
	lastCol := cols - 1
	rowCount := len(rows)
	if !FlagNoHeaders {
		rowCount++
	}
	totalBytes := 0
	// nonASCIIWidth caches width+1 for non-ASCII cells in padded columns (0..lastCol-1) so pass 2 avoids recomputing runewidth.StringWidth.
	var nonASCIIStack [256]int
	var nonASCIIWidth []int
	var pooledWidths *[]int
	defer func() {
		if pooledWidths != nil && cap(*pooledWidths) <= 65536 {
			*pooledWidths = (*pooledWidths)[:0]
			tableWidthPool.Put(pooledWidths)
		}
	}()
	ensureNonASCII := func() {
		if nonASCIIWidth != nil {
			return
		}
		need := rowCount * lastCol
		if need <= len(nonASCIIStack) {
			nonASCIIWidth = nonASCIIStack[:need]
			return
		}
		pooledWidths = tableWidthPool.Get().(*[]int)
		s := *pooledWidths
		if cap(s) < need {
			s = make([]int, need)
		} else {
			s = s[:need]
			clear(s)
		}
		*pooledWidths = s
		nonASCIIWidth = s
	}
	scanRow := func(rowIdx int, cells []string, checkDrives bool) (bool, bool) {
		for j, c := range cells {
			if j == lastCol {
				ok, dirty := scanLastCell(c, checkDrives)
				if !ok {
					return false, dirty
				}
				totalBytes += len(c)
				continue
			}
			cw, ascii, ok, dirty := cellScan(c, checkDrives)
			if !ok {
				return false, dirty
			}
			if !ascii {
				ensureNonASCII()
				nonASCIIWidth[rowIdx*lastCol+j] = cw + 1
			}
			if cw > widths[j] {
				widths[j] = cw
			}
			totalBytes += len(c)
		}
		totalBytes += cols*2 + 1
		return true, false
	}
	rowIdx := 0
	if !FlagNoHeaders {
		if ok, dirty := scanRow(rowIdx, headers, false); !ok {
			return false, dirty
		}
		rowIdx++
	}
	for _, r := range rows {
		if len(r) != cols {
			return false, false
		}
		if ok, dirty := scanRow(rowIdx, r, checkRowDrives); !ok {
			return false, dirty
		}
		rowIdx++
	}
	// Account for padding bytes across rows.
	padEst := 0
	for j := 0; j < lastCol; j++ {
		padEst += widths[j] + 2
	}
	est := max(totalBytes, rowCount*(padEst+16))

	bp := tableBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	if cap(buf) < est {
		buf = make([]byte, 0, est)
	}
	if nonASCIIWidth == nil {
		appendRowASCII := func(cells []string) {
			for j, c := range cells {
				buf = append(buf, c...)
				if j < lastCol {
					buf = appendSpaces(buf, widths[j]-len(c)+2)
				}
			}
			buf = append(buf, '\n')
		}
		if !FlagNoHeaders {
			appendRowASCII(headers)
		}
		for _, r := range rows {
			appendRowASCII(r)
		}
	} else {
		appendRow := func(idx int, cells []string) {
			base := idx * lastCol
			for j, c := range cells {
				buf = append(buf, c...)
				if j < lastCol {
					cw := len(c)
					if w := nonASCIIWidth[base+j]; w > 0 {
						cw = w - 1
					}
					buf = appendSpaces(buf, widths[j]-cw+2)
				}
			}
			buf = append(buf, '\n')
		}
		outIdx := 0
		if !FlagNoHeaders {
			appendRow(outIdx, headers)
			outIdx++
		}
		for _, r := range rows {
			appendRow(outIdx, r)
			outIdx++
		}
	}
	_, _ = w.Write(buf)
	if cap(buf) <= 1<<20 {
		*bp = buf[:0]
		tableBufPool.Put(bp)
	}
	return true, false
}

func writeTableTabwriter(w io.Writer, headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var line []byte
	writeRow := func(cells []string) {
		line = line[:0]
		for i, c := range cells {
			if i > 0 {
				line = append(line, '\t')
			}
			line = append(line, c...)
		}
		line = append(line, '\n')
		_, _ = tw.Write(line)
	}
	if !FlagNoHeaders {
		writeRow(headers)
	}
	for _, r := range rows {
		writeRow(r)
	}
	_ = tw.Flush()
}

func OrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
