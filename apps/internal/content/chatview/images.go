package chatview

import (
	"reflect"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
)

var imageType = reflect.TypeFor[textview.Image]()

func containsImgTag(s string) bool {
	for i := 0; i < len(s); {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			return false
		}
		at := i + rel
		if at+4 <= len(s) && strings.EqualFold(s[at:at+4], "<img") {
			return true
		}
		i = at + 1
	}
	return false
}

// Images are the images Markdown shows, in its order.
func Images(markdown string) []textview.Image {
	if !strings.Contains(markdown, "![") && !containsImgTag(markdown) {
		return nil
	}
	var out []textview.Image
	walkBlocks(textview.Parse(markdown).Blocks, &out)
	return out
}

func walkBlocks(blocks []textview.Block, out *[]textview.Image) {
	for _, blk := range blocks {
		switch b := blk.(type) {
		case textview.Paragraph:
			walkInlines(b.Content, out)
		case textview.Heading:
			walkInlines(b.Content, out)
		case textview.Blockquote:
			walkBlocks(b.Children, out)
		case textview.List:
			for i := range b.Items {
				walkBlocks(b.Items[i].Children, out)
			}
		case textview.Table:
			for i := range b.Head {
				walkInlines(b.Head[i].Content, out)
			}
			for i := range b.Rows {
				for j := range b.Rows[i] {
					walkInlines(b.Rows[i][j].Content, out)
				}
			}
		case textview.Details:
			walkInlines(b.Summary, out)
			walkBlocks(b.Children, out)
		case textview.Custom:
			walkBlocks(b.Children, out)
			walkInlines(b.Content, out)
			if b.Data != nil {
				walkReflect(reflect.ValueOf(b.Data), out)
			}
		case textview.CodeBlock, textview.Rule, textview.Math:
		default:
			if blk != nil {
				walkReflect(reflect.ValueOf(blk), out)
			}
		}
	}
}

func walkInlines(inlines []textview.Inline, out *[]textview.Image) {
	for _, inl := range inlines {
		switch in := inl.(type) {
		case textview.Text, textview.Code, textview.Keyboard, textview.Math, textview.Break, textview.FootnoteReference:
		case textview.Image:
			*out = append(*out, in)
		case textview.Link:
			walkInlines(in.Content, out)
		case textview.Strong:
			walkInlines(in.Content, out)
		case textview.Emphasis:
			walkInlines(in.Content, out)
		case textview.Strikethrough:
			walkInlines(in.Content, out)
		case textview.Underline:
			walkInlines(in.Content, out)
		case textview.Mark:
			walkInlines(in.Content, out)
		case textview.Span:
			walkInlines(in.Content, out)
		case textview.Spoiler:
			walkInlines(in.Content, out)
		case textview.Superscript:
			walkInlines(in.Content, out)
		case textview.Subscript:
			walkInlines(in.Content, out)
		case textview.Small:
			walkInlines(in.Content, out)
		case textview.Custom:
			walkBlocks(in.Children, out)
			walkInlines(in.Content, out)
			if in.Data != nil {
				walkReflect(reflect.ValueOf(in.Data), out)
			}
		default:
			if inl != nil {
				walkReflect(reflect.ValueOf(inl), out)
			}
		}
	}
}

// walkReflect is the fallback for any future block or inline type not enumerated above.
func walkReflect(v reflect.Value, out *[]textview.Image) {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if !v.IsNil() {
			walkReflect(v.Elem(), out)
		}
	case reflect.Slice:
		for i := range v.Len() {
			walkReflect(v.Index(i), out)
		}
	case reflect.Struct:
		if v.Type() == imageType {
			*out = append(*out, v.Interface().(textview.Image))
			return
		}
		t := v.Type()
		for i := range v.NumField() {
			if t.Field(i).IsExported() {
				walkReflect(v.Field(i), out)
			}
		}
	}
}
