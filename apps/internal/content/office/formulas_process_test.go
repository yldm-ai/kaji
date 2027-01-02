//go:build (darwin && !ios) || (linux && !android) || windows

package office

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/xuri/excelize/v2"
)

// testAppEnv makes the test program an app that loads the workbook it reads.
const testAppEnv = "KAJI_TEST_WORKBOOK_APP"

func TestMain(m *testing.M) {
	if os.Getenv(formulasEnv) != "" {
		calcCell = calcOrMisbehave
	}
	if AnswerFormulas() {
		return
	}
	if os.Getenv(testAppEnv) != "" {
		var data bytes.Buffer
		if _, err := data.ReadFrom(os.Stdin); err != nil {
			panic(err)
		}
		_, _ = Load("a.xlsx", data.Bytes(), nil)
		return
	}
	os.Exit(m.Run())
}

// calcOrMisbehave calculates like excelize, except for B2 of a workbook that says in A2 what goes wrong there.
func calcOrMisbehave(f *excelize.File, sheet, cell string, opts ...excelize.Options) (string, error) {
	if way, err := f.GetCellValue(sheet, "A2"); err == nil && cell == "B2" {
		switch way {
		case "hangs":
			for {
			}
		case "takes memory":
			var kept [][]byte
			for range 2 * processMemory >> 26 {
				kept = append(kept, make([]byte, 1<<26))
			}
			return fmt.Sprintf("took %d MB", len(kept)<<6), nil
		case "crashes":
			panic("a formula crashed")
		case "ends":
			os.Exit(0)
		case "writes no result":
			_, _ = os.Stdout.WriteString("2\n")
		case "writes without end":
			for {
				_, _ = os.Stdout.Write(bytes.Repeat([]byte("x"), 1<<16))
			}
		case "gives too much":
			return strings.Repeat("x", maxResult), nil
		}
	}
	return (*excelize.File).CalcCellValue(f, sheet, cell, opts...)
}

// strained is a workbook with formulas in B1, B2 and B3, of which B2 misbehaves in the given way.
func strained(t *testing.T, way string) []byte {
	t.Helper()
	f := excelize.NewFile()
	for cell, v := range map[string]any{"A1": 1, "A2": way, "A3": 3} {
		if err := f.SetCellValue("Sheet1", cell, v); err != nil {
			t.Fatal(err)
		}
	}
	for cell, formula := range map[string]string{"B1": "A1*2", "B2": "LEN(A2)", "B3": "A3*2"} {
		if err := f.SetCellFormula("Sheet1", cell, formula); err != nil {
			t.Fatal(err)
		}
	}
	out, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// shows returns what B1, B2 and B3 show in each way to open data. It fails when one takes much longer than calculationTime.
func shows(t *testing.T, data []byte) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for way, open := range map[string]func() []string{
		"load": func() []string { return column(load(t, "a.xlsx", data, nil)) },
		"edited": func() []string {
			return column(load(t, "a.xlsx", data, Edits{"Sheet1!D9": "note"}))
		},
		"reading": func() []string {
			read, err := Reading(t.Context(), "a.xlsx", data, nil)
			if err != nil {
				t.Fatal(err)
			}
			return results(t, read, "Sheet1!B1", "Sheet1!B2", "Sheet1!B3")
		},
	} {
		began := time.Now()
		out[way] = open()
		// The machine that runs the tests may be busy.
		if took := time.Since(began); took > calculationTime+5*time.Second {
			t.Errorf("%s took %v", way, took)
		}
	}
	return out
}

func column(d *Document) []string {
	rows := d.Sheets[0].Rows
	return []string{rows[0][1], rows[1][1], rows[2][1]}
}

