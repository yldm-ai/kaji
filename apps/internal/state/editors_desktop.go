//go:build !js && !ios && !android

package state

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// ExternalEditor describes a detected local IDE or file manager that can open a workspace.
type ExternalEditor struct {
	ID      string
	Label   string
	Command string
	AppName string // macOS .app bundle name
	// Path is where it was found on this device: its .app bundle on macOS, and otherwise its command or program.
	Path string
	// builtOnCode is set for an app of the user that is built on VS Code, whose command takes the same arguments.
	builtOnCode bool
}

// ownEditorID is the ID of the app that the user added to the list.
const ownEditorID = "own"

// choosesEditors reports whether the user can add an app of this device to those that open workspaces.
const choosesEditors = true

// renamedApps are the names under which the macOS app of an editor was sold later. That of Cursor is Grok Build.app since its version 3.36; its identifier, its command line and its links stayed the same.
var renamedApps = map[string]string{"cursor": "Grok Build"}

// macAppFolders are the folders in which macOS keeps apps. JetBrains Toolbox and people without administrator rights use the second one.
func macAppFolders() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return []string{"/Applications"}
	}
	return []string{"/Applications", filepath.Join(home, "Applications")}
}

// findApp looks for the editor's app in folders, under its new name first, because an update can leave the old app behind.
func (ed ExternalEditor) findApp(folders []string) (ExternalEditor, bool) {
	for _, name := range []string{renamedApps[ed.ID], ed.AppName} {
		if name == "" {
			continue
		}
		for _, dir := range folders {
			p := filepath.Join(dir, name+".app")
			if info, err := os.Stat(p); err != nil || !info.IsDir() {
				continue
			}
			if name != ed.AppName {
				ed.Label = name
			}
			ed.Path = p
			return ed, true
		}
	}
	return ed, false
}

// DetectExternalEditors probes locally installed editors (excluding Trae/Kiro).
func DetectExternalEditors() []ExternalEditor {
	candidates := []ExternalEditor{
		{ID: "cursor", Label: "Cursor", Command: "cursor", AppName: "Cursor"},
		{ID: "vscode", Label: "VS Code", Command: "code", AppName: "Visual Studio Code"},
		{ID: "windsurf", Label: "Windsurf", Command: "windsurf", AppName: "Windsurf"},
		{ID: "zed", Label: "Zed", Command: "zed", AppName: "Zed"},
		{ID: "goland", Label: "GoLand", Command: "goland", AppName: "GoLand"},
		{ID: "intellij", Label: "IntelliJ IDEA", Command: "idea", AppName: "IntelliJ IDEA"},
		{ID: "pycharm", Label: "PyCharm", Command: "pycharm", AppName: "PyCharm"},
		{ID: "webstorm", Label: "WebStorm", Command: "webstorm", AppName: "WebStorm"},
		{ID: "xcode", Label: "Xcode", Command: "xed", AppName: "Xcode"},
	}
	var out []ExternalEditor
	for _, c := range candidates {
		if runtime.GOOS == "darwin" {
			if found, ok := c.findApp(macAppFolders()); ok {
				out = append(out, found)
				continue
			}
		}
		if p, err := exec.LookPath(c.Command); err == nil {
			c.Path = p
			out = append(out, c)
		}
	}
	if runtime.GOOS == "darwin" {
		out = append(out, ExternalEditor{ID: "finder", Label: "Finder", AppName: "Finder"})
	}
	return out
}

// OpenInExternalEditor launches the chosen local editor on targetPath.
func OpenInExternalEditor(ed ExternalEditor, targetPath string) error {
	if runtime.GOOS == "darwin" {
		if ed.ID == "finder" {
			return exec.Command("open", targetPath).Start()
		}
		if isAppBundle(ed.Path) {
			return exec.Command("open", "-a", ed.Path, targetPath).Start()
		}
	}
	if ed.ID == ownEditorID {
		return exec.Command(ed.Path, targetPath).Start()
	}
	if ed.Command != "" {
		return exec.Command(ed.Command, targetPath).Start()
	}
	return exec.Command("open", targetPath).Start()
}

// ErrRemoteEditorUnsupported is returned for editors that cannot open a folder on an SSH host (Orca remote-editor-unsupported).
var ErrRemoteEditorUnsupported = errors.New("this editor cannot open folders on SSH hosts")

