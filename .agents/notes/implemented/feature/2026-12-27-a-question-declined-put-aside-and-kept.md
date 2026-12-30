# Agent Note: A question can be declined, put aside and read again

Status: implemented

## Problem

A form with the questions of an agent could only be answered; the other way out was to stop the turn. While it waited it took the room above the composer. Once answered, the card was gone, and nothing in the conversation said what had been asked and chosen. `question_resolved` went out to clients, but none of them read it, and it held no answer.

## Decision

- **Kept.** The daemon writes a `question` row (`protocol.TimelineQuestion`, details in `AskedQuestion`) where the session asks and fills in the outcome with the answer: answered, approved, declined, or unanswered when the turn ends first (`session/question_rows.go`). Its `Text` says the same in English, so an older app, the command line, search and a handoff to another agent have it too. Clients show the row once it is settled, since the question is on its card until then, and it stays visible when its turn is folded.
- A question taken up again after a daemon restart keeps its ID and so its row.
- The workspace's secrets are masked in the row. The answer to a question that Codex or a form of OMP marks as secret is never kept (`SessionQuestionItem.Secret`), nor are words typed beside it.
- **Declined.** Decline sends no answers, and what was typed goes along as the reason. `QuestionAnswerRequest.Declined` tells it from an empty answer. Claude Code gets a denial, Codex the refusal as the answer to its first question, Muse the reason of its cancel. OMP's reply has no place for a reason. `kaji question decline` sent the same request before, and Claude Code then got a form without answers.
- **Apart.** Answers go by the header of a question, so two questions of one form with the same header shared an answer. Such a header is taken away before the form goes out, and each goes by its own text (`answeredApart`).
- A long form scrolls inside its card and follows the question that the digits go to, so its buttons stay in reach.
- **Put aside.** Later folds the card in the attention slot to one line and hands the keyboard to the composer. The session waits on, and the sidebar and Home go on showing that. A key that would answer a folded card shows it first. This is state of the window and does not outlive it.

## Alternatives considered

- Write the row when the answer comes: a stopped turn would lose the question, or have it below the line that says it was stopped.
- Show the waiting row as well: the question would stand twice, right above its own card.
- Hide the tool call that some agents make for a question: it stays among the turn's other tools, since the row belongs to Kaji and an agent can call the tool without a form ever being shown.
- Decline by stopping the turn, as Claude Code's own terminal does: Kaji has a stop button for that, and an agent can often go on without the answer.

## Consequences

- Conversations from before have no such rows.
- The phone declines in the conversation, not on the deck of Control, which has no room for a third way.

## Verification

- `TestAskedQuestionSaysWhatCameBack` in `packages/protocol`.
- `TestAnAnswerStaysInTheTranscript`, `TestAStoppedTurnLeavesItsQuestionUnanswered` and `TestAQuestionAskedAgainKeepsItsRow` in `packages/daemon/agents/session`.
- `TestARefusedFormReachesTheAgentAsOne` in `packages/daemon/agents/providers`, against the test versions of Codex and Claude Code. No real agent was asked.
- `TestQuestionsWithTheSameHeaderAreAnsweredApart` in `packages/daemon/agents/providers`.
- `TestAQuestionPutAsideTakesNoAnswerUnseen` and `TestDecliningAFormSendsNoAnswer` in `internal/state`, `TestAChoiceTakesAnAnswerInOnesOwnWords` in `apps/internal/ui/phone`.
- `TestKajiDeepParityVisualAcceptance` puts a form aside, answers it and declines another.
