package office

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// repack returns the archive in data with its parts changed.
func repack(t testing.TB, data []byte, change func(name, content string) (string, string)) []byte {
	t.Helper()
	var parts []string
	for name, content := range unpack(t, data) {
		name, content = change(name, content)
		parts = append(parts, name, content)
	}
	return pack(t, parts...)
}

// A workbook names the part with its texts, and may give it any name.
func TestWorkbookTextsUnderAnotherName(t *testing.T) {
	usual := workbookFile(t)
	want := load(t, "a.xlsx", usual, nil).Sheets[0].Rows
	for _, part := range []string{"xl/SharedStrings.xml", "xl/texts/strings1.xml"} {
		data := repack(t, usual, func(name, content string) (string, string) {
			if name == usualStrings {
				return part, content
			}
			return name, strings.NewReplacer(`Target="sharedStrings.xml"`, `Target="/`+part+`"`, `"/`+usualStrings+`"`, `"/`+part+`"`).Replace(content)
		})
		d := load(t, "a.xlsx", data, nil)
		if got := d.Sheets[0].Rows; !slices.EqualFunc(got, want, slices.Equal) {
			t.Errorf("%s: rows = %q, not %q", part, got, want)
		}
		again := load(t, "a.xlsx", saved(t, load(t, "a.xlsx", data, Edits{d.Sheets[0].CellKey(1, 0): "changed"})), nil).Sheets[0]
		if again.Rows[0][0] != "Item" || again.Rows[1][0] != "changed" || again.Rows[2][0] != "b" {
			t.Errorf("%s: saved with an edit it reads %q", part, again.Rows)
		}
	}
}

// deck is a presentation of one slide with the shapes in tree.
func deck(t testing.TB, tree string) []byte {
	const names = `xmlns:p="p" xmlns:a="a" xmlns:r="r" xmlns:mc="mc"`
	return pack(t,
		"_rels/.rels", relsHead+`<Relationship Id="rId1" Type="`+relType+`officeDocument" Target="ppt/presentation.xml"/></Relationships>`,
		"ppt/_rels/presentation.xml.rels", relsHead+`<Relationship Id="s1" Type="`+relType+`slide" Target="slides/slide1.xml"/></Relationships>`,
		"ppt/presentation.xml", `<p:presentation `+names+`><p:sldIdLst><p:sldId id="256" r:id="s1"/></p:sldIdLst></p:presentation>`,
		"ppt/slides/slide1.xml", `<p:sld `+names+`><p:cSld><p:spTree>`+tree+`</p:spTree></p:cSld></p:sld>`)
}

func box(text string) string {
	return `<p:sp><p:nvSpPr><p:cNvPr id="1" name="Box" descr="A chart&#10;&#10;made by hand"/></p:nvSpPr><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp>`
}

// A shape may come in several versions, of which a program takes the first it knows. An edit goes to the paragraph it was made in.
func TestSlideWithSeveralVersionsOfAShape(t *testing.T) {
	data := deck(t, `<mc:AlternateContent><mc:Choice Requires="a">`+box("new")+`</mc:Choice><mc:Choice Requires="b">`+box("newer")+`</mc:Choice><mc:Fallback>`+box("old")+`</mc:Fallback></mc:AlternateContent>`+box("after")+box("last"))
	read := func(data []byte) (texts, keys []string) {
		for _, b := range load(t, "a.pptx", data, nil).Blocks {
			if b.Paragraph != nil {
				texts, keys = append(texts, b.Paragraph.Text()), append(keys, b.Paragraph.Key)
			}
		}
		return texts, keys
	}
	texts, keys := read(data)
	if !slices.Equal(texts, []string{"new", "after", "last"}) {
		t.Fatalf("texts = %q", texts)
	}
	if texts, _ = read(saved(t, load(t, "a.pptx", data, Edits{keys[1]: "changed"}))); !slices.Equal(texts, []string{"new", "changed", "last"}) {
		t.Errorf("after the edit: %q", texts)
	}
}

