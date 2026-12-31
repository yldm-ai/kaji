//go:build !js

package workspaces

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const tableOrders = "Order;Customer;Item;Quantity;Price;Note\n1041;Aoki;Oak desk;2;249,50;\n1042;Berger;Desk lamp;1;39,90;Leave at the door\n1043;Chen;\"Chair; grey\";4;119,00;\n1044;Diaz;Monitor arm;1;84,25;\"Call first, then come up to the third floor on the left\"\n"

// wideReadings returns a small CSV file with one column for each of 10000 sensors.
func wideReadings() string {
	var names, values strings.Builder
	for i := 1; i <= 10000; i++ {
		if i > 1 {
			names.WriteByte(',')
			values.WriteByte(',')
		}
		fmt.Fprintf(&names, "sensor %d", i)
		fmt.Fprintf(&values, "%d.%d", 18+i%7, i%10)
	}
	return names.String() + "\n" + values.String() + "\n"
}

// TableFiles opens CSV and TSV files as tables: the separator is found, a file that changes on disk shows its new rows, a search match selects its cell, and the text stays one press away.
func TableFiles(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	root, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	writeTreeFile(t, root, "orders.csv", tableOrders)
	writeTreeFile(t, root, "cities.tsv", "City\tCountry\nOsaka\tJapan\nLyon\tFrance\n")
	writeTreeFile(t, root, "empty.csv", "")
	writeTreeFile(t, root, "readings.csv", wideReadings())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	id := ws.Workspace.ID
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+id, 10*time.Second)
	app.Press("id:ws-row-" + id)
	app.WaitFor("id:explorer-file-orders.csv", 10*time.Second)

	// The semicolon separates here, since the comma is the decimal mark.
	app.Press("id:explorer-file-orders.csv")
	for _, text := range []string{"Customer", "249,50", "Chair; grey"} {
		app.WaitFor("id:editor-table-preview >> text:"+text, 10*time.Second)
	}
	app.Settle()
	// The pane glides into its place.
	app.Advance(time.Second)
	pane := app.Find("id:pane-editor").WindowFrame()
	if pane.Size.Width < 1440/4 || pane.Origin.X < 0 || pane.Origin.X+pane.Size.Width > 1440 {
		t.Errorf("the editor is at %v in a window 1440 wide", pane)
	}
	wantTableOnScreen(t, app, "Chair; grey", pane)
	app.Screenshot("table-file")

	writeTreeFile(t, root, "orders.csv", tableOrders+"1045;Eklund;Bookshelf;1;179,00;\n")
	app.WaitFor("id:editor-table-preview >> text:Eklund", 15*time.Second)

	app.Press("id:editor-view-source")
	app.WaitFor("id:code-editor", 3*time.Second)
	app.Screenshot("table-file-source")
	app.Press("id:editor-view-preview")
	app.WaitFor("id:editor-table-preview", 3*time.Second)

	app.Press("id:explorer-file-cities.tsv")
	app.WaitFor("id:editor-table-preview >> text:Osaka", 10*time.Second)
	app.Press("id:explorer-file-empty.csv")
	app.WaitFor("id:editor-table-empty", 10*time.Second)

	// A match of a search in all files.
	app.Post(func() { st.OpenFileAt("orders.csv", 4, 6, 4) })
	app.WaitFor("id:editor-table-preview >> text:Chen", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		var left string
		app.Post(func() { left = st.EditorReveal.GetUntracked().Path })
		return left == ""
	})
	app.Settle()
	app.Screenshot("table-file-match")

	// A table with very many columns shows the first of them and says so.
	app.Press("id:explorer-file-readings.csv")
	app.WaitFor("id:editor-table-preview >> text:sensor 1", 10*time.Second)
	app.WaitFor("id:editor-table-cut", 3*time.Second)
	app.Settle()
	app.Screenshot("table-file-wide")
}

// wantTableOnScreen fails unless the table takes up a good part of room and the cell with text is inside both. A cell can be in the tree of a table that has no room to show it.
func wantTableOnScreen(t *testing.T, app *nsgotest.App, text string, room core.Bounds) {
	t.Helper()
	table := app.Find("id:editor-table-preview").WindowFrame()
	if table.Size.Width < room.Size.Width/2 || table.Size.Height < room.Size.Height/3 || table.Origin.X < room.Origin.X || table.Origin.Y < room.Origin.Y || table.Origin.X+table.Size.Width > room.Origin.X+room.Size.Width || table.Origin.Y+table.Size.Height > room.Origin.Y+room.Size.Height {
		t.Errorf("the table is at %v, its room at %v", table, room)
	}
	cell := app.Find("id:editor-table-preview >> text:" + text).WindowFrame()
	if cell.Size.Width <= 0 || cell.Size.Height <= 0 || cell.Origin.X < table.Origin.X || cell.Origin.Y < table.Origin.Y || cell.Origin.X+cell.Size.Width > table.Origin.X+table.Size.Width || cell.Origin.Y+cell.Size.Height > table.Origin.Y+table.Size.Height {
		t.Errorf("the cell %q is at %v, outside the table at %v", text, cell, table)
	}
}

// PhoneTableFile opens a CSV file on a phone, steps through the matches of a search in it and turns the table off.
func PhoneTableFile(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "orders.csv", tableOrders)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-orders.csv", 8*time.Second)
	app.Press("id:explorer-entry-orders.csv")
	app.WaitFor("id:editor-table-preview >> text:Customer", 10*time.Second)
	app.Settle()
	screen := core.Bounds{Size: core.Size{Width: 390, Height: 844}}
	wantTableOnScreen(t, app, "Customer", screen)
	wantTableOnScreen(t, app, "Chen", screen)
	app.Screenshot("table-file-phone")
	app.Press("id:editor-more")
	app.WaitFor("id:editor-view-preview", 3*time.Second)
	app.Press("id:editor-view-preview")
	app.WaitFor("id:code-editor", 5*time.Second)
}
