//go:build darwin || linux

package office

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/xuri/excelize/v2"
)

const (
	formulaSampleEnv = "KAJI_TEST_FORMULA_SAMPLE"
	formulaMemory    = 512 << 20
	formulaDeadline  = 30 * time.Second
)

// formulaSample is what TestFormulaSample does in a process of its own.
type formulaSample struct {
	// Way is what calculates: load, edited (a load with an edit, as before saving) or reading. With memory the process takes Megabytes instead.
	Way       string
	Megabytes int
	// Cells are texts, numbers and, after "=", formulas. The result of the one in D1 counts.
	Cells map[string]any
}

type formulaOutcome struct {
	Shown string
	Took  time.Duration
}

// inLimits runs the sample in a process that the system refuses more than formulaMemory and that is killed after formulaDeadline. Nothing less is safe: a calculation cannot be interrupted, and a program that runs out of memory cannot recover.
func inLimits(t *testing.T, s formulaSample) (out formulaOutcome, err error) {
	t.Helper()
	sample, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), formulaDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFormulaSample$")
	// The stacks of threads count as memory too, so there are few.
	cmd.Env = append(os.Environ(), formulaSampleEnv+"="+string(sample), "GOMAXPROCS=2")
	printed, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return out, fmt.Errorf("killed after %v", formulaDeadline)
	}
	if err != nil {
		// The start names the reason; what follows a crash are the stacks.
		return out, fmt.Errorf("%w: %.300s", err, printed)
	}
	for line := range strings.Lines(string(printed)) {
		if text, ok := strings.CutPrefix(line, "outcome "); ok {
			return out, json.Unmarshal([]byte(text), &out)
		}
	}
	return out, fmt.Errorf("no outcome: %s", printed)
}

// TestFormulaSample is no test of its own: inLimits runs it in a process with limits.
func TestFormulaSample(t *testing.T) {
	text := os.Getenv(formulaSampleEnv)
	if text == "" {
		t.Skip("inLimits runs it")
	}
	var s formulaSample
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatal(err)
	}
	f := excelize.NewFile()
	for cell, v := range s.Cells {
		var err error
		if text, _ := v.(string); strings.HasPrefix(text, "=") {
			err = f.SetCellFormula("Sheet1", cell, text[1:])
		} else {
			err = f.SetCellValue("Sheet1", cell, v)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()

	limitMemory(t)
	var out formulaOutcome
	began := time.Now()
	switch s.Way {
	case "memory":
		kept := make([][]byte, s.Megabytes)
		for i := range kept {
			kept[i] = bytes.Repeat([]byte{1}, 1<<20)
		}
		out.Shown = fmt.Sprint(len(kept))
	case "load", "edited":
		var edits Edits
		if s.Way == "edited" {
			edits = Edits{"Sheet1!F9": "note"}
		}
		doc := load(t, "a.xlsx", data, edits)
		out.Took = time.Since(began)
		out.Shown = doc.Sheets[0].Rows[0][3]
	case "reading":
		read, err := Reading(t.Context(), "a.xlsx", data, nil)
		if err != nil {
			t.Fatal(err)
		}
		out.Took = time.Since(began)
		out.Shown = results(t, read, "Sheet1!D1")[0]
	default:
		t.Fatalf("no way %q", s.Way)
	}
	if len(out.Shown) > 100 {
		out.Shown = fmt.Sprintf("a text of %d bytes", len(out.Shown))
	}
	line, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("\noutcome %s\n", line)
}

// limitMemory refuses this process more than formulaMemory from now on. The limit counts address space from what is in use, which on macOS is hundreds of gigabytes before a program does anything: a limit below that is an error there.
func limitMemory(t *testing.T) {
	t.Helper()
	p, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	used, err := p.MemoryInfo()
	if err != nil {
		t.Fatal(err)
	}
	limit := syscall.Rlimit{Cur: used.VMS + formulaMemory, Max: used.VMS + formulaMemory}
	if err := syscall.Setrlimit(syscall.RLIMIT_AS, &limit); err != nil {
		t.Fatal(err)
	}
}

// Without this the other tests here would prove nothing, and could take the computer with them.
func TestFormulaMemoryLimitHolds(t *testing.T) {
	if _, err := inLimits(t, formulaSample{Way: "memory", Megabytes: formulaMemory >> 22}); err != nil {
		t.Errorf("a quarter of the limit: %v", err)
	}
	if out, err := inLimits(t, formulaSample{Way: "memory", Megabytes: formulaMemory >> 19}); err == nil {
		t.Errorf("a process took %s MB, twice its limit", out.Shown)
	} else if !strings.Contains(err.Error(), "out of memory") {
		t.Errorf("twice the limit: %v", err)
	}
}

// Formulas without a saved result are calculated when a workbook opens, and the time limit applies only between two of them. Each of these once hung the app, took all its memory or kept the workbook from opening: GHSA-qf2q-rc6x-4rhh, GHSA-696p-p8vv-3jjf, GHSA-3gf9-fm9h-4f37 and GHSA-9fc3-xhx7-xwxh of excelize.
func TestFormulasThatAskForTooMuch(t *testing.T) {
	formula := func(f string) map[string]any { return map[string]any{"D1": f} }
	// Every row holds the one above it twice, so comparing the last one takes twice as long with each row.
	nested := map[string]any{"A1": 1, "B1": 1, "D1": "=XLOOKUP(A34:B34,A34:B34,A34:B34)"}
	for row := 2; row <= 34; row++ {
		above := fmt.Sprintf("=A%d:B%d", row-1, row-1)
		nested[fmt.Sprintf("A%d", row)], nested[fmt.Sprintf("B%d", row)] = above, above
	}
	for _, test := range []struct {
		name  string
		cells map[string]any
		want  string
	}{
		{"nested ranges", nested, "1"},
		{"REPT", formula(`=REPT("x",400000000)`), "#VALUE!"},
		{"BASE", formula(`=BASE(1,2,"800000000")`), "#NUM!"},
		{"SUBSTITUTE", formula(`=SUBSTITUTE(REPT("x",30000),"x",REPT("y",30000))`), "#VALUE!"},
		{"MUNIT", formula(`=MUNIT(20000)`), "#VALUE!"},
		{"MUNIT beyond a slice", formula(`=MUNIT(1E+18)`), "#VALUE!"},
		{"QUARTILE of empty cells", formula(`=QUARTILE(A1:A3,1)`), "#NUM!"},
		{"PERCENTILE of texts", map[string]any{"A1": "a", "A2": "b", "D1": "=PERCENTILE(A1:A2,0)"}, "#NUM!"},
		{"PERCENTRANK of empty cells", formula(`=PERCENTRANK(A1:A3,1)`), "#N/A"},
	} {
		for _, way := range []string{"load", "edited", "reading"} {
			t.Run(test.name+"/"+way, func(t *testing.T) {
				out, err := inLimits(t, formulaSample{Way: way, Cells: test.cells})
				if err != nil {
					t.Fatal(err)
				}
				if out.Shown != test.want {
					t.Errorf("shows %q, want %q", out.Shown, test.want)
				}
				if out.Took > calculationTime {
					t.Errorf("took %v", out.Took)
				}
			})
		}
	}
}
