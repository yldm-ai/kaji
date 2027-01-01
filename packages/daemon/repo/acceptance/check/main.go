// Command check fails unless the description of a pull request in $BODY has acceptance evidence for the commit $HEAD. The workflow acceptance.yml runs it, so that GitHub and Kaji ask for the same.
package main

import (
	"fmt"
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/repo/acceptance"
)

func main() {
	if err := acceptance.Check(os.Getenv("BODY"), os.Getenv("HEAD")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("The pull request shows that", os.Getenv("HEAD"), "was tried.")
}
