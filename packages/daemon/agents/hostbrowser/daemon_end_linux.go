package hostbrowser

import (
	"os/exec"
	"syscall"
)

// endWithDaemon has the kernel end the browser when the daemon is killed. chromedp starts it from a thread that lives as long as the browser, as this needs.
func endWithDaemon(cmd *exec.Cmd) { cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL }
