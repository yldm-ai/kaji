package browsertools

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSavedFilesStayInTheSessionsFolder(t *testing.T) {
	base := t.TempDir()
	dir, outside := filepath.Join(base, "work"), filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(dir, ".git", "hooks"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "there.png"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(outside, filepath.Join(dir, "link")) == nil
	page := func(ExecuteInput) protocol.BrowserAutomationResponse {
		return protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdScreenshot, DataBase64: base64.StdEncoding.EncodeToString([]byte("picture")), Width: 3, Height: 4, Truncated: true})
	}
	export := func(cwd, path string) protocol.BrowserAutomationResponse {
		return ExportPage(page, ExecuteInput{Cwd: cwd}, path)
	}
	for path, at := range map[string]string{"page.png": "page.png", "shots/new/a.PNG": "shots/new/a.PNG", filepath.Join(dir, "b.png"): "b.png", "x/../c.png": "c.png"} {
		resp := export(dir, path)
		if !resp.OK || resp.Result.DataBase64 != "" || resp.Result.FilePaths[0] != filepath.Join(dir, filepath.FromSlash(at)) {
			t.Fatalf("%q answers %+v %+v", path, resp.Result, resp.Error)
		}
		if got, err := os.ReadFile(resp.Result.FilePaths[0]); err != nil || string(got) != "picture" {
			t.Fatalf("%q holds %q: %v", path, got, err)
		}
		if text := Summarize(resp); !strings.Contains(text, "3x4") || !strings.Contains(text, "its end is missing") {
			t.Fatalf("the answer is %q", text)
		}
	}
	refused := []string{"there.png", "../a.png", filepath.Join(outside, "a.png"), ".git/hooks/a.png", "sub/.GIT/a.png", "", ".", "a.txt", "shots"}
	if linked {
		refused = append(refused, "link/a.png")
	}
	for _, path := range refused {
		if resp := export(dir, path); resp.OK || resp.Error.Retryable {
			t.Errorf("%q answers %+v", path, resp)
		}
	}
	if resp := export("", "a.png"); resp.OK {
		t.Error("a file was saved without a session's folder")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "there.png")); string(got) != "mine" {
		t.Errorf("the file that was there holds %q", got)
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("outside are %v", left)
	}
	failing := func(ExecuteInput) protocol.BrowserAutomationResponse {
		return protocol.BrowserFailure("r", protocol.BrowserErrNoFrame, "no frame", true)
	}
	if resp := ExportPage(failing, ExecuteInput{Cwd: dir}, "none.png"); resp.OK || resp.Error.Code != protocol.BrowserErrNoFrame {
		t.Errorf("a page without a picture answers %+v", resp)
	}
	if _, err := os.Stat(filepath.Join(dir, "none.png")); !os.IsNotExist(err) {
		t.Errorf("a file without a picture is left: %v", err)
	}
}

func TestADownloadIsSavedInParts(t *testing.T) {
	file := bytes.Repeat([]byte("0123456789"), 7)
	// give answers the file in parts of 32 bytes, growing it by grow bytes at every part.
	give := func(name string, grow int) Execute {
		return func(in ExecuteInput) protocol.BrowserAutomationResponse {
			at := in.Command.Offset
			return protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: in.Command.Command, Value: name, Offset: at, FileBytes: int64(len(file) + grow*at), DataBase64: base64.StdEncoding.EncodeToString(file[at:min(at+32, len(file))])})
		}
	}
	dir := t.TempDir()
	in := ExecuteInput{Cwd: dir, Command: protocol.BrowserAutomationCommand{BrowserID: "tab", DownloadID: "7"}}
	resp := SaveDownload(give("orders.csv", 0), in, "")
	if !resp.OK || resp.Result.FilePaths[0] != filepath.Join(dir, "orders.csv") || !strings.Contains(Summarize(resp), "70 bytes") {
		t.Fatalf("saving answers %+v %+v", resp.Result, resp.Error)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "orders.csv")); err != nil || !bytes.Equal(got, file) {
		t.Fatalf("the file holds %q: %v", got, err)
	}
	if resp := SaveDownload(give("orders.csv", 0), in, ""); resp.OK {
		t.Fatal("a second download took the place of the first")
	}
	if resp := SaveDownload(give("../../up.csv", 0), in, ""); !resp.OK || resp.Result.FilePaths[0] != filepath.Join(dir, "up.csv") {
		t.Fatalf("a name that leads out answers %+v %+v", resp.Result, resp.Error)
	}
	if resp := SaveDownload(give("b.csv", 0), in, "data/new/"); !resp.OK || resp.Result.FilePaths[0] != filepath.Join(dir, "data", "new", "b.csv") {
		t.Fatalf("a folder answers %+v %+v", resp.Result, resp.Error)
	}
	if resp := SaveDownload(give("a.csv", 1), in, "changed.csv"); resp.OK {
		t.Fatal("a file that changed meanwhile was saved")
	}
	if _, err := os.Stat(filepath.Join(dir, "changed.csv")); !os.IsNotExist(err) {
		t.Fatalf("half a file is left: %v", err)
	}
	empty := func(ExecuteInput) protocol.BrowserAutomationResponse {
		return protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Value: "empty.txt"})
	}
	if resp := SaveDownload(empty, in, ""); !resp.OK {
		t.Fatalf("an empty file answers %+v", resp.Error)
	}
	large := func(ExecuteInput) protocol.BrowserAutomationResponse {
		return protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Value: "large.iso", FileBytes: protocol.BrowserDownloadMaxBytes + 1})
	}
	if resp := SaveDownload(large, in, ""); resp.OK {
		t.Fatal("a file over the limit was taken")
	}
}

func TestSummarizeDownloads(t *testing.T) {
	say := func(r protocol.BrowserAutomationResult) string {
		r.Command = protocol.BrowserCmdDownloads
		return Summarize(protocol.BrowserSuccess("r", r))
	}
	if got := say(protocol.BrowserAutomationResult{}); !strings.Contains(got, "gave no files") {
		t.Errorf("without files: %q", got)
	}
	got := say(protocol.BrowserAutomationResult{Truncated: true, Downloads: []protocol.BrowserDownloadInfo{{DownloadID: "7", Name: "a \"b\".csv", Bytes: 5, State: protocol.BrowserDownloadFinished}}})
	if !strings.Contains(got, `downloadId=7 finished name="a \"b\".csv" bytes=5`) || !strings.Contains(got, "asked the user") {
		t.Errorf("with a file: %q", got)
	}
}
