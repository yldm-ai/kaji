package demohost

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type file struct{ path, text string }

// projectFiles are the files of each project on its main branch, but for the one that the login fix changes.
var projectFiles = map[string][]file{
	"calendar": {
		{"README.md", "# Calendar\n\nA small calendar for a team. `go run .` starts it on port 8080.\n\n- `events.go` loads and saves the events\n- `session.go` keeps people signed in\n"},
		{"events.go", `package calendar

import (
	"encoding/json"
	"os"
	"time"
)

type Event struct {
	Title      string
	Start, End time.Time
}

// Load reads the events that Save wrote.
func Load(path string) (events []Event, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return events, json.Unmarshal(data, &events)
}

func Save(path string, events []Event) error {
	data, err := json.MarshalIndent(events, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
`},
		{"go.mod", "module example.com/calendar\n\ngo 1.27\n"},
	},
	"shop": {
		{"README.md", "# Shop\n\nA shop with a checkout in three steps. Open `checkout.html` to see it.\n"},
		{"checkout.html", `<!doctype html>
<html lang="en">
<title>Checkout</title>
<form action="/order" method="post">
  <fieldset>
    <legend>Address</legend>
    <label>Name <input name="name" autocomplete="name" required></label>
    <label>Street <input name="street" autocomplete="street-address" required></label>
  </fieldset>
  <fieldset>
    <legend>Payment</legend>
    <label><input type="radio" name="pay" value="card" checked> Card</label>
    <label><input type="radio" name="pay" value="delivery"> On delivery</label>
  </fieldset>
  <button>Review the order</button>
</form>
</html>
`},
	},
}

// filesIn are the files of the workspace in cwd, sorted by name, and how Git marks those that changed.
func filesIn(cwd string) (all []file, marks map[string]string) {
	project, fixes := strings.CutSuffix(strings.TrimPrefix(cwd, root), "-fix-login")
	all, marks = slices.Clone(projectFiles[project]), map[string]string{}
	if project == "calendar" {
		for _, c := range changes() {
			switch {
			case !fixes && c.OldContent != "":
				all = append(all, file{c.Path, c.OldContent})
			case fixes:
				all = append(all, file{c.Path, c.NewContent})
				if marks[c.Path] = "M"; c.OldContent == "" {
					marks[c.Path] = "?"
				}
			}
		}
	}
	slices.SortFunc(all, func(a, b file) int { return strings.Compare(a.path, b.path) })
	return all, marks
}

// list is every file whose name has query in it. The projects have no folders.
func (h *Host) list(cwd, query string) []protocol.FileEntry {
	all, marks := filesIn(cwd)
	out := []protocol.FileEntry{}
	for _, f := range all {
		if strings.Contains(strings.ToLower(f.path), strings.ToLower(query)) {
			out = append(out, protocol.FileEntry{Name: f.path, Path: f.path, Size: int64(len(f.text)), GitState: marks[f.path], ModTime: h.started})
		}
	}
	return out
}

func (h *Host) read(cwd, rel string) (protocol.FileReadResponse, bool) {
	all, _ := filesIn(cwd)
	i := slices.IndexFunc(all, func(f file) bool { return f.path == path.Clean(rel) })
	if i < 0 {
		return protocol.FileReadResponse{}, false
	}
	return protocol.FileReadResponse{Path: all[i].path, Content: all[i].text, Size: int64(len(all[i].text)), Kind: "text", Revision: "demo", ModifiedAt: h.started.Format(time.RFC3339Nano)}, true
}

// version is what the app watches a file by. None changes here.
func (h *Host) version(cwd, rel string) protocol.FileVersion {
	f, ok := h.read(cwd, rel)
	if !ok {
		return protocol.FileVersion{Status: "missing", Cwd: cwd, Path: rel}
	}
	return protocol.FileVersion{Status: "ready", Cwd: cwd, Path: f.Path, Size: f.Size, ModifiedAt: f.ModifiedAt, Revision: f.Revision, Kind: f.Kind}
}

// download hands out the file that raw asks for, as saving it to the device or sharing it does.
func (c *conn) download(raw []byte) {
	f, err := protocol.DecodeFileTransferFrame(raw)
	var ask protocol.FileBeginMeta
	if err != nil || f.Opcode != protocol.FileOpBegin || jsonv2.Unmarshal(f.Payload, &ask, jsonv1.DefaultOptionsV1()) != nil || ask.Direction != "download" {
		return
	}
	answer := func(op protocol.FileTransferOpcode, payload []byte) {
		c.send(websocket.MessageBinary, protocol.EncodeFileTransferFrame(op, f.StreamID, payload))
	}
	file, ok := c.host.read(ask.Cwd, ask.Path)
	if !ok || ask.Path == "" {
		answer(protocol.FileOpError, []byte("not found"))
		return
	}
	begin, _ := jsonv2.Marshal(protocol.FileBeginMeta{Path: file.Path, Size: file.Size}, jsonv1.DefaultOptionsV1())
	answer(protocol.FileOpBegin, begin)
	answer(protocol.FileOpChunk, []byte(file.Content))
	answer(protocol.FileOpEnd, nil)
}
