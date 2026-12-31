//go:build !js

package sessioncmd

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSessionExportCmd() *cobra.Command {
	var full bool
	cmd := &cobra.Command{
		Use:     "export <session-id>",
		Short:   "Print a session's whole conversation as Markdown, or with --json everything the daemon keeps of it",
		Long:    "Print a session's whole conversation. Markdown has the messages and names the tools that ran, with --full also the thinking and the input and output of the tools. With --json it is every entry of the timeline as the daemon keeps it. Access keys that show by their shape are masked.",
		Example: "  kaji session export 3e01 > chat.md\n  kaji session export 3e01 --full > whole.md\n  kaji session export 3e01 --json > chat.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				var out protocol.ExportedConversation
				var err error
				if out.Session, err = cmdutil.ResolveSession(ctx, cl, args[0]); err != nil {
					return err
				}
				if out.Rows, err = fetchAllTimeline(ctx, cl, out.Session.ID); err != nil {
					return err
				}
				if len(out.Rows) == 0 {
					return fmt.Errorf("session %s has no conversation yet", out.Session.ID)
				}
				masked, err := maskExportedConversation(out)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(masked, func() {
					write := protocol.ConversationMarkdown
					if full {
						write = protocol.ConversationMarkdownFull
					}
					cmdutil.PrintText(strings.TrimSpace(write(masked.Session, masked.Rows)) + "\n")
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&full, "full", false, "Markdown with the thinking and the input and output of tools")
	return cmd
}

var (
	exportJSONOpts = jsonv1.DefaultOptionsV1()
	exportEncPool  = sync.Pool{
		New: func() any {
			return &exportMaskEncoder{}
		},
	}
)

type exportMaskEncoder struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

func (e *exportMaskEncoder) marshal(v any) ([]byte, error) {
	e.buf.Reset()
	if e.enc == nil {
		e.enc = jsontext.NewEncoder(&e.buf, exportJSONOpts)
	} else {
		e.enc.Reset(&e.buf, exportJSONOpts)
	}
	if err := jsonv2.MarshalEncode(e.enc, v, exportJSONOpts); err != nil {
		return nil, err
	}
	return e.buf.Bytes(), nil
}

func maskJSONValue[T any](e *exportMaskEncoder, v *T) (T, bool, error) {
	data, err := e.marshal(v)
	if err != nil {
		var zero T
		return zero, false, err
	}
	maskedBytes := protocol.MaskKeysBytes(data)
	if len(maskedBytes) == len(data) && (len(data) == 0 || &maskedBytes[0] == &data[0]) {
		return *v, false, nil
	}
	var masked T
	if err := jsonv2.Unmarshal(maskedBytes, &masked, exportJSONOpts); err != nil {
		var zero T
		return zero, false, err
	}
	return masked, true, nil
}

type stdExportJSONMarshaler interface {
	MarshalJSON() ([]byte, error)
}

var (
	exportTimeType          = reflect.TypeFor[time.Time]()
	exportStdJSONMarshaler  = reflect.TypeFor[stdExportJSONMarshaler]()
	exportJSONv2Marshaler   = reflect.TypeFor[jsonv2.Marshaler]()
	exportJSONv2MarshalerTo = reflect.TypeFor[jsonv2.MarshalerTo]()
	exportByteSliceType     = reflect.TypeFor[[]byte]()
	maskScanPlanCache       sync.Map // reflect.Type -> *maskScanPlan
)

type maskScanField struct {
	index int
	plan  *maskScanPlan
}

type maskScanKind uint8

const (
	maskScanNone maskScanKind = iota
	maskScanString
	maskScanAlways
	maskScanPtr
	maskScanSlice
	maskScanMap
	maskScanInterface
	maskScanStruct
)

type maskScanPlan struct {
	kind    maskScanKind
	elem    *maskScanPlan
	keyPlan *maskScanPlan
	fields  []maskScanField
}

func hasExportCustomJSONMarshaler(t reflect.Type) bool {
	if t == exportTimeType || (t.Kind() == reflect.Pointer && t.Elem() == exportTimeType) {
		return false
	}
	if t.Implements(exportStdJSONMarshaler) || t.Implements(exportJSONv2Marshaler) || t.Implements(exportJSONv2MarshalerTo) {
		return true
	}
	if t.Kind() != reflect.Pointer {
		pt := reflect.PointerTo(t)
		if pt.Implements(exportStdJSONMarshaler) || pt.Implements(exportJSONv2Marshaler) || pt.Implements(exportJSONv2MarshalerTo) {
			return true
		}
	}
	return false
}

func getMaskScanPlan(t reflect.Type) *maskScanPlan {
	if cached, ok := maskScanPlanCache.Load(t); ok {
		return cached.(*maskScanPlan)
	}
	building := make(map[reflect.Type]*maskScanPlan)
	plan := buildMaskScanPlan(t, building)
	actual, _ := maskScanPlanCache.LoadOrStore(t, plan)
	return actual.(*maskScanPlan)
}

func buildMaskScanPlan(t reflect.Type, building map[reflect.Type]*maskScanPlan) *maskScanPlan {
	if cached, ok := maskScanPlanCache.Load(t); ok {
		return cached.(*maskScanPlan)
	}
	if p, ok := building[t]; ok {
		return p
	}
	if t == exportTimeType {
		return &maskScanPlan{kind: maskScanNone}
	}
	if t == exportByteSliceType || hasExportCustomJSONMarshaler(t) {
		return &maskScanPlan{kind: maskScanAlways}
	}
	switch t.Kind() {
	case reflect.String:
		return &maskScanPlan{kind: maskScanString}
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return &maskScanPlan{kind: maskScanNone}
	case reflect.Pointer:
		p := &maskScanPlan{kind: maskScanPtr}
		building[t] = p
		elem := buildMaskScanPlan(t.Elem(), building)
		if elem.kind == maskScanNone {
			p.kind = maskScanNone
			return p
		}
		p.elem = elem
		return p
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return &maskScanPlan{kind: maskScanAlways}
		}
		p := &maskScanPlan{kind: maskScanSlice}
		building[t] = p
		elem := buildMaskScanPlan(t.Elem(), building)
		if elem.kind == maskScanNone {
			p.kind = maskScanNone
			return p
		}
		p.elem = elem
		return p
	case reflect.Map:
		p := &maskScanPlan{kind: maskScanMap}
		building[t] = p
		kp := buildMaskScanPlan(t.Key(), building)
		vp := buildMaskScanPlan(t.Elem(), building)
		if kp.kind == maskScanNone && vp.kind == maskScanNone {
			p.kind = maskScanNone
			return p
		}
		p.keyPlan = kp
		p.elem = vp
		return p
	case reflect.Interface:
		return &maskScanPlan{kind: maskScanInterface}
	case reflect.Struct:
		p := &maskScanPlan{kind: maskScanStruct}
		building[t] = p
		var fields []maskScanField
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			if tag != "" && protocol.MaskKeys(tag) != tag {
				p.kind = maskScanAlways
				return p
			}
			fp := buildMaskScanPlan(f.Type, building)
			if fp.kind != maskScanNone {
				fields = append(fields, maskScanField{index: i, plan: fp})
			}
		}
		if len(fields) == 0 {
			p.kind = maskScanNone
			return p
		}
		p.fields = fields
		return p
	default:
		return &maskScanPlan{kind: maskScanAlways}
	}
}