func TestSavingKeepsLineBreaksOfDescriptions(t *testing.T) {
	data := deck(t, box("text"))
	out := unpack(t, saved(t, load(t, "a.pptx", data, Edits{"ppt/slides/slide1.xml#0": "changed"})))["ppt/slides/slide1.xml"]
	if !strings.Contains(out, "changed") || !strings.Contains(out, `descr="A chart&#xA;&#xA;made by hand"`) {
		t.Errorf("saved = %s", out)
	}
}

// A damaged part must not open as if it were whole, however long it is: an edit would save the rest as the document.
func TestDamagedPartsDoNotOpen(t *testing.T) {
	for name, text := range map[string]string{"short": "word", "long": strings.Repeat("word ", 1<<20)} {
		good := docx(t, `<w:p><w:r><w:t>`+text+`</w:t></w:r></w:p>`)
		// The entry of the part in the archive's directory has the checksum and the length.
		entry := bytes.LastIndex(good, []byte("word/document.xml")) - 46
		wrongSum, tooShort := bytes.Clone(good), bytes.Clone(good)
		wrongSum[entry+16] ^= 0xff
		length := tooShort[entry+24:]
		binary.LittleEndian.PutUint32(length, binary.LittleEndian.Uint32(length)-1)
		for damage, data := range map[string][]byte{"checksum": wrongSum, "length": tooShort} {
			for _, edits := range []Edits{nil, {"word/document.xml#0": "changed"}} {
				if _, err := Load("a.docx", data, edits); err == nil {
					t.Errorf("a %s part with a wrong %s opened, edits %v", name, damage, edits)
				}
			}
		}
	}
}

// A workbook has readers of its own, and excelize takes what it gets of a damaged part.
func TestDamagedWorkbooksDoNotOpen(t *testing.T) {
	good := workbookFile(t)
	for _, part := range []string{"xl/workbook.xml", "xl/worksheets/sheet1.xml", "xl/sharedStrings.xml", "xl/styles.xml", "docProps/core.xml"} {
		entry := bytes.LastIndex(good, []byte(part)) - 46
		wrongSum := bytes.Clone(good)
		wrongSum[entry+16] ^= 0xff
		cut := repack(t, good, func(name, content string) (string, string) {
			if name == part {
				content = content[:len(content)*2/3]
			}
			return name, content
		})
		for damage, data := range map[string][]byte{"with a wrong checksum": wrongSum, "that ends early": cut} {
			d, err := Load("a.xlsx", data, nil)
			switch {
			case err != nil || part == "docProps/core.xml":
				// Nothing shows the properties.
			case damage == "that ends early" && part == "xl/styles.xml":
				// The texts are all there.
			case damage == "that ends early" && d.Sheets[0].Err != nil && len(d.Sheets[0].Rows) == 0:
				// The other sheets open.
			default:
				t.Errorf("%s %s opened", part, damage)
			}
			if _, err := Load("a.xlsx", data, Edits{"Sheet1!Z9": "changed"}); err == nil && (part != "docProps/core.xml" || damage != "that ends early") {
				t.Errorf("%s %s could be edited", part, damage)
			}
		}
	}
}