// Whatever a formula does, the workbook opens in time, the results that there were before it show, and the others show as formulas.
func TestFormulasThatMisbehave(t *testing.T) {
	t.Run("ways", func(t *testing.T) {
		for way, after := range map[string]string{
			"hangs": "=A3*2", "takes memory": "=A3*2", "crashes": "=A3*2", "ends": "=A3*2", "writes no result": "=A3*2", "writes without end": "=A3*2",
			// This costs only its own result.
			"gives too much": "6",
		} {
			t.Run(way, func(t *testing.T) {
				t.Parallel()
				data := strained(t, way)
				for opened, got := range shows(t, data) {
					if opened == "reading" {
						// It takes the formulas in any order, so the one that misbehaves can come first.
						if got[1] != "=LEN(A2)" || got[0] != "2" && got[0] != "=A1*2" || got[2] != "6" && got[2] != "=A3*2" {
							t.Errorf("%s shows %q", opened, got)
						}
					} else if want := []string{"2", "=LEN(A2)", after}; !reflect.DeepEqual(got, want) {
						t.Errorf("%s shows %q, want %q", opened, got, want)
					}
				}
			})
		}
	})
	if left := children(t, int32(os.Getpid())); len(left) > 0 {
		t.Errorf("%d processes are left", len(left))
	}
}

// Without a process to calculate in, formulas show as they are. They are not calculated here instead.
func TestFormulasWithoutAProcess(t *testing.T) {
	data := strained(t, "text")
	want := []string{"2", "4", "6"}
	for opened, got := range shows(t, data) {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s shows %q, want %q", opened, got, want)
		}
	}
	was := program
	t.Cleanup(func() { program = was })
	other := t.TempDir() + "/other"
	if err := os.WriteFile(other, []byte("no program"), 0o700); err != nil {
		t.Fatal(err)
	}
	want = []string{"=A1*2", "=LEN(A2)", "=A3*2"}
	for name, change := range map[string]func(){
		"the program does not call AnswerFormulas": func() { program.path, program.info = "", nil },
		"its file is gone":                         func() { program.path += " gone" },
		"its file was replaced":                    func() { program.info = fileInfo(other) },
		"its file does not start":                  func() { program.path, program.info = other, fileInfo(other) },
	} {
		t.Run(name, func(t *testing.T) {
			program = was
			change()
			for opened, got := range shows(t, data) {
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s shows %q, want %q", opened, got, want)
				}
			}
		})
	}
}