func (p *maskScanPlan) needsMask(v reflect.Value) bool {
	switch p.kind {
	case maskScanNone:
		return false
	case maskScanString:
		s := v.String()
		return s != "" && protocol.MaskKeys(s) != s
	case maskScanAlways:
		if v.Kind() == reflect.Slice || v.Kind() == reflect.Pointer || v.Kind() == reflect.Map || v.Kind() == reflect.Interface {
			return !v.IsNil() && (v.Kind() != reflect.Slice || v.Len() > 0)
		}
		return !v.IsZero()
	case maskScanPtr:
		if v.IsNil() {
			return false
		}
		return p.elem.needsMask(v.Elem())
	case maskScanSlice:
		n := v.Len()
		if n == 0 {
			return false
		}
		ep := p.elem
		for i := 0; i < n; i++ {
			if ep.needsMask(v.Index(i)) {
				return true
			}
		}
		return false
	case maskScanMap:
		if v.Len() == 0 {
			return false
		}
		iter := v.MapRange()
		for iter.Next() {
			if p.keyPlan.needsMask(iter.Key()) || p.elem.needsMask(iter.Value()) {
				return true
			}
		}
		return false
	case maskScanInterface:
		if v.IsNil() {
			return false
		}
		el := v.Elem()
		return getMaskScanPlan(el.Type()).needsMask(el)
	case maskScanStruct:
		for _, f := range p.fields {
			if f.plan.needsMask(v.Field(f.index)) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func strNeedsMask(s string) bool {
	return s != "" && protocol.MaskKeys(s) != s
}

func detailNeedsMask(d *protocol.ToolCallDetail) bool {
	if d == nil {
		return false
	}
	if len(d.RawInput) != 0 || len(d.Pictures) != 0 || d.Writing != nil {
		return toolCallDetailMaskPlan.needsMask(reflect.ValueOf(d).Elem())
	}
	return strNeedsMask(string(d.Type)) ||
		strNeedsMask(d.Command) ||
		strNeedsMask(d.Cwd) ||
		strNeedsMask(d.Output) ||
		strNeedsMask(d.FilePath) ||
		strNeedsMask(d.OldString) ||
		strNeedsMask(d.NewString) ||
		strNeedsMask(d.Content) ||
		strNeedsMask(d.Query) ||
		strNeedsMask(d.URL) ||
		strNeedsMask(d.SubAgentID) ||
		strNeedsMask(d.Description)
}

// timelineRowNeedsMask scans common TimelineRow fields directly without reflection, falling back to the cached reflection plan when rare nested fields are populated.
func timelineRowNeedsMask(r *protocol.TimelineRow) bool {
	it := &r.Item
	if len(it.Attachments) != 0 ||
		len(it.Todos) != 0 ||
		it.Stall != nil ||
		it.Limit != nil ||
		it.Retry != nil ||
		it.RemoteStop != nil ||
		it.RemoteRuns != nil ||
		it.ChatAnswer != nil ||
		(sessionUsageHasMask && it.TurnUsage != nil) ||
		len(it.PluginData) != 0 ||
		it.Goal != nil ||
		it.AutoReview != nil ||
		it.Compaction != nil ||
		it.Cancel != nil ||
		it.Restack != nil ||
		it.Asked != nil {
		return timelineRowMaskPlan.needsMask(reflect.ValueOf(r).Elem())
	}
	if strNeedsMask(r.SessionID) ||
		strNeedsMask(string(it.Type)) ||
		strNeedsMask(it.ID) ||
		strNeedsMask(it.TurnID) ||
		strNeedsMask(it.ProviderMessageID) ||
		strNeedsMask(it.Text) ||
		strNeedsMask(it.CallID) ||
		strNeedsMask(it.ToolName) ||
		strNeedsMask(string(it.ToolStatus)) ||
		strNeedsMask(it.ErrorCode) ||
		strNeedsMask(it.Severity) ||
		strNeedsMask(it.FromProvider) ||
		strNeedsMask(it.ToProvider) ||
		strNeedsMask(it.CheckpointRef) ||
		strNeedsMask(it.EndCheckpointRef) ||
		strNeedsMask(it.TurnModel) ||
		strNeedsMask(it.PluginID) ||
		strNeedsMask(it.Title) ||
		strNeedsMask(it.VisualID) ||
		strNeedsMask(it.Interrupted) ||
		strNeedsMask(it.SentFor) {
		return true
	}
	if it.Repeat != nil && strNeedsMask(it.Repeat.Tool) {
		return true
	}
	if it.Handover != nil && (strNeedsMask(it.Handover.FromModel) || strNeedsMask(it.Handover.ToModel) || strNeedsMask(it.Handover.Error)) {
		return true
	}
	return detailNeedsMask(it.Detail)
}

var (
	sessionSnapshotMaskPlan = getMaskScanPlan(reflect.TypeFor[protocol.SessionSnapshot]())
	timelineRowMaskPlan     = getMaskScanPlan(reflect.TypeFor[protocol.TimelineRow]())
	toolCallDetailMaskPlan  = getMaskScanPlan(reflect.TypeFor[protocol.ToolCallDetail]())
	sessionUsageHasMask     = getMaskScanPlan(reflect.TypeFor[protocol.SessionUsage]()).kind != maskScanNone
)

func maskExportedConversation(out protocol.ExportedConversation) (protocol.ExportedConversation, error) {
	var enc *exportMaskEncoder
	getEnc := func() *exportMaskEncoder {
		if enc == nil {
			enc = exportEncPool.Get().(*exportMaskEncoder)
		}
		return enc
	}
	defer func() {
		if enc != nil && enc.buf.Cap() <= 1<<20 {
			exportEncPool.Put(enc)
		}
	}()

	if sessionSnapshotMaskPlan.needsMask(reflect.ValueOf(&out.Session).Elem()) {
		maskedSession, sessionChanged, err := maskJSONValue(getEnc(), &out.Session)
		if err != nil {
			return protocol.ExportedConversation{}, err
		}
		if sessionChanged {
			out.Session = maskedSession
		}
	}

	var rowsCloned bool
	for i := range out.Rows {
		if !timelineRowNeedsMask(&out.Rows[i]) {
			continue
		}
		maskedRow, changed, err := maskJSONValue(getEnc(), &out.Rows[i])
		if err != nil {
			return protocol.ExportedConversation{}, err
		}
		if changed {
			if !rowsCloned {
				out.Rows = slices.Clone(out.Rows)
				rowsCloned = true
			}
			out.Rows[i] = maskedRow
		}
	}
	return out, nil
}