// What cannot be read of a presentation is named in its place, however many slides are read at once and also while it is edited.
func TestDamagedSlidesAreNamed(t *testing.T) {
	const ns = `xmlns:p="p" xmlns:a="a" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	page := func(root, text string) string {
		return `<p:` + root + ` ` + ns + `><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="body"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:` + root + `>`
	}
	const slides, notes, links, slideLinks = "ppt/slides/slide1.xml", "ppt/notesSlides/notesSlide1.xml", "ppt/_rels/presentation.xml.rels", "ppt/slides/_rels/slide1.xml.rels"
	for _, count := range []int{2, 5} {
		var ids, rels strings.Builder
		parts := []string{
			"_rels/.rels", relsHead + `<Relationship Id="rId1" Type="` + relType + `officeDocument" Target="/ppt/presentation.xml"/></Relationships>`,
			slideLinks, relsHead + `<Relationship Id="n" Type="` + relType + `notesSlide" Target="../notesSlides/notesSlide1.xml"/></Relationships>`,
			notes, page("notes", "said"),
		}
		for i := 1; i <= count; i++ {
			fmt.Fprintf(&ids, `<p:sldId id="%d" r:id="rId%d"/>`, 255+i, i)
			fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%sslide" Target="slides/slide%d.xml"/>`, i, relType, i)
			parts = append(parts, fmt.Sprintf("ppt/slides/slide%d.xml", i), page("sld", "shown"))
		}
		parts = append(parts, "ppt/presentation.xml", `<p:presentation `+ns+`><p:sldIdLst>`+ids.String()+`</p:sldIdLst></p:presentation>`, links, relsHead+rels.String()+`</Relationships>`)
		for damaged, want := range map[string]string{
			"":         "slide shown notes said",
			slides:     "slide [slide]",
			notes:      "slide shown notes [object]",
			links:      "slide [slide]",
			slideLinks: "slide shown [object]",
		} {
			data := repack(t, pack(t, parts...), func(name, content string) (string, string) {
				if name == damaged {
					content = content[:len(content)/2] + "\x00" + content[len(content)/2:]
				}
				return name, content
			})
			for _, edits := range []Edits{nil, {"ppt/slides/slide2.xml#0": "shown"}} {
				numbers, first := 0, []string{}
				for _, b := range load(t, "a.pptx", data, edits).Blocks {
					if b.Slide > 0 {
						numbers++
					}
					if numbers != 1 {
						continue
					}
					switch {
					case b.Slide > 0:
						first = append(first, "slide")
					case b.Notes:
						first = append(first, "notes")
					case b.Paragraph != nil:
						first = append(first, b.Paragraph.Text())
					default:
						first = append(first, "["+b.Other+"]")
					}
				}
				if got := strings.Join(first, " "); numbers != count || got != want {
					t.Errorf("%d slides, damaged %q, edits %v: %d slides, the first %q, want %q", count, damaged, edits, numbers, got, want)
				}
			}
		}
	}
}

// The depth of nested elements has a limit, in every reader.
func TestDeeplyNestedElements(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(64 << 20))
	nest := func(tag string) string { return strings.Repeat("<"+tag+">", 1_000_000) }
	sheet := repack(t, workbookFile(t), func(name, content string) (string, string) {
		if name == "xl/worksheets/sheet1.xml" {
			content = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + nest("row")
		}
		return name, content
	})
	for name, file := range map[string]struct {
		data []byte
		key  string
	}{
		"a.docx": {docx(t, nest("w:sdt")), "word/document.xml#0"},
		"a.pptx": {deck(t, nest("p:grpSp")), "ppt/slides/slide1.xml#0"},
		"a.xlsx": {sheet, "Sheet1!A1"},
	} {
		for _, edits := range []Edits{nil, {file.key: "changed"}} {
			d, err := Load(name, file.data, edits)
			if err == nil && KindOf(name) != KindDocument {
				// The other slides and sheets still open.
				continue
			}
			if err == nil {
				t.Errorf("%s opened with %d blocks, edits %v", name, len(d.Blocks), edits)
			}
		}
	}
}

// A sheet spans every cell up to the last one of a row, and their number has a limit.
func TestCellsFarToTheRight(t *testing.T) {
	var rows strings.Builder
	for r := 1; r <= 1200; r++ {
		fmt.Fprintf(&rows, `<row r="%d"><c r="XFD%d"><v>1</v></c></row>`, r, r)
	}
	data := repack(t, workbookFile(t), func(name, content string) (string, string) {
		if name == "xl/worksheets/sheet1.xml" {
			content = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + rows.String() + `</sheetData></worksheet>`
		}
		return name, content
	})
	d := load(t, "a.xlsx", data, nil)
	if s := d.Sheets[0]; !errors.Is(s.Err, ErrTooLarge) || len(s.Rows) > 0 {
		t.Errorf("the sheet has %d rows, error %v", len(s.Rows), s.Err)
	}
	if _, err := Load("a.xlsx", data, Edits{"Sheet1!A1": "x"}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("an edit: %v", err)
	}
}