// SupportsRemoteSSH reports whether the editor opens SSH workspaces: the VS Code family through Remote-SSH and Zed through ssh:// URLs.
func (ed ExternalEditor) SupportsRemoteSSH() bool {
	switch ed.ID {
	case "vscode", "cursor", "windsurf", "zed":
		return true
	}
	return false
}

// RemoteEditorArgs builds the launch arguments that open remotePath on an SSH host (Orca remote-ssh-editor-launch.ts): `--remote ssh-remote+<authority> <path>` for the VS Code family (Cursor adds --new-window so it does not reuse the last workbench) and a `ssh://[user@]host[:port]/path` URL for Zed.
func RemoteEditorArgs(ed ExternalEditor, t sshtunnel.Target, remotePath string) ([]string, error) {
	if !ed.SupportsRemoteSSH() {
		return nil, ErrRemoteEditorUnsupported
	}
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	if !path.IsAbs(remotePath) {
		return nil, errors.New("the remote workspace path is not absolute")
	}
	if ed.ID == "zed" {
		user, host := "", t.Host
		if at := strings.LastIndex(host, "@"); at >= 0 {
			user, host = host[:at], host[at+1:]
		}
		if strings.Contains(host, ":") {
			host = "[" + strings.Trim(host, "[]") + "]"
		}
		u := url.URL{Scheme: "ssh", Host: host, Path: remotePath}
		if user != "" {
			u.User = url.User(user)
		}
		if t.SSHPort != 0 {
			u.Host += ":" + strconv.Itoa(t.SSHPort)
		}
		return []string{u.String()}, nil
	}
	// Remote-SSH authorities carry [user@]host only; a custom port needs a Host alias in ~/.ssh/config.
	if t.SSHPort != 0 && t.SSHPort != 22 {
		return nil, errors.New("add a Host alias with this Port to ~/.ssh/config to open the workspace in " + ed.Label)
	}
	args := []string{"--remote", "ssh-remote+" + t.Host, remotePath}
	if ed.ID == "cursor" {
		args = append([]string{"--new-window"}, args...)
	}
	return args, nil
}

// OpenRemoteInExternalEditor opens remotePath on an SSH host in the chosen editor.
func OpenRemoteInExternalEditor(ed ExternalEditor, t sshtunnel.Target, remotePath string) error {
	args, err := RemoteEditorArgs(ed, t, remotePath)
	if err != nil {
		return err
	}
	bin, ok := ed.binary()
	if !ok {
		bin = ed.Command
	}
	return exec.Command(bin, args...).Start()
}

// binary is the editor's shell command. Editors installed without it still ship it inside the app bundle.
func (ed ExternalEditor) binary() (string, bool) {
	if ed.ID == ownEditorID && !ed.builtOnCode {
		// What such an app makes of arguments is not known.
		return "", false
	}
	if ed.Command != "" {
		if p, err := exec.LookPath(ed.Command); err == nil {
			return p, true
		}
	}
	if isAppBundle(ed.Path) {
		// The first versions of Grok Build have the command of Cursor only under the name that VS Code gives it.
		for _, rel := range []string{"Contents/Resources/app/bin/" + ed.Command, "Contents/Resources/app/bin/code", "Contents/MacOS/cli", "Contents/MacOS/" + ed.Command} {
			if p := filepath.Join(ed.Path, rel); isExecutableFile(p) {
				return p, true
			}
		}
	}
	return "", false
}

// OpensFiles reports whether the editor opens single files, of an SSH host when remote. Finder only shows folders, and only the VS Code family is known to open a file through SSH at a line.
func (ed ExternalEditor) OpensFiles(remote bool) bool {
	return ed.ID != "finder" && (!remote || ed.vsCode() && ed.SupportsRemoteSSH())
}

func (ed ExternalEditor) vsCode() bool {
	return ed.ID == "vscode" || ed.ID == "cursor" || ed.ID == "windsurf" || ed.builtOnCode
}

// fileArgs are the arguments that open file in the editor at line and column, which count from 1 and are 0 when not known. The IntelliJ family gets the line only: its command counts columns another way.
func (ed ExternalEditor) fileArgs(file string, line, column int) []string {
	if line <= 0 {
		return []string{file}
	}
	at := file + ":" + strconv.Itoa(line)
	if column > 0 {
		at += ":" + strconv.Itoa(column)
	}
	switch {
	case ed.vsCode():
		return []string{"--goto", at}
	case ed.ID == "zed":
		return []string{at}
	}
	return []string{"--line", strconv.Itoa(line), file}
}