// The process that calculates must not outlive an app that was ended in the middle of it.
func TestFormulasEndWithTheApp(t *testing.T) {
	app := exec.Command(os.Args[0])
	app.Env = append(os.Environ(), testAppEnv+"=1")
	app.Stdin = bytes.NewReader(strained(t, "hangs"))
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	var started []*process.Process
	for range 400 {
		if started = children(t, int32(app.Process.Pid)); len(started) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := app.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = app.Wait()
	if len(started) != 1 {
		t.Fatalf("the app started %d processes", len(started))
	}
	for range 400 {
		if running, err := started[0].IsRunning(); err == nil && !running {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = started[0].Kill()
	t.Error("it still runs")
}

func children(t *testing.T, pid int32) []*process.Process {
	t.Helper()
	all, err := process.Processes()
	if err != nil {
		t.Fatal(err)
	}
	var out []*process.Process
	for _, p := range all {
		if parent, err := p.Ppid(); err == nil && parent == pid {
			out = append(out, p)
		}
	}
	return out
}

func TestResultsAreChecked(t *testing.T) {
	for name, test := range map[string]struct {
		written string
		want    []string
		done    int
		fails   bool
	}{
		"all":                 {"\"1\"\n\n\"a\\nb\\xff\"\n", []string{"1", "-", "a\nb\xff"}, 3, false},
		"more than asked for": {"\"1\"\n\"2\"\n\"3\"\n\"4\"\n", []string{"1", "2", "3"}, 3, false},
		"fewer":               {"\"1\"\n", []string{"1", "-", "-"}, 1, false},
		"no quotes":           {"\"1\"\n2\n\"3\"\n", []string{"1", "-", "-"}, 1, true},
		"other quotes":        {"\"1\"\n`2`\n\"3\"\n", []string{"1", "-", "-"}, 1, true},
		"cut off":             {"\"1\"\n\"2", []string{"1", "-", "-"}, 1, true},
		"a result too large":  {"\"1\"\n\"" + strings.Repeat("x", maxResult) + "\"\n", []string{"1", "-", "-"}, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			got := []string{"-", "-", "-"}
			done, err := readResults(strings.NewReader(test.written), 3, func(i int, text string) { got[i] = text })
			if !reflect.DeepEqual(got, test.want) || done != test.done || (err != nil) != test.fails {
				t.Errorf("read %.50q of %d, %v", got, done, err)
			}
		})
	}
	many := strings.Repeat("\""+strings.Repeat("x", maxResult/2)+"\"\n", 200)
	if done, err := readResults(strings.NewReader(many), 200, func(int, string) {}); err == nil || done >= 200 {
		t.Errorf("read %d results of half a megabyte each, %v", done, err)
	}
}

// Results from the process are those that excelize gives here, to the byte: in number formats, across sheets, with edits, as errors and unformatted.
func TestFormulasMatchExcelize(t *testing.T) {
	f := excelize.NewFile()
	if _, err := f.NewSheet("My data"); err != nil {
		t.Fatal(err)
	}
	set := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for cell, v := range map[string]any{"A1": 1, "A2": -2.5, "A3": 1234567.891, "A4": "text", "A5": true, "A6": time.Date(2026, 12, 2, 13, 30, 0, 0, time.UTC), "A7": "ü 漢字 \U0001f600", "A8": 0} {
		set(f.SetCellValue("My data", cell, v))
	}
	formulas := []string{
		"A1+A2", "A3*1", "A1/3", "A1/0", "A4&\" \"&A7", "A5", "NOT(A5)", "A6+1", "SUM(A1:A3)", "AVERAGE(A1:A3)", "LEFT(A7,1)", "UPPER(A4)", "CHAR(200)", "VLOOKUP(99,A1:A3,1,FALSE)", "NOSUCH(A1)", "SQRT(-1)", "A1*", "TEXT(A3,\"#,##0.00\")", "IF(A1>0,\"yes\",\"no\")", "REPT(\"ab\",3)", "\"line\"&CHAR(10)&\"two\"", "\"\"", "A8", "10^20", "1/3*10^-9", "B1+1", "C26*2", "DATE(2026,1,2)", "SUM('My data'!A1:A3)", "Sheet1!B1",
	}
	formats := []string{"", "0.00", "#,##0.00;[Red](#,##0.00);\"-\"", "0%", "yyyy-mm-dd", "[h]:mm:ss", "0.00E+00", "@", "\"n: \"0"}
	for i, format := range formats {
		style := 0
		if format != "" {
			var err error
			style, err = f.NewStyle(&excelize.Style{CustomNumFmt: &format})
			set(err)
		}
		for r, formula := range formulas {
			cell, err := excelize.CoordinatesToCellName(i+2, r+1)
			set(err)
			for _, sheet := range []string{"My data", "Sheet1"} {
				set(f.SetCellFormula(sheet, cell, formula))
				set(f.SetCellStyle(sheet, cell, cell, style))
			}
		}
	}
	buf, err := f.WriteToBuffer()
	set(err)
	data := buf.Bytes()
	edits := Edits{"My data!A1": "7", "My data!B2": "=A1&\"!\"", "Sheet1!A1": "3%", "Sheet1!A4": "'5"}
	for _, e := range []Edits{nil, edits} {
		t.Run(fmt.Sprintf("%d edits", len(e)), func(t *testing.T) {
			shown := load(t, "a.xlsx", data, e)
			here, err := openWorkbook(data, e)
			set(err)
			results := 0
			for i, name := range here.file.GetSheetList() {
				want := here.sheet(t.Context(), name)
				if !reflect.DeepEqual(shown.Sheets[i].Rows, want.Rows) {
					t.Errorf("%s shows\n%q, want\n%q", name, shown.Sheets[i].Rows, want.Rows)
				}
				for _, row := range want.Rows {
					for _, text := range row {
						if !strings.HasPrefix(text, "=") {
							results++
						}
					}
				}
			}
			if results < 2*len(formats)*len(formulas)*3/4 {
				t.Errorf("only %d cells have results", results)
			}
			var cells []cellRef
			for _, name := range here.file.GetSheetList() {
				for cell := range here.formulas(name) {
					cells = append(cells, cellRef{name, cell})
				}
			}
			got := map[int]string{}
			here.calculate(t.Context(), cells, true, func(i int, text string) { got[i] = text })
			for i, c := range cells {
				want, ok := formulaResult(here.file, c, true)
				if text, calculated := got[i]; calculated != ok || ok && text != want {
					t.Errorf("%v unformatted is %q (%v), want %q (%v)", c, text, calculated, want, ok)
				}
			}
		})
	}
}
