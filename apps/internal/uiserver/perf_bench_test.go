//go:build darwin && !ios

package uiserver

import (
	"strconv"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

func benchWindow(b *testing.B) int {
	b.Helper()
	made := make(chan int)
	var window objc.ID
	onMain(func() {
		window = objc.ID(objc.GetClass("NSWindow")).Send(sel("alloc")).Send(sel("initWithContentRect:styleMask:backing:defer:"), rect{100, 100, 800, 600}, uint(1), uint(2), false)
		window.Send(sel("setReleasedWhenClosed:"), false)
		window.Send(sel("setTitle:"), nsString("Benchmark Window"))
		view := func(class string, frame rect) objc.ID {
			return objc.ID(objc.GetClass(class)).Send(sel("alloc")).Send(sel("initWithFrame:"), frame)
		}
		root := view("NSView", rect{0, 0, 800, 600})
		for row := range 10 {
			group := view("NSView", rect{10, float64(row * 55), 760, 50})
			btn := view("NSButton", rect{10, 10, 120, 30})
			btn.Send(sel("setTitle:"), nsString("Action "+strconv.Itoa(row)))
			btn.Send(sel("setAccessibilityIdentifier:"), nsString("btn-"+strconv.Itoa(row)))
			group.Send(sel("addSubview:"), btn)

			tf := view("NSTextField", rect{140, 12, 200, 26})
			tf.Send(sel("setStringValue:"), nsString("field value "+strconv.Itoa(row)))
			group.Send(sel("addSubview:"), tf)

			custom := view("KajiTreeTestControl", rect{360, 10, 80, 30})
			custom.Send(sel("setAccessibilityElement:"), true)
			custom.Send(sel("setAccessibilityRole:"), nsString("AXCheckBox"))
			custom.Send(sel("setAccessibilityLabel:"), nsString("Toggle "+strconv.Itoa(row)))
			custom.Send(sel("setAccessibilityIdentifier:"), nsString("toggle-"+strconv.Itoa(row)))
			custom.Send(sel("setAccessibilityEnabled:"), true)
			group.Send(sel("addSubview:"), custom)

			root.Send(sel("addSubview:"), group)
		}
		window.Send(sel("contentView")).Send(sel("addSubview:"), root)
		made <- objc.Send[int](window, sel("windowNumber"))
	})
	b.Cleanup(func() {
		done := make(chan struct{})
		onMain(func() {
			window.Send(sel("release"))
			close(done)
		})
		<-done
	})
	return <-made
}

func BenchmarkCommandLine(b *testing.B) {
	c := uilink.Command{
		Window: 42,
		Op:     "click",
		Flags:  []string{"--count=2", "--button=left", "--modifiers=Shift"},
		Args:   []string{"0.1.2", "--extra"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for range b.N {
		args, err := commandLine(c, 12345)
		if err != nil {
			b.Fatal(err)
		}
		sink = args
	}
	if len(sink) == 0 {
		b.Fatal("empty args")
	}
}

func BenchmarkReadTreeWithValues(b *testing.B) {
	number := benchWindow(b)
	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for range b.N {
		type res struct {
			n   int
			err error
		}
		ch := make(chan res, 1)
		onMain(func() {
			all, err := readTree(number, true)
			ch <- res{len(all), err}
		})
		r := <-ch
		if r.err != nil {
			b.Fatal(r.err)
		}
		count = r.n
	}
	if count == 0 {
		b.Fatal("empty tree")
	}
}

func BenchmarkReadTreeNoValues(b *testing.B) {
	number := benchWindow(b)
	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for range b.N {
		type res struct {
			n   int
			err error
		}
		ch := make(chan res, 1)
		onMain(func() {
			all, err := readTree(number, false)
			ch <- res{len(all), err}
		})
		r := <-ch
		if r.err != nil {
			b.Fatal(r.err)
		}
		count = r.n
	}
	if count == 0 {
		b.Fatal("empty tree")
	}
}
