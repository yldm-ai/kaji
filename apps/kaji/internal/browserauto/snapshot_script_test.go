package browserauto

import (
	"os/exec"
	"strings"
	"testing"
)

// inputPage is as much of a page as SnapshotScript reads, with inputs that have no name but what they hold.
const inputPage = `
class Element {
  constructor(tag, attrs, value) { this.tagName = tag.toUpperCase(); this.nodeType = 1; this.attrs = attrs; this.type = attrs.type || 'text'; this.value = value; this.childNodes = []; this.textContent = ''; this.isConnected = true; }
  getAttribute(name) { return name in this.attrs ? this.attrs[name] : null; }
  hasAttribute(name) { return name in this.attrs; }
  getBoundingClientRect() { return { width: 10, height: 10 }; }
  closest() { return null; }
  matches() { return false; }
}
const window = { getComputedStyle: () => ({ display: 'block', visibility: 'visible', opacity: '1' }) };
const HTMLElement = Element, Node = { TEXT_NODE: 3 }, location = { href: 'https://example.com/' };
const document = { title: 'Sign in', getElementById: () => null, querySelector: () => null, body: { childNodes: [new Element('input', { type: 'text' }, 'someone'), new Element('input', { type: 'password' }, 'typed text')] } };
`

// A password field without a label is listed without what was typed into it, and other fields still go by what they hold.
func TestSnapshotNamesNoPasswordFieldByItsText(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node runs the script")
	}
	cmd := exec.Command(node, "-")
	cmd.Stdin = strings.NewReader(inputPage + "process.stdout.write(JSON.stringify(" + SnapshotScript + "));")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	snap, err := ParseSnapshot(string(out))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "typed text") {
		t.Fatalf("the snapshot holds what was typed:\n%s", snap.Text)
	}
	if !strings.Contains(snap.Text, `textbox "someone"`) || len(snap.Refs) != 2 {
		t.Fatalf("the snapshot is\n%s", snap.Text)
	}
}
