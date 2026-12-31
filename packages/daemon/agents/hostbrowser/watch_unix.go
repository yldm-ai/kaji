//go:build unix && !js

package hostbrowser

import (
	"os"
	"os/exec"
	"strconv"

	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
)

// clearUp waits until the daemon's end of its input closes, which nothing but the end of the daemon does. Then it ends the process group $1, which gets a moment to do so by itself, and removes the folder $2.
const clearUp = `read -r _
kill -s TERM -- "-$1"
for _ in 1 2 3; do kill -s 0 -- "-$1" || break; sleep 1; done
kill -s KILL -- "-$1"
rm -rf -- "$2" || { sleep 1; rm -rf -- "$2"; }`

// watch ends the browser with the process group pgid and removes its folder dir when the daemon is killed: Chrome does not always end when the pipe to the daemon breaks. The returned function ends the watch.
func watch(pgid int, dir string) (func(), error) {
	ours, theirs, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/sh", "-c", clearUp, "sh", strconv.Itoa(pgid), dir)
	cmd.Stdin = ours
	// What a terminal or a service manager sends to the daemon's group is not for it.
	procgroup.Isolate(cmd)
	err = cmd.Start()
	_ = ours.Close()
	if err != nil {
		_ = theirs.Close()
		return nil, err
	}
	return func() {
		procgroup.Kill(cmd)
		_ = cmd.Wait()
		_ = theirs.Close()
	}, nil
}
