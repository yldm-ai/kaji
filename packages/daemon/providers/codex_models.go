//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// codexModelListLimit bounds the question for the models around a turn, which goes on without an answer.
const codexModelListLimit = 10 * time.Second

// codexModelPick chooses the model of a turn whose session names only a family, such as "5.6" for gpt-5.6-sol, gpt-5.6-terra and gpt-5.6-luna.
// Note: see .agents/notes/implemented/bug-fix/2026-12-29-codex-models-by-their-family.md.
type codexModelPick struct {
	// refused are the models of the family that the service did not run.
	refused []string
	// picked is the model chosen for the family, empty when the session names a model itself. more is set while others of the family are left.
	picked string
	more   bool
}

type codexCall func(context.Context, string, any) (json.RawMessage, error)

// runListedModel runs a turn or, with compact, a compaction, and runs it again with the next model of the family when the service refuses the one picked before it did anything.
func (c *CodexProvider) runListedModel(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink, compact *CompactRequest) (TurnResult, bool, error) {
	var pick codexModelPick
	var undelivered []string
	for {
		res, fallback, err := c.runAppServerTurn(ctx, bin, prefix, req, sink, compact, &pick)
		undelivered = append(undelivered, res.Undelivered...)
		res.Undelivered = undelivered
		if err == nil || ctx.Err() != nil || !pick.more || res.LastText != "" || res.Usage != nil || !matchesRefusedModelText(err.Error()) {
			return res, fallback, err
		}
		sink.OnNotice("warning", fmt.Sprintf("%s was refused, so another model of %s answers: %s", pick.picked, req.Model, err))
		pick.refused = append(pick.refused, pick.picked)
	}
}

// resolve returns the model to run for the one the session names.
func (p *codexModelPick) resolve(ctx context.Context, call codexCall, model string) string {
	p.picked, p.more = "", false
	if model == "" || namesCodexVariant(model) {
		return model
	}
	ids := listCodexModels(ctx, call)
	left := slices.DeleteFunc(codexFamily(ids, model), func(id string) bool { return slices.Contains(p.refused, id) })
	if len(left) == 0 {
		return model
	}
	if left[0] != model {
		p.picked, p.more = left[0], len(left) > 1
	}
	return left[0]
}

// explain adds to the refusal of a model which others there are. Codex lists models that the service behind it does not run for every account.
func (p *codexModelPick) explain(ctx context.Context, call codexCall, model string, err error) error {
	if err == nil || model == "" || p.more || !matchesRefusedModelText(err.Error()) {
		return err
	}
	others := slices.DeleteFunc(listCodexModels(ctx, call), func(id string) bool { return id == model || slices.Contains(p.refused, id) })
	if len(others) == 0 {
		return err
	}
	return fmt.Errorf("%w Choose another model: %s", err, strings.Join(others, ", "))
}

// listCodexModels returns the IDs of the models Codex offers in its own order, none when it does not say.
func listCodexModels(ctx context.Context, call codexCall) []string {
	ctx, cancel := context.WithTimeout(ctx, codexModelListLimit)
	defer cancel()
	raw, err := call(ctx, "model/list", map[string]any{})
	if err != nil {
		return nil
	}
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil
	}
	ids := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// namesCodexVariant reports whether model is written like a full ID, gpt-<version>-<variant>, which needs no look at the list.
func namesCodexVariant(model string) bool {
	rest, ok := strings.CutPrefix(model, "gpt-")
	_, variant, found := strings.Cut(rest, "-")
	return ok && found && variant != "" && model == codexModelID(model)
}

// codexModelID spells a model as Codex does: "GPT 5.6 Sol" and "5.6-sol" are gpt-5.6-sol.
func codexModelID(name string) string {
	id := strings.Join(strings.Fields(strings.ToLower(name)), "-")
	if id != "" && id[0] >= '0' && id[0] <= '9' {
		id = "gpt-" + id
	}
	return id
}

// codexFamily returns the models of ids that name means: the one with that ID, else all of that version in their order.
func codexFamily(ids []string, name string) []string {
	if slices.Contains(ids, name) {
		return []string{name}
	}
	id := codexModelID(name)
	if slices.Contains(ids, id) {
		return []string{id}
	}
	var family []string
	for _, m := range ids {
		if strings.HasPrefix(m, id+"-") {
			family = append(family, m)
		}
	}
	return family
}
