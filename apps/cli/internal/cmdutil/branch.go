package cmdutil

import (
	"errors"
	"strings"

	"github.com/spf13/pflag"
)

// CheckBranch refuses a branch name that begins with a hyphen. It is an option, most often one that followed a flag whose value was forgotten, and git would take it for one of its own.
func CheckBranch(name string) error {
	if strings.HasPrefix(strings.TrimSpace(name), "-") {
		return errors.New(`the name of a branch cannot begin with "-"`)
	}
	return nil
}

type branchFlag string

// BranchVar is StringVar for a flag that names a branch, which CheckBranch looks at.
func BranchVar(f *pflag.FlagSet, p *string, name, usage string) { f.Var((*branchFlag)(p), name, usage) }

func (v *branchFlag) String() string { return string(*v) }
func (v *branchFlag) Type() string   { return "string" }
func (v *branchFlag) Set(s string) error {
	if err := CheckBranch(s); err != nil {
		return err
	}
	*v = branchFlag(s)
	return nil
}
