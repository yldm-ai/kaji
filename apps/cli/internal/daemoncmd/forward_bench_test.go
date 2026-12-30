//go:build !js

package daemoncmd

import (
	"io"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func benchForwardRoot() *cobra.Command {
	root := &cobra.Command{Use: "kaji"}
	root.PersistentFlags().String("home", "", "")
	root.PersistentFlags().Bool("json", false, "")
	group := func(name string, subs ...*cobra.Command) *cobra.Command {
		c := &cobra.Command{Use: name}
		c.AddCommand(subs...)
		return c
	}
	root.AddCommand(
		group("ls"),
		group("run"),
		group("_pty-worker"),
		group("daemon", group("run"), group("rehearse"), group("status"), group("service", group("install"))),
		group("rollout", group("apply"), group("status")),
	)
	return root
}

func TestPass19ForwardFlagFastPathParity(t *testing.T) {
	refBare := func(args []string) bool {
		fs := pflag.NewFlagSet("", pflag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.BoolP("help", "h", false, "")
		fs.String("home", "", "")
		return fs.Parse(args) == nil && fs.NArg() == 0 && !fs.Changed("help")
	}
	refHome := func(args []string) string {
		fs := pflag.NewFlagSet("", pflag.ContinueOnError)
		fs.ParseErrorsAllowlist.UnknownFlags = true
		fs.SetOutput(io.Discard)
		fs.BoolP("help", "h", false, "")
		home := fs.String("home", "", "")
		_ = fs.Parse(args)
		return *home
	}

	cases := [][]string{
		nil,
		{},
		{""},
		{"--"},
		{"-h"},
		{"--help"},
		{"--home", "/tmp/kaji"},
		{"--home=/tmp/kaji"},
		{"ls"},
		{"ls", "--json"},
		{"ls", "--home", "/tmp/kaji"},
		{"ls", "--unknown", "--home=/h", "-h"},
		{"plugin", "run", "x", "--", "--home", "/h"},
		{"daemon", "run"},
		{"--home", "/h", "--json", "daemon", "run"},
	}
	for _, args := range cases {
		if got, want := bare(args), refBare(args); got != want {
			t.Errorf("bare(%q) = %v, want %v", args, got, want)
		}
		if got, want := homeFlag(args), refHome(args); got != want {
			t.Errorf("homeFlag(%q) = %q, want %q", args, got, want)
		}
	}
}

func BenchmarkForwardsAndHomeFlag(b *testing.B) {
	root := benchForwardRoot()
	args := []string{"ls", "--json"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !forwards(root, args) || homeFlag(args) != "" {
			b.Fatal("unexpected")
		}
	}
}
