//go:build !js

package server

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/joho/godotenv"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"mvdan.cc/sh/v3/syntax"
)

const maxDotEnvSymlinks = 16

// writeDotEnvFile makes the .env file at path hold exactly the variables of env, changing only the lines of those that differ. A new file is private to the owner; one that is there keeps its mode, and a link to it stays a link.
func writeDotEnvFile(path string, env map[string]string) error {
	return writeDotEnvFileDepth(path, env, 0)
}

func writeDotEnvFileDepth(path string, env map[string]string, depth int) error {
	if depth > maxDotEnvSymlinks {
		return errors.New(".env has too many symbolic links")
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if target, linkErr := os.Readlink(path); linkErr == nil && errors.Is(err, os.ErrNotExist) {
		// The file the link names does not exist yet.
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		return writeDotEnvFileDepth(target, env, depth+1)
	}
	if store.OwnFile(path) {
		return errors.New(".env points to a file that belongs to Kaji")
	}
	// Writing the file would create the folder, which is not what was asked for.
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return err
	}
	src, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	edited, err := editDotEnv(src, env)
	if err != nil || bytes.Equal(edited, src) {
		return err
	}
	return config.WriteFileAtomic(path, edited, mode)
}

// editDotEnv returns the .env file src with exactly the variables of env. A variable whose value src already gives keeps its lines, so a reference such as ${HOST} stays one.
func editDotEnv(src []byte, env map[string]string) ([]byte, error) {
	have, err := godotenv.UnmarshalBytes(src)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(have)) {
		if _, keep := env[name]; !keep {
			if src, err = unsetDotEnvVar(src, name); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if value, ok := have[name]; !ok || value != env[name] {
			if src, err = setDotEnvVar(src, name, env[name]); err != nil {
				return nil, err
			}
		}
	}
	return src, nil
}

// setDotEnvVar gives name a value where src assigns it last, which is the assignment that counts, or else in a new line at the end.
func setDotEnvVar(src []byte, name, value string) ([]byte, error) {
	before, err := godotenv.UnmarshalBytes(src)
	if err != nil {
		return nil, err
	}
	newline := "\n"
	if bytes.Contains(src, []byte("\r\n")) {
		newline = "\r\n"
	}
	head, tail := slices.Clone(src), []byte(newline)
	if len(src) > 0 && !bytes.HasSuffix(src, []byte("\n")) {
		head = append(head, newline...)
	}
	head = append(head, name+"="...)
	for _, v := range scanDotEnv(src) {
		if v.name == name {
			head, tail = src[:v.value], src[v.end:]
		}
	}
	before[name] = value
	for _, form := range dotEnvForms(value) {
		edited := slices.Concat(head, []byte(form), tail)
		if after, err := godotenv.UnmarshalBytes(edited); err == nil && after[name] == value && sameNames(after, before) {
			return edited, nil
		}
	}
	return nil, fmt.Errorf("the value of %s cannot be written so that it reads back the same", name)
}

// unsetDotEnvVar removes every assignment of name, with its whole lines unless they hold another one.
func unsetDotEnvVar(src []byte, name string) ([]byte, error) {
	want, err := godotenv.UnmarshalBytes(src)
	if err != nil {
		return nil, err
	}
	delete(want, name)
	edited := src
	for _, v := range slices.Backward(scanDotEnv(src)) {
		if v.name != name {
			continue
		}
		start, end := v.start, v.end
		rest := bytes.TrimLeftFunc(src[end:], dotEnvBlank)
		alone := len(rest) == 0 || strings.IndexByte("#\r\n", rest[0]) >= 0
		if line := bytes.LastIndexByte(src[:start], '\n') + 1; alone && len(bytes.TrimSpace(src[line:start])) == 0 {
			start, end = line, len(src)
			if i := bytes.IndexByte(rest, '\n'); i >= 0 {
				end = len(src) - len(rest) + i + 1
			}
		} else if !alone {
			end = len(src) - len(rest)
		}
		edited = slices.Concat(edited[:start], edited[end:])
	}
	if after, err := godotenv.UnmarshalBytes(edited); err != nil || !sameNames(after, want) {
		return nil, fmt.Errorf("%s cannot be removed without changing other variables", name)
	}
	return edited, nil
}