// Excel calls a workbook damaged when the header of a table and the name of its column differ.
func TestHeadersOfTables(t *testing.T) {
	f := excelize.NewFile()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.SetSheetRow("Sheet1", "A1", &[]any{"Item", "Cost [net]", "Count", "Total"}))
	must(f.SetSheetRow("Sheet1", "A2", &[]any{"tea", 2, 3}))
	must(f.SetSheetRow("Sheet1", "A3", &[]any{"milk", 1, 5}))
	must(f.AddTable("Sheet1", &excelize.Table{Range: "A1:D3", Name: "Costs"}))
	for _, cell := range []string{"D2", "D3"} {
		must(f.SetCellFormula("Sheet1", cell, "Costs[[#This Row],[Cost '[net']]]*Costs[[#This Row],[Count]]"))
	}
	must(f.SetCellFormula("Sheet1", "F1", `SUM(Costs[Cost '[net']])&"Costs[Count]"&SUM(MyCosts[Count])`))
	must(f.SetDefinedName(&excelize.DefinedName{Name: "all", RefersTo: "Costs[[Cost '[net']]:[Count]]"}))
	buf, err := f.WriteToBuffer()
	must(err)

	edit := func(edits Edits) (names []string, formulas map[string]string, sheet *Sheet, book string) {
		t.Helper()
		out := saved(t, load(t, "a.xlsx", buf.Bytes(), edits))
		parts := unpack(t, out)
		for _, part := range strings.Split(parts["xl/tables/table1.xml"], `name="`)[2:] {
			name, _, _ := strings.Cut(part, `"`)
			names = append(names, name)
		}
		d := load(t, "a.xlsx", out, nil)
		formulas = map[string]string{}
		for _, cell := range []string{"D2", "D3", "F1"} {
			formulas[cell] = d.Text("Sheet1!" + cell)
		}
		return names, formulas, d.Sheets[0], parts["xl/workbook.xml"]
	}

	names, formulas, sheet, book := edit(Edits{"Sheet1!B1": "Price #1", "Sheet1!A2": "coffee"})
	if !slices.Equal(names, []string{"Item", "Price #1", "Count", "Total"}) || sheet.Rows[0][1] != "Price #1" || sheet.Rows[1][0] != "coffee" {
		t.Errorf("columns = %q, cells = %q", names, sheet.Rows)
	}
	for cell, want := range map[string]string{
		"D2": "=Costs[[#This Row],[Price '#1]]*Costs[[#This Row],[Count]]",
		"D3": "=Costs[[#This Row],[Price '#1]]*Costs[[#This Row],[Count]]",
		"F1": `=SUM(Costs[Price '#1])&"Costs[Count]"&SUM(MyCosts[Count])`,
	} {
		if formulas[cell] != want {
			t.Errorf("%s = %s, not %s", cell, formulas[cell], want)
		}
	}
	if !strings.Contains(book, "Costs[[Price &#39;#1]:[Count]]") && !strings.Contains(book, "Costs[[Price '#1]:[Count]]") {
		t.Errorf("the defined name was left behind: %s", book)
	}

	// Two names change places, one is taken, one is a number and one is empty.
	names, formulas, sheet, _ = edit(Edits{"Sheet1!A1": "Count", "Sheet1!B1": "2026", "Sheet1!C1": "Item", "Sheet1!D1": ""})
	if want := []string{"Count", "2026", "Item", "Column4"}; !slices.Equal(names, want) || !slices.Equal(sheet.Rows[0][:4], want) {
		t.Errorf("columns = %q, headers = %q", names, sheet.Rows[0])
	}
	if want := "=Costs[[#This Row],[2026]]*Costs[[#This Row],[Item]]"; formulas["D2"] != want {
		t.Errorf("D2 = %s, not %s", formulas["D2"], want)
	}
	if names, _, sheet, _ = edit(Edits{"Sheet1!B1": "item"}); names[1] != "item2" || sheet.Rows[0][1] != "item2" {
		t.Errorf("a name that another column has gave %q and %q", names, sheet.Rows[0])
	}
}