// OpenFileInExternalEditor opens file in the chosen local editor, at line and column where they are known.
func OpenFileInExternalEditor(ed ExternalEditor, file string, line, column int) error {
	bin, ok := ed.binary()
	if !ok {
		// Without its command the editor can only be handed the file.
		return OpenInExternalEditor(ed, file)
	}
	return exec.Command(bin, ed.fileArgs(file, line, column)...).Start()
}

// remoteFileArgs are the arguments that open file of an SSH host in the editor at line and column.
func (ed ExternalEditor) remoteFileArgs(t sshtunnel.Target, file string, line, column int) ([]string, error) {
	if !ed.OpensFiles(true) {
		return nil, ErrRemoteEditorUnsupported
	}
	args, err := RemoteEditorArgs(ed, t, file)
	if err != nil {
		return nil, err
	}
	// The path is the last argument.
	return append(args[:len(args)-1], ed.fileArgs(file, line, column)...), nil
}

// OpenRemoteFileInExternalEditor opens file of an SSH host in the chosen editor, at line and column where they are known.
func OpenRemoteFileInExternalEditor(ed ExternalEditor, t sshtunnel.Target, file string, line, column int) error {
	args, err := ed.remoteFileArgs(t, file, line, column)
	if err != nil {
		return err
	}
	bin, ok := ed.binary()
	if !ok {
		bin = ed.Command
	}
	return exec.Command(bin, args...).Start()
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func isAppBundle(p string) bool {
	if runtime.GOOS != "darwin" || !strings.EqualFold(filepath.Ext(p), ".app") {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// ownEditor is the app at path as an editor, if it is one that can be started.
func ownEditor(path string) (ExternalEditor, bool) {
	ed := ExternalEditor{ID: ownEditorID, Label: appLabel(path), Path: path}
	switch {
	case path == "" || !filepath.IsAbs(path):
		return ExternalEditor{}, false
	case isAppBundle(path):
		ed.Command = codeCommand(filepath.Join(path, "Contents", "Resources", "app"))
	case runtime.GOOS == "windows" && !slices.Contains([]string{".exe", ".cmd", ".bat"}, strings.ToLower(filepath.Ext(path))):
		return ExternalEditor{}, false
	case runtime.GOOS != "windows" && !isExecutableFile(path):
		return ExternalEditor{}, false
	default:
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return ExternalEditor{}, false
		}
		at := path
		if p, err := filepath.EvalSymlinks(path); err == nil {
			at = p
		}
		// Code.exe lies beside the folder resources, and the program bin/code one below it.
		dir := filepath.Dir(at)
		if codeCommand(filepath.Join(dir, "resources", "app")) != "" || codeCommand(filepath.Join(filepath.Dir(dir), "resources", "app")) != "" {
			ed.Command = path
		}
	}
	ed.builtOnCode = ed.Command != ""
	return ed, true
}

// codeCommand is the name of the command that an app built on VS Code has, read from the product.json in dir, and empty for every other app.
func codeCommand(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "product.json"))
	if err != nil {
		return ""
	}
	var product struct {
		Name string `json:"applicationName"`
	}
	if json.Unmarshal(raw, &product) != nil || strings.ContainsAny(product.Name, `/\`) {
		return ""
	}
	return product.Name
}

// appLabel is the name of an app by its file, such as Nova.app, nova.exe or Nova.AppImage.
func appLabel(path string) string {
	name := filepath.Base(path)
	switch ext := filepath.Ext(name); strings.ToLower(ext) {
	case ".app", ".exe", ".cmd", ".bat", ".appimage":
		return strings.TrimSuffix(name, ext)
	}
	return name
}

// AppFiles are the files that the system's panel offers when the user chooses an app, and the folder it starts in.
func AppFiles() core.PickFilesOptions {
	switch runtime.GOOS {
	case "darwin":
		return core.PickFilesOptions{Types: []string{".app"}, Start: "/Applications"}
	case "windows":
		return core.PickFilesOptions{Types: []string{".exe", ".cmd", ".bat"}, Start: os.Getenv("LOCALAPPDATA")}
	}
	return core.PickFilesOptions{Start: "/usr/bin"}
}
