//go:build darwin && !ios

package uicmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

type fakeApp struct {
	got    uilink.Command
	result uilink.Result
}

func (*fakeApp) Windows() []int { return []int{21} }
func (*fakeApp) Screenshot(context.Context, int) ([]byte, error) {
	return []byte("png"), nil
}
func (*fakeApp) Tree(_ context.Context, window int, values bool) ([]uilink.Element, error) {
	if window != 21 {
		return nil, errors.New("no such window")
	}
	e := uilink.Element{Path: "0.0", Role: "AXButton", Name: "Send", Bounds: uilink.Bounds{X: 5, Width: 40}}
	if values {
		e.Value = "on"
	}
	return []uilink.Element{{Path: "0", Role: "AXWindow"}, e}, nil
}
func (a *fakeApp) Run(_ context.Context, c uilink.Command) (uilink.Result, error) {
	a.got = c
	return a.result, nil
}

// testLink has the command look for apps in a new folder.
func testLink(t *testing.T) string {
	t.Helper()
	// A socket path has room for about 100 bytes, which t.TempDir can exceed.
	tmp, err := os.MkdirTemp("/tmp", "kaji-ui-")
	if err != nil {
		t.Fatal(err)
	}
	dir, before := filepath.Join(tmp, "ui"), linkDir
	linkDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() {
		linkDir = before
		_ = os.RemoveAll(tmp)
	})
	return dir
}

func TestTheAppListsControlsWhileTheScreenIsLocked(t *testing.T) {
	dir, w := testLink(t), window{PID: os.Getpid(), Window: 21}
	if _, err := appTree(t.Context(), w, options{}); !errors.Is(err, errOldApp) {
		t.Errorf("an app that does not list its controls gives %v", err)
	}
	stop, err := uilink.Serve(dir, &fakeApp{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	// The command that the app runs for another one asks the app as well.
	t.Setenv(uilink.DirectEnv, "1")
	if got, err := appTree(t.Context(), w, options{}); err != nil || len(got) != 2 || got[1].Name != "Send" || got[1].Value != "" {
		t.Errorf("tree = %+v, %v", got, err)
	}
	got, err := appTree(t.Context(), w, options{role: "AXButton", values: true})
	if err != nil || len(got) != 1 || got[0].String() != `0.0 AXButton "Send" [5,0 40x0] value="on"` {
		t.Errorf("buttons = %v, %v", got, err)
	}
	if data, _ := json.Marshal(got); string(data) != `[{"path":"0.0","role":"AXButton","name":"Send","value":"on","bounds":{"x":5,"y":0,"width":40,"height":0}}]` {
		t.Errorf("JSON = %s", data)
	}
	// Scripts read the list, so nothing found is an empty one.
	if got, err := appTree(t.Context(), w, options{name: "Stop"}); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no match = %#v, %v", got, err)
	}
	w.Window = 22
	if _, err := appTree(t.Context(), w, options{}); err == nil || err.Error() != "no such window" {
		t.Errorf("error of the app = %v", err)
	}
}

func TestScreenLocked(t *testing.T) {
	var a api
	if err := a.load(); err != nil {
		t.Fatal(err)
	}
	session := func(key string, value bool) id {
		number := id(objc.GetClass("NSNumber")).Send(sel("numberWithBool:"), value)
		return id(objc.GetClass("NSDictionary")).Send(sel("dictionaryWithObject:forKey:"), number, str(key))
	}
	if !screenLocked(session("CGSSessionScreenIsLocked", true)) || screenLocked(session("CGSSessionScreenIsLocked", false)) || screenLocked(session("kCGSSessionOnConsoleKey", true)) {
		t.Error("the lock of the session is misread")
	}
}

func TestTheAppDoesWhatThisProgramMayNot(t *testing.T) {
	dir := testLink(t)
	w := window{PID: os.Getpid(), Window: 21}
	if err := handOver(w, "key", []string{"cmd+k"}, options{}); !errors.Is(err, errOldApp) {
		t.Errorf("an app without the link gives %v", err)
	}
	app := &fakeApp{}
	stop, err := uilink.Serve(dir, app)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if got := appWindows([]int{os.Getpid(), 1}); !reflect.DeepEqual(got, map[int][]int{os.Getpid(): {21}}) {
		t.Errorf("windows = %v", got)
	}
	if got, err := appPicture(t.Context(), w); err != nil || string(got) != "png" {
		t.Errorf("picture = %q, %v", got, err)
	}
	if err := handOver(w, "type", []string{"secret"}, options{flags: []string{"--id=field"}}); err != nil {
		t.Error(err)
	}
	if want := (uilink.Command{Window: 21, Op: "type", Flags: []string{"--id=field", "--stdin"}, Stdin: "secret"}); !reflect.DeepEqual(app.got, want) {
		t.Errorf("the app got %+v", app.got)
	}
	app.result = uilink.Result{Stderr: "control is disabled\n", Code: 1}
	if err := handOver(w, "click", nil, options{}); err == nil || err.Error() != "control is disabled" {
		t.Errorf("a failed command gives %v", err)
	}
	t.Setenv(uilink.DirectEnv, "1")
	if err := handOver(w, "click", nil, options{}); !errors.Is(err, errUntrusted) {
		t.Errorf("a command of the app asks the app again: %v", err)
	}
}

func TestPassedFlags(t *testing.T) {
	root := Command()
	root.PersistentFlags().Bool("json", false, "")
	cmd, args, err := root.Find(strings.Fields("click --json --name Settings --count 2 --pid 5 --window 6"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	if got, want := passedFlags(cmd), []string{"--count=2", "--json=true", "--name=Settings"}; !reflect.DeepEqual(got, want) {
		t.Errorf("flags = %q", got)
	}
}

func TestAScreenshotReplacesNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	if err := writeNew(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(path, []byte("two")); !errors.Is(err, os.ErrExist) {
		t.Errorf("a second screenshot gives %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "one" {
		t.Errorf("file = %q", data)
	}
}
