//go:build !js

package metadata

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxPlannedTasks = 8

var boardPlanSchema = newStaticSchema("BoardPlan", map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"tasks"},
	"properties": map[string]any{
		"tasks": map[string]any{"type": "array", "minItems": 1, "maxItems": maxPlannedTasks,
			"items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"title", "prompt"},
				"properties": map[string]any{"title": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"}},
			},
		},
	},
}).followingInstructions()

func validateBoardPlan(plan *protocol.BoardPlan) []string {
	if len(plan.Tasks) == 0 || len(plan.Tasks) > maxPlannedTasks {
		return []string{"Return between one and eight tasks."}
	}
	seen := map[string]bool{}
	for i := range plan.Tasks {
		task := &plan.Tasks[i]
		task.Title = strings.Join(strings.Fields(task.Title), " ")
		task.Prompt = strings.TrimSpace(task.Prompt)
		key := strings.ToLower(task.Title)
		if key == "" || seen[key] || utf8.RuneCountInString(key) > 100 || task.Prompt == "" || len(task.Prompt) > 6000 {
			return []string{"Give each task a distinct short title and a nonempty, concise prompt."}
		}
		seen[key] = true
	}
	return nil
}

// PlanBoard drafts independent units of work. Only the user can promote them to executable cards.
func (s *Service) PlanBoard(ctx context.Context, cwd, goal string, current *Candidate) (protocol.BoardPlan, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" || len(goal) > maxImproveBytes {
		return protocol.BoardPlan{}, errors.New("enter a goal of up to 24000 bytes")
	}
	prompt := "Plan the delivery goal as one to eight independent development tasks, using the language of the goal. Each will run in a separate worktree from the same base branch. Group dependent work into the same task. Minimize overlap between tasks. Give each a short title and a self-contained prompt with scope, acceptance criteria and tests. Keep specific constraints from the goal. Do not execute the goal, create pull requests, merge or assign permissions. Return JSON only with an array named tasks containing title and prompt strings.\n<delivery-goal>\n" + goal + "\n</delivery-goal>"
	return GenerateWithFallback(ctx, s.providers(), cwd, prompt, boardPlanSchema, validateBoardPlan, s.candidates(ctx, current), s.timeout)
}
