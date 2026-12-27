package server

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// announcedName is the name of System Settings > General > Sharing, under which the computer is found as name.local. Its host name can be another one, as routers hand those out.
func announcedName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "LocalHostName").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
