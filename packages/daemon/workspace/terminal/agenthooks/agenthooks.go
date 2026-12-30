// Package agenthooks installs Kaji's terminal activity hooks into coding agents' own configs (Claude Code, Codex, OpenCode) and maps the hook events back to coarse activity states, as Paseo's terminal/agent-hooks. Agents running in a Kaji terminal then run `kaji hooks <agent> <event>`, which reports working, idle or needs-input to the daemon.
package agenthooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Provider is one agent whose hooks Kaji installs.
type Provider struct {
	ID     string
	Events []string
	// configDir is relative to the home directory, or to the XDG config directory with xdgConfig; configDirEnv overrides it.
	configDir    string
	configDirEnv string
	xdgConfig    bool
	configFile   string
	// windowsCommand adds commandWindows to each hook, for agents that run hooks through cmd.exe on Windows.
	windowsCommand bool
	// pluginSource, when set, is a whole file Kaji owns instead of hooks merged into a config.
	pluginSource string
	resolve      func(event string, input func() string) string
}

// Providers are the agents Kaji installs hooks for.
var Providers = []*Provider{claudeProvider, codexProvider, opencodeProvider}

// Lookup returns the provider with id.
func Lookup(id string) *Provider {
	for _, p := range Providers {
		if strings.EqualFold(p.ID, id) {
			return p
		}
	}
	return nil
}

// ResolveActivity maps an agent's hook event to a hook activity state (running, idle, needs-input), or "" when the event says nothing about activity. input reads the hook's stdin, which only some events need.
func ResolveActivity(provider, event string, input func() string) string {
	p := Lookup(provider)
	if p == nil {
		return ""
	}
	return p.resolve(event, input)
}

// Options locate the agents' configs; empty fields take the process's environment and home directory.
type Options struct {
	Env     func(string) string
	HomeDir string
}

func (o Options) getenv(key string) string {
	if o.Env != nil {
		return o.Env(key)
	}
	return os.Getenv(key)
}

func (o Options) home() string {
	if o.HomeDir != "" {
		return o.HomeDir
	}
	h, _ := os.UserHomeDir()
	return h
}

// ConfigPath returns the file the provider's hooks live in.
func (p *Provider) ConfigPath(o Options) string {
	if p.configDirEnv != "" {
		if dir := o.getenv(p.configDirEnv); dir != "" {
			return filepath.Join(dir, p.configFile)
		}
	}
	if p.xdgConfig {
		base := o.getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(o.home(), ".config")
		}
		return filepath.Join(base, p.configDir, p.configFile)
	}
	return filepath.Join(o.home(), p.configDir, p.configFile)
}

// Install writes the provider's hooks, keeping the user's own, and reports whether the file changed.
func (p *Provider) Install(o Options) (bool, error) {
	path := p.ConfigPath(o)
	if p.pluginSource != "" {
		return writeIfChanged(path, []byte(p.pluginSource))
	}
	return p.updateConfig(path, true)
}