func sameNames(a, b map[string]string) bool {
	return maps.EqualFunc(a, b, func(string, string) bool { return true })
}

// dotEnvForms lists ways to write a value, the most portable first: bare when a shell reads it literally, as .env files are often sourced by shells, then godotenv's escaped double quotes. godotenv takes a quote after any backslash for an escaped one and drops quotes at the ends of a value, so one that ends in either needs single quotes or none.
func dotEnvForms(value string) []string {
	var forms []string
	if q, err := syntax.Quote(value, syntax.LangPOSIX); err == nil && q == value {
		forms = append(forms, value)
	}
	if line, err := godotenv.Marshal(map[string]string{"V": value}); err == nil {
		forms = append(forms, strings.TrimPrefix(line, "V="))
	}
	return append(forms, "'"+value+"'", strings.ReplaceAll(value, "$", `\$`))
}

// dotEnvVar is one assignment of a .env file, by offsets: from its name, or the export before it, over the start of its value to its end.
type dotEnvVar struct {
	name              string
	start, value, end int
}

// scanDotEnv finds the assignments in a file godotenv can read. It follows godotenv's parser, which does not report positions.
func scanDotEnv(src []byte) []dotEnvVar {
	var vars []dotEnvVar
	for pos := 0; ; {
		pos = len(src) - len(bytes.TrimLeftFunc(src[pos:], unicode.IsSpace))
		if pos == len(src) {
			return vars
		}
		if src[pos] == '#' {
			pos = dotEnvLineEnd(src, pos)
			continue
		}
		sep := bytes.IndexAny(src[pos:], "=:")
		if sep < 0 {
			return vars
		}
		v := dotEnvVar{name: string(src[pos : pos+sep]), start: pos}
		if rest, ok := strings.CutPrefix(v.name, "export"); ok && strings.IndexFunc(rest, dotEnvBlank) == 0 {
			v.name = rest
		}
		v.name = strings.TrimSpace(v.name)
		v.value = len(src) - len(bytes.TrimLeftFunc(src[pos+sep+1:], dotEnvBlank))
		v.end = dotEnvValueEnd(src, v.value)
		vars = append(vars, v)
		pos = v.end
	}
}

func dotEnvValueEnd(src []byte, start int) int {
	if start < len(src) && (src[start] == '"' || src[start] == '\'') {
		for i := start + 1; i < len(src); i++ {
			if src[i] == src[start] && src[i-1] != '\\' {
				return i + 1
			}
		}
		return len(src)
	}
	line := src[start:dotEnvLineEnd(src, start)]
	for i := len(line) - 1; i > 0; i-- {
		if r, _ := utf8.DecodeLastRune(line[:i]); line[i] == '#' && dotEnvBlank(r) {
			line = line[:i]
			break
		}
	}
	return start + len(bytes.TrimRightFunc(line, dotEnvBlank))
}

func dotEnvLineEnd(src []byte, pos int) int {
	if i := bytes.IndexAny(src[pos:], "\r\n"); i >= 0 {
		return pos + i
	}
	return len(src)
}

func dotEnvBlank(r rune) bool { return strings.ContainsRune("\t\v\f \u0085\u00a0", r) }

// parseDotEnvFile reads a workspace .env file with dotenv rules: `export` prefixes, inline `# comments`, single and double quotes, `\n` escapes and multi-line values in double quotes. A missing or malformed file contributes no variables.
func parseDotEnvFile(path string) map[string]string {
	env, _ := readDotEnvFile(path, realpath.Plain)
	return env
}

// readDotEnvFile is parseDotEnvFile for callers that must know whether the file was understood. A missing file is no error.
func readDotEnvFile(path string, place realpath.Place) (map[string]string, error) {
	file, err := place(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := file.ReadFile()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	env, err := godotenv.UnmarshalBytes(b)
	// godotenv reads a last line that has neither a separator nor a newline as a variable without a name.
	if _, nameless := env[""]; err != nil || nameless {
		// godotenv's error quotes the rest of the file, secrets included.
		return nil, errors.New(".env has a line that is not NAME=value or has an unclosed quote")
	}
	return env, nil
}
