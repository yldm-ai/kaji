//go:build !js && !ios && !android

package sshtunnel

import (
	"io"
	"os"
	"os/exec"
	"time"
)

// stderrDelay is how long the last words of an ssh that ended may take to be read.
const stderrDelay = time.Second

// sshCommand is an ssh process and the end of what it wrote to stderr. The ssh of a jump host and other proxy commands share that stderr and may outlive ssh by minutes, for example while they wait for an answer from a host that is off. exec.Cmd waits for all of them when it reads stderr itself.
type sshCommand struct {
	*exec.Cmd
	stderr limitedBuffer
	read   chan struct{}
	pipe   *os.File
}

func (c *sshCommand) Start() error {
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	c.Cmd.Stderr = pw
	err = c.Cmd.Start()
	_ = pw.Close()
	if err != nil {
		_ = pr.Close()
		return err
	}
	c.pipe, c.read = pr, make(chan struct{})
	go func() {
		defer close(c.read)
		_, _ = io.Copy(&c.stderr, pr)
	}()
	return nil
}

// Wait returns once ssh itself ended.
func (c *sshCommand) Wait() error {
	err := c.Cmd.Wait()
	late := time.NewTimer(stderrDelay)
	defer late.Stop()
	select {
	case <-c.read:
	case <-late.C:
	}
	_ = c.pipe.Close()
	return err
}

func (c *sshCommand) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}