// Uninstall removes the hooks Kaji installed, leaving the user's, and reports whether the file changed.
func (p *Provider) Uninstall(o Options) (bool, error) {
	path := p.ConfigPath(o)
	if p.pluginSource != "" {
		if err := os.Remove(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return p.updateConfig(path, false)
}

// Installed reports whether every one of the provider's hooks is in place.
func (p *Provider) Installed(o Options) bool {
	raw, err := os.ReadFile(p.ConfigPath(o))
	if err != nil {
		return false
	}
	if p.pluginSource != "" {
		return string(raw) == p.pluginSource
	}
	if !gjson.ValidBytes(raw) {
		return false
	}
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return false
	}
	hooks := root.Get("hooks")
	if !hooks.IsObject() {
		return false
	}
	for _, event := range p.Events {
		arr := hooks.Get(gjson.Escape(event))
		if !arr.IsArray() {
			return false
		}
		found := false
		arr.ForEach(func(_, group gjson.Result) bool {
			if !group.IsObject() {
				return true
			}
			group.Get("hooks").ForEach(func(_, h gjson.Result) bool {
				if p.isOwnHookResult(h) {
					found = true
					return false
				}
				return true
			})
			return !found
		})
		if !found {
			return false
		}
	}
	return true
}

// InstallAll installs every provider's hooks, collecting the errors of those that failed.
func InstallAll(o Options) error {
	var errs []error
	for _, p := range Providers {
		if _, err := p.Install(o); err != nil {
			errs = append(errs, fmt.Errorf("%s hooks: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

// UninstallAll removes every provider's Kaji hooks.
func UninstallAll(o Options) error {
	var errs []error
	for _, p := range Providers {
		if _, err := p.Uninstall(o); err != nil {
			errs = append(errs, fmt.Errorf("%s hooks: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

func isSafeToken(v string) bool {
	if len(v) == 0 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == ':' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func shellToken(v string) string {
	if isSafeToken(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func windowsToken(v string) string {
	if isSafeToken(v) {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
}

// ShellCommand is the hook command for event: inert outside Kaji terminals, and running the Kaji CLI the terminal names, else kaji on PATH.
func (p *Provider) ShellCommand(event string) string {
	return fmt.Sprintf(`if [ -n "$KAJI_TERMINAL_ID" ]; then "${KAJI_HOOK_CLI:-kaji}" hooks %s %s; fi`, shellToken(p.ID), shellToken(event))
}

// WindowsCommand is ShellCommand for cmd.exe.
func (p *Provider) WindowsCommand(event string) string {
	args := fmt.Sprintf("hooks %s %s", windowsToken(p.ID), windowsToken(event))
	return fmt.Sprintf(`if defined KAJI_TERMINAL_ID (if defined KAJI_HOOK_CLI ("%%KAJI_HOOK_CLI%%" %s) else (kaji %s)) else (exit /b 0)`, args, args)
}

var (
	kajiHookCLIBytes   = []byte("KAJI_HOOK_CLI")
	unicodeEscapeBytes = []byte(`\u`)

	hookDecodeOpts = jsonv2.JoinOptions(
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	hookMarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.EscapeForHTML(false),
	)
	// hookKeepOpts writes the values of a settings file with their strings spelled as the user has them. Without PreserveRawStrings, \u65e5 would turn into the character it stands for, and half a surrogate pair into U+FFFD.
	hookKeepOpts = jsonv2.JoinOptions(
		jsontext.PreserveRawStrings(true),
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	hookIndentOpts = jsonv2.JoinOptions(hookKeepOpts, jsontext.WithIndent("  "))

	hookDecPool = sync.Pool{
		New: func() any {
			return &pooledHookDecoder{}
		},
	}
	hookEncPool = sync.Pool{
		New: func() any {
			pe := &pooledHookEncoder{}
			pe.buf.Grow(2048)
			return pe
		},
	}
	hookGroupCache sync.Map // hookGroupKey -> json.RawMessage
	hookMarkerMap  sync.Map // providerID -> "hooks " + shellToken(id)
)

type pooledHookDecoder struct {
	br  bytes.Reader
	dec jsontext.Decoder
}

type pooledHookEncoder struct {
	buf  bytes.Buffer
	enc  jsontext.Encoder
	slab []byte
}

type hookGroupKey struct {
	providerID     string
	event          string
	windowsCommand bool
}

func (p *Provider) ownHookMarker() string {
	if v, ok := hookMarkerMap.Load(p.ID); ok {
		return v.(string)
	}
	marker := "hooks " + shellToken(p.ID)
	hookMarkerMap.Store(p.ID, marker)
	return marker
}

func (p *Provider) installHookGroupJSON(event string) json.RawMessage {
	key := hookGroupKey{providerID: p.ID, event: event, windowsCommand: p.windowsCommand}
	if v, ok := hookGroupCache.Load(key); ok {
		return v.(json.RawMessage)
	}
	entry := hookCommandEntry{
		Type:    "command",
		Command: p.ShellCommand(event),
		Timeout: 10,
	}
	if p.windowsCommand {
		entry.CommandWindows = p.WindowsCommand(event)
	}
	raw := mustMarshal(hookGroupEntry{
		Matcher: "",
		Hooks:   []hookCommandEntry{entry},
	})
	hookGroupCache.Store(key, raw)
	return raw
}

type hookCommandEntry struct {
	Type           string `json:"type"`
	Command        string `json:"command"`
	CommandWindows string `json:"commandWindows,omitempty"`
	Timeout        int    `json:"timeout"`
}

type hookGroupEntry struct {
	Matcher string             `json:"matcher"`
	Hooks   []hookCommandEntry `json:"hooks"`
}

func (p *Provider) isOwnHookResult(h gjson.Result) bool {
	if !h.IsObject() {
		return false
	}
	if !strings.Contains(h.Raw, "KAJI_HOOK_CLI") && !strings.Contains(h.Raw, `\u`) {
		return false
	}
	marker := p.ownHookMarker()
	for _, key := range [...]string{"command", "commandWindows", "command_windows"} {
		val := h.Get(key)
		if val.Type == gjson.String && strings.Contains(val.Str, "KAJI_HOOK_CLI") && strings.Contains(val.Str, marker) {
			return true
		}
	}
	return false
}

func (p *Provider) isOwnHookTrusted(raw json.RawMessage) bool {
	if !bytes.Contains(raw, kajiHookCLIBytes) && !bytes.Contains(raw, unicodeEscapeBytes) {
		return false
	}
	return p.isOwnHookResult(gjson.ParseBytes(raw))
}

// isOwnHook reports a command hook Kaji installed: it names KAJI_HOOK_CLI and this provider, so Paseo's hooks and the user's are left alone.
func (p *Provider) isOwnHook(raw json.RawMessage) bool {
	if !bytes.Contains(raw, kajiHookCLIBytes) && !bytes.Contains(raw, unicodeEscapeBytes) {
		return false
	}
	if !gjson.ValidBytes(raw) {
		return false
	}
	return p.isOwnHookResult(gjson.ParseBytes(raw))
}

// updateConfig merges (install) or removes (uninstall) Kaji's hooks in a JSON hooks config, keeping every other key in its place.
func (p *Provider) updateConfig(path string, install bool) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	var root object
	if len(bytes.TrimSpace(raw)) > 0 {
		if err = parseObjectInto(raw, &root); err != nil {
			return false, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	var hooks object
	if err := parseObjectInto(root.get("hooks"), &hooks); err != nil {
		hooks.reset()
	}
	var (
		keptBuf   [8]json.RawMessage
		othersBuf [8]json.RawMessage
		groupsBuf [8]json.RawMessage
		itemsBuf  [8]json.RawMessage
		g         object
	)
	peTmp := hookEncPool.Get().(*pooledHookEncoder)
	peTmp.buf.Reset()
	if cap(peTmp.slab) < len(raw)+512 {
		peTmp.slab = make([]byte, 0, max(len(raw)+512, 2048))
	} else {
		peTmp.slab = peTmp.slab[:0]
	}
	defer func() {
		if peTmp.buf.Cap() <= 256<<10 && cap(peTmp.slab) <= 256<<10 {
			peTmp.buf.Reset()
			peTmp.slab = peTmp.slab[:0]
			hookEncPool.Put(peTmp)
		}
	}()
	marshalObjTemp := func(o *object) json.RawMessage {
		peTmp.buf.Reset()
		peTmp.enc.Reset(&peTmp.buf, hookKeepOpts)
		if err := o.writeTo(&peTmp.enc); err != nil {
			panic(err)
		}
		b := bytes.TrimSuffix(peTmp.buf.Bytes(), []byte{'\n'})
		off := len(peTmp.slab)
		peTmp.slab = append(peTmp.slab, b...)
		return json.RawMessage(peTmp.slab[off:len(peTmp.slab):len(peTmp.slab)])
	}
	marshalArrTemp := func(values []json.RawMessage) json.RawMessage {
		peTmp.buf.Reset()
		peTmp.enc.Reset(&peTmp.buf, hookKeepOpts)
		if err := peTmp.enc.WriteToken(jsontext.BeginArray); err != nil {
			panic(err)
		}
		for _, v := range values {
			if err := peTmp.enc.WriteValue(jsontext.Value(v)); err != nil {
				panic(err)
			}
		}
		if err := peTmp.enc.WriteToken(jsontext.EndArray); err != nil {
			panic(err)
		}
		b := bytes.TrimSuffix(peTmp.buf.Bytes(), []byte{'\n'})
		off := len(peTmp.slab)
		peTmp.slab = append(peTmp.slab, b...)
		return json.RawMessage(peTmp.slab[off:len(peTmp.slab):len(peTmp.slab)])
	}
	for _, event := range p.Events {
		kept := keptBuf[:0]
		groups := parseArrayInto(hooks.get(event), groupsBuf[:0])
		for _, group := range groups {
			if err := parseObjectInto(group, &g); err != nil {
				kept = append(kept, group)
				continue
			}
			ownCount := 0
			others := othersBuf[:0]
			items := parseArrayInto(g.get("hooks"), itemsBuf[:0])
			for _, h := range items {
				if p.isOwnHookTrusted(h) {
					ownCount++
				} else {
					others = append(others, h)
				}
			}
			switch {
			case ownCount == 0:
				kept = append(kept, group)
			case len(others) > 0:
				g.set("hooks", marshalArrTemp(others))
				kept = append(kept, marshalObjTemp(&g))
			}
		}
		if install {
			kept = append(kept, p.installHookGroupJSON(event))
		}
		if len(kept) > 0 {
			hooks.set(event, marshalArrTemp(kept))
		} else {
			hooks.remove(event)
		}
	}
	if len(hooks.members) > 0 {
		root.set("hooks", marshalObjTemp(&hooks))
	} else {
		root.remove("hooks")
	}
	pe := hookEncPool.Get().(*pooledHookEncoder)
	pe.buf.Reset()
	if pe.buf.Cap() < len(raw)+256 {
		pe.buf.Grow(len(raw) + 256)
	}
	err = root.encodeIndentedWith(pe)
	if err != nil {
		if pe.buf.Cap() <= 256<<10 {
			hookEncPool.Put(pe)
		}
		return false, err
	}
	if raw == nil && !install {
		if pe.buf.Cap() <= 256<<10 {
			hookEncPool.Put(pe)
		}
		return false, nil
	}
	if raw != nil && bytes.Equal(raw, pe.buf.Bytes()) {
		if pe.buf.Cap() <= 256<<10 {
			hookEncPool.Put(pe)
		}
		return false, nil
	}
	outBytes := bytes.Clone(pe.buf.Bytes())
	if pe.buf.Cap() <= 256<<10 {
		hookEncPool.Put(pe)
	}
	return writeIfChanged(path, outBytes)
}

// writeIfChanged writes data to path through a private temporary file unless the file holds it already.
func writeIfChanged(path string, data []byte) (bool, error) {
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
		return false, nil
	}
	// The settings may be a link to where the user keeps their dotfiles, which is where they belong then.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	return true, nil
}

// object is a JSON object that keeps its members' order, so editing hooks leaves the rest of a user's settings file as it was.
type object struct {
	members    []member
	membersBuf [4]member
	index      map[string]int
}

func (o *object) reset() {
	clear(o.members)
	o.members = o.membersBuf[:0]
	if o.index != nil {
		clear(o.index)
		o.index = nil
	}
}

type member struct {
	key   string
	value json.RawMessage
}

func rawSliceFromInput(raw []byte, dec *jsontext.Decoder, val jsontext.Value, slab *[]byte) json.RawMessage {
	end := int(dec.InputOffset())
	start := end - len(val)
	if start >= 0 && end <= len(raw) && bytes.Equal(raw[start:end], val) {
		return json.RawMessage(raw[start:end:end])
	}
	if *slab == nil {
		*slab = make([]byte, 0, len(raw))
	}
	off := len(*slab)
	*slab = append(*slab, val...)
	return json.RawMessage((*slab)[off:len(*slab):len(*slab)])
}

func parseObject(raw []byte) (*object, error) {
	o := &object{}
	if err := parseObjectInto(raw, o); err != nil {
		return nil, err
	}
	return o, nil
}

func parseObjectInto(raw []byte, o *object) error {
	o.reset()
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	pd := hookDecPool.Get().(*pooledHookDecoder)
	defer func() {
		pd.br.Reset(nil)
		hookDecPool.Put(pd)
	}()
	pd.br.Reset(raw)
	pd.dec.Reset(&pd.br, hookDecodeOpts)
	tok, err := pd.dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '{' {
		return errors.New("not a JSON object")
	}
	var slab []byte
	for pd.dec.PeekKind() != '}' {
		keyTok, err := pd.dec.ReadToken()
		if err != nil {
			return err
		}
		key := keyTok.String()
		val, err := pd.dec.ReadValue()
		if err != nil {
			return err
		}
		o.set(key, rawSliceFromInput(raw, &pd.dec, val, &slab))
	}
	if _, err := pd.dec.ReadToken(); err != nil {
		return err
	}
	// Writing the object back would delete what comes after it.
	if _, err := pd.dec.ReadToken(); !errors.Is(err, io.EOF) {
		return errors.New("something follows the JSON object")
	}
	return nil
}

func parseArray(raw json.RawMessage) []json.RawMessage {
	return parseArrayInto(raw, nil)
}

func parseArrayInto(raw json.RawMessage, out []json.RawMessage) []json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	pd := hookDecPool.Get().(*pooledHookDecoder)
	defer func() {
		pd.br.Reset(nil)
		hookDecPool.Put(pd)
	}()
	pd.br.Reset(raw)
	pd.dec.Reset(&pd.br, hookDecodeOpts)
	tok, err := pd.dec.ReadToken()
	if err != nil || tok.Kind() != '[' {
		return nil
	}
	var slab []byte
	for pd.dec.PeekKind() != ']' {
		val, err := pd.dec.ReadValue()
		if err != nil {
			return nil
		}
		out = append(out, rawSliceFromInput(raw, &pd.dec, val, &slab))
	}
	if _, err := pd.dec.ReadToken(); err != nil {
		return nil
	}
	return out
}

func (o *object) get(key string) json.RawMessage {
	if o.index != nil {
		if i, ok := o.index[key]; ok {
			return o.members[i].value
		}
		return nil
	}
	for _, m := range o.members {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

func (o *object) set(key string, value json.RawMessage) {
	if o.index != nil {
		if i, ok := o.index[key]; ok {
			o.members[i].value = value
			return
		}
		o.index[key] = len(o.members)
		o.members = append(o.members, member{key: key, value: value})
		return
	}
	for i := range o.members {
		if o.members[i].key == key {
			o.members[i].value = value
			return
		}
	}
	o.members = append(o.members, member{key: key, value: value})
	if len(o.members) > 8 {
		o.index = make(map[string]int, len(o.members)*2)
		for i, m := range o.members {
			o.index[m.key] = i
		}
	}
}

func (o *object) remove(key string) {
	idx := -1
	if o.index != nil {
		if i, ok := o.index[key]; ok {
			idx = i
		}
	} else {
		for i := range o.members {
			if o.members[i].key == key {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return
	}
	o.members = append(o.members[:idx], o.members[idx+1:]...)
	if o.index != nil {
		delete(o.index, key)
		for i := idx; i < len(o.members); i++ {
			o.index[o.members[i].key] = i
		}
	}
}

func (o *object) writeTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, m := range o.members {
		if err := enc.WriteToken(jsontext.String(m.key)); err != nil {
			return err
		}
		if err := enc.WriteValue(jsontext.Value(m.value)); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

func (o *object) encodeIndented(buf *bytes.Buffer) error {
	enc := jsontext.NewEncoder(buf, hookIndentOpts)
	return o.writeTo(enc)
}

func (o *object) encodeIndentedWith(pe *pooledHookEncoder) error {
	pe.enc.Reset(&pe.buf, hookIndentOpts)
	return o.writeTo(&pe.enc)
}

func (o *object) marshal() json.RawMessage {
	pe := hookEncPool.Get().(*pooledHookEncoder)
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, hookKeepOpts)
	if err := o.writeTo(&pe.enc); err != nil {
		if pe.buf.Cap() <= 256<<10 {
			hookEncPool.Put(pe)
		}
		panic(err)
	}
	res := bytes.Clone(bytes.TrimSuffix(pe.buf.Bytes(), []byte{'\n'}))
	if pe.buf.Cap() <= 256<<10 {
		hookEncPool.Put(pe)
	}
	return res
}

// marshalArray is the counterpart of parseArray.
func marshalArray(values []json.RawMessage) json.RawMessage {
	pe := hookEncPool.Get().(*pooledHookEncoder)
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, hookKeepOpts)
	if err := pe.enc.WriteToken(jsontext.BeginArray); err != nil {
		if pe.buf.Cap() <= 256<<10 {
			hookEncPool.Put(pe)
		}
		panic(err)
	}
	for _, v := range values {
		if err := pe.enc.WriteValue(jsontext.Value(v)); err != nil {
			if pe.buf.Cap() <= 256<<10 {
				hookEncPool.Put(pe)
			}
			panic(err)
		}
	}
	if err := pe.enc.WriteToken(jsontext.EndArray); err != nil {
		if pe.buf.Cap() <= 256<<10 {
			hookEncPool.Put(pe)
		}
		panic(err)
	}
	res := bytes.Clone(bytes.TrimSuffix(pe.buf.Bytes(), []byte{'\n'}))
	if pe.buf.Cap() <= 256<<10 {
		hookEncPool.Put(pe)
	}
	return res
}

func mustMarshal(v any) json.RawMessage {
	b, err := jsonv2.Marshal(v, hookMarshalOpts)
	if err != nil {
		panic(err)
	}
	return b
}

// hookStates maps events to activity directly, for providers whose events need no input.
func hookStates(states map[string]string) func(string, func() string) string {
	return func(event string, _ func() string) string { return states[event] }
}

var claudeProvider = &Provider{
	ID:           "claude",
	Events:       []string{"UserPromptSubmit", "PostToolUse", "PostToolUseFailure", "Stop", "StopFailure", "SessionEnd", "Notification"},
	configDir:    ".claude",
	configDirEnv: "CLAUDE_CONFIG_DIR",
	configFile:   "settings.json",
	resolve: func(event string, input func() string) string {
		switch event {
		case "UserPromptSubmit":
			return protocol.HookActivityRunning
		case "Stop", "StopFailure", "SessionEnd":
			return protocol.HookActivityIdle
		case "Notification":
			// The other notifications, such as a finished sign-in, ask nothing of the user. permission_prompt comes once a prompt has waited about six seconds; the PermissionRequest hook would come at once, but also for calls that another hook answers or that are refused without a prompt.
			var n struct {
				NotificationType string `json:"notification_type"`
			}
			if input == nil || jsonv2.Unmarshal([]byte(input()), &n, hookDecodeOpts) != nil {
				return ""
			}
			switch n.NotificationType {
			case "idle_prompt", "permission_prompt", "elicitation_dialog", "elicitation_url_dialog":
				return protocol.HookActivityNeedsInput
			}
		case "PostToolUse", "PostToolUseFailure":
			// No hook reports the answer to a prompt, so the turn counts as running again once a tool has finished. A tool of a subagent says nothing: it may finish while the main conversation waits for the user, or after its Stop, which no other Stop would follow. Neither does a tool that the user interrupted, because no Stop follows then.
			var tool struct {
				AgentID     string `json:"agent_id"`
				IsInterrupt bool   `json:"is_interrupt"`
			}
			if input != nil && jsonv2.Unmarshal([]byte(input()), &tool, hookDecodeOpts) == nil && tool.AgentID == "" && !tool.IsInterrupt {
				return protocol.HookActivityRunning
			}
		}
		return ""
	},
}

var codexProvider = &Provider{
	ID:             "codex",
	Events:         []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop"},
	configDir:      ".codex",
	configDirEnv:   "CODEX_HOME",
	configFile:     "hooks.json",
	windowsCommand: true,
	resolve: hookStates(map[string]string{
		"UserPromptSubmit":  protocol.HookActivityRunning,
		"PreToolUse":        protocol.HookActivityRunning,
		"PostToolUse":       protocol.HookActivityRunning,
		"PermissionRequest": protocol.HookActivityNeedsInput,
		"Stop":              protocol.HookActivityIdle,
	}),
}

var opencodeProvider = &Provider{
	ID:           "opencode",
	Events:       []string{"session.status.busy", "session.status.retry", "session.status.idle", "permission.asked", "permission.replied"},
	configDir:    "opencode",
	configDirEnv: "OPENCODE_CONFIG_DIR",
	xdgConfig:    true,
	configFile:   "plugins/kaji-terminal-activity.js",
	pluginSource: opencodePluginSource,
	resolve: hookStates(map[string]string{
		"session.status.busy":  protocol.HookActivityRunning,
		"session.status.retry": protocol.HookActivityRunning,
		"session.status.idle":  protocol.HookActivityIdle,
		"permission.asked":     protocol.HookActivityNeedsInput,
		"permission.replied":   protocol.HookActivityRunning,
	}),
}

// opencodePluginSource is the OpenCode plugin, as Paseo's: OpenCode 1 calls server() with session.status snapshots, OpenCode 2 calls setup() and publishes session.execution transitions, and both enqueue reports so an older busy report cannot overwrite idle.
const opencodePluginSource = `const V1_STATUS_EVENTS = {
  busy: "session.status.busy",
  retry: "session.status.retry",
  idle: "session.status.idle",
};

const V2_EVENTS = {
  "session.execution.started": "session.status.busy",
  "session.execution.succeeded": "session.status.idle",
  "session.execution.failed": "session.status.idle",
  "session.execution.interrupted": "session.status.idle",
  "permission.asked": "permission.asked",
  "permission.replied": "permission.replied",
};

function kajiEventForV1(event) {
  const type = event.type;
  if (type === "permission.asked") return "permission.asked";
  if (type === "permission.replied") return "permission.replied";
  if (type !== "session.status") return null;
  return V1_STATUS_EVENTS[event.properties.status.type] ?? null;
}

let pendingHook = Promise.resolve();

function runKajiHook(event) {
  if (!process.env.KAJI_TERMINAL_ID) return;
  pendingHook = pendingHook.then(async () => {
    try {
      const child = Bun.spawn([process.env.KAJI_HOOK_CLI || "kaji", "hooks", "opencode", event], {
        stdin: "ignore",
        stdout: "ignore",
        stderr: "ignore",
      });
      await child.exited;
    } catch {}
  });
  return pendingHook;
}

export default {
  id: "kaji-terminal-activity",
  server() {
    return {
      event: async ({ event }) => {
        const kajiEvent = kajiEventForV1(event);
        if (kajiEvent) await runKajiHook(kajiEvent);
      },
    };
  },
  setup(ctx) {
    const controller = new AbortController();
    void (async () => {
      for await (const event of ctx.event.subscribe({ signal: controller.signal })) {
        const kajiEvent = V2_EVENTS[event.type];
        if (kajiEvent) await runKajiHook(kajiEvent);
      }
    })().catch(() => {});
    return () => controller.abort();
  },
};
`
