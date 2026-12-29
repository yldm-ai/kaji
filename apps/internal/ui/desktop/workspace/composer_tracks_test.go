//go:build !js

package workspace

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskIconFollowsTheTask(t *testing.T) {
	var todos *core.Signal[[]protocol.TodoItem]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.DesktopTheme(""))
		todos = core.NewSignalFunc(cx, []protocol.TodoItem{{ID: "1", Content: "Run the tests", Status: "pending"}}, nil)
		return taskListPanel(cx, todos.Get)
	})
	icon := func() any {
		t.Helper()
		var ops any
		var walk func(v *nsgotest.View)
		walk = func(v *nsgotest.View) {
			if v.Drawing != nil {
				ops = v.Ops
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(app.Find("id:track-panel-tasks"))
		if ops == nil {
			t.Fatal("the task has no icon")
		}
		return ops
	}
	// Both are drawn in the same color, so only the glyph can differ.
	before := icon()
	app.Post(func() {
		todos.Set([]protocol.TodoItem{{ID: "1", Content: "Run the tests", Status: "completed"}})
	})
	app.Settle()
	if reflect.DeepEqual(before, icon()) {
		t.Fatal("a completed task still shows the icon of one not started")
	}
}

// A hundred tasks scroll in their panel, up to the last one, and take no more room than the panels beside it.
func TestManyTasksScrollInTheirPanel(t *testing.T) {
	var many []protocol.TodoItem
	for i := range 100 {
		many = append(many, protocol.TodoItem{ID: fmt.Sprint(i), Content: fmt.Sprintf("Task %d", i), Status: "pending"})
	}
	var todos *core.Signal[[]protocol.TodoItem]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.DesktopTheme(""))
		todos = core.NewSignalFunc(cx, many[:3], nil)
		return core.View{Children: []core.Node{taskListPanel(cx, todos.Get)}}
	}, nsgotest.Size(600, 800))
	height := func() core.Points { return app.Find("id:track-panel-tasks").WindowFrame().Size.Height }
	if few := height(); few > 120 {
		t.Fatalf("three tasks take %v points", few)
	}
	app.Post(func() { todos.Set(many) })
	app.Settle()
	if all := height(); all > 280 {
		t.Fatalf("a hundred tasks take %v points", all)
	}
	app.ScrollIntoView(`text:"Task 99"`)
	app.Settle()
	last, panel := app.Find(`text:"Task 99"`).WindowFrame(), app.Find("id:track-panel-tasks").WindowFrame()
	if last.Origin.Y+last.Size.Height > panel.Origin.Y+panel.Size.Height+1 {
		t.Fatalf("the last task ends at %v, below the panel at %v", last, panel)
	}
}

// An agent that drops all its tasks sends an empty list, which takes the place of the one before.
func TestDroppedTasksAreGone(t *testing.T) {
	list := func(sequence int64, todos ...protocol.TodoItem) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: sequence, Item: protocol.TimelineItem{Type: protocol.TimelineTodo, Todos: todos}}
	}
	rows := []protocol.TimelineRow{list(1, protocol.TodoItem{ID: "1", Content: "Run the tests", Status: "pending"}), list(2)}
	if got := latestTodos(rows); len(got) != 0 {
		t.Errorf("%d tasks are left", len(got))
	}
	if got := latestTodos(rows[:1]); len(got) != 1 {
		t.Errorf("%d tasks before that", len(got))
	}
}
