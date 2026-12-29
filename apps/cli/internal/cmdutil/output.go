//go:build !js

package cmdutil

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"unicode/utf8"
	"unsafe"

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
			fmt.Println(id)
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

// outputErr is why the last result could not be written as data.
var outputErr error

// OutputError returns why a result could not be written as data, once.
func OutputError() error {
	err := outputErr
	outputErr = nil
	return err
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
			outputErr = fmt.Errorf("write the result: %w", err)
			return
		}
		_, _ = w.Write(b)
		if pe.buf.Cap() <= 1<<20 {
			jsonBufPool.Put(pe)
		}
		return
	case FormatYAML:
		b, err := ToYAML(v)
		if err != nil {
			outputErr = fmt.Errorf("write the result: %w", err)
			return
		}
		_, _ = w.Write(b)
		return
	}
	if FlagQuiet {
		ids := quietIDs(v)
		if rv := reflect.ValueOf(v); len(ids) > 0 || (rv.Kind() == reflect.Slice && rv.Len() == 0) {
			for _, id := range ids {
				fmt.Fprintln(w, id)
			}
			return
		}
	}
	if f, ok := w.(*os.File); ok {
		forTerminal(f, human)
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
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	err = dec.Decode(&generic)
	if pe.buf.Cap() <= 1<<20 {
		jsonBufPool.Put(pe)
	}
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(yamlNumbers(generic))
}

// yamlNumbers replaces the numbers of a decoded JSON value by Go ones, whole numbers as integers: as a float64, 1234567 would print as 1.234567e+06 and a large one change.
func yamlNumbers(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = yamlNumbers(e)
		}
	case []any:
		for i, e := range v {
			v[i] = yamlNumbers(e)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
			return n
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
		return v.String()
	}
	return v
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

// quietIDs extracts the identifier of each result for --quiet output.
func quietIDs(v any) []string {
	if v == nil {
		return nil
	}
	if ss, ok := v.([]string); ok {
		return slices.Clone(ss)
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
	writeTable(os.Stdout, headers, rows)
}

var tableBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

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

// Columns returns the terminal columns that s takes.
func Columns(s string) int { return terminalColumns.StringWidth(s) }

// cellColumns returns the terminal columns s takes, whether s is pure ASCII, and false if s contains control bytes that require tabwriter's special handling (\t, \n, \v, \f, \xff).
func cellColumns(s string) (width int, isASCII bool, ok bool) {
	n := len(s)
	i := 0
	// SWAR 8-byte printable ASCII fast path: all bytes in [0x20..0x7f] pass in 3 instructions.
	for ; i+8 <= n; i += 8 {
		w := binary.LittleEndian.Uint64(unsafe.Slice(unsafe.StringData(s[i:]), 8))
		if (w|(w-0x2020202020202020))&0x8080808080808080 != 0 {
			goto slow
		}
	}
	for ; i < n; i++ {
		c := s[i]
		if c < 0x20 || c >= utf8.RuneSelf {
			goto slow
		}
	}
	return n, true, true

slow:
	ascii := true
	for ; i < n; i++ {
		c := s[i]
		if c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == 0xff {
			return 0, false, false
		}
		if c >= utf8.RuneSelf {
			ascii = false
		}
	}
	if ascii {
		return n, true, true
	}
	return terminalColumns.StringWidth(s), false, true
}

func writeTable(w io.Writer, headers []string, rows [][]string) {
	rows = plainRows(rows)
	if writeTableFast(w, headers, rows) {
		return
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

func writeTableFast(w io.Writer, headers []string, rows [][]string) bool {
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
		return true
	}
	var widthsBuf [16]int
	var widths []int
	if cols <= len(widthsBuf) {
		widths = widthsBuf[:cols]
	} else {
		widths = make([]int, cols)
	}
	totalBytes := 0
	allASCII := true
	if !FlagNoHeaders {
		for j, c := range headers {
			cw, ascii, ok := cellColumns(c)
			if !ok {
				return false
			}
			if !ascii {
				allASCII = false
			}
			if j < cols-1 && cw > widths[j] {
				widths[j] = cw
			}
			totalBytes += len(c)
		}
		totalBytes += cols*2 + 1
	}
	for _, r := range rows {
		if len(r) != cols {
			return false
		}
		for j, c := range r {
			cw, ascii, ok := cellColumns(c)
			if !ok {
				return false
			}
			if !ascii {
				allASCII = false
			}
			if j < cols-1 && cw > widths[j] {
				widths[j] = cw
			}
			totalBytes += len(c)
		}
		totalBytes += cols*2 + 1
	}
	// Account for padding bytes across rows.
	rowCount := len(rows)
	if !FlagNoHeaders {
		rowCount++
	}
	padEst := 0
	for j := 0; j < cols-1; j++ {
		padEst += widths[j] + 2
	}
	est := max(totalBytes, rowCount*(padEst+16))

	bp := tableBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	if cap(buf) < est {
		buf = make([]byte, 0, est)
	}
	lastCol := cols - 1
	if allASCII {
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
		appendRow := func(cells []string) {
			for j, c := range cells {
				buf = append(buf, c...)
				if j < lastCol {
					cw := len(c)
					for k := 0; k < len(c); k++ {
						if c[k] >= utf8.RuneSelf {
							cw = terminalColumns.StringWidth(c)
							break
						}
					}
					buf = appendSpaces(buf, widths[j]-cw+2)
				}
			}
			buf = append(buf, '\n')
		}
		if !FlagNoHeaders {
			appendRow(headers)
		}
		for _, r := range rows {
			appendRow(r)
		}
	}
	_, _ = w.Write(buf)
	if cap(buf) <= 1<<20 {
		*bp = buf[:0]
		tableBufPool.Put(bp)
	}
	return true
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
