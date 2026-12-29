# Agent Note: A question form starts empty

Status: implemented

## Problem

A form with the questions of an agent showed the first option of every single choice as picked, on the desktop and in forms with several questions on the phone. Whoever typed "neither, do X" beside them sent "first option, do X", and the digit keys or the button could send a choice that nobody had made. It could not be seen afterwards either, as the agent got an ordinary answer.

## Decision

- Nothing is picked until the user picks it (`AppState.QuestionAnswerOf`).
- An answer can be sent once each question has a pick, words or a file, or when there are notes, which answer the form in the user's own words (`QuestionAnswered`). Until then the button is off, Home and the attention slot do not offer to send, and a key that would send moves the digit keys to the first question without an answer.
- A multiple choice may stay empty, since "none of them" is an answer too.
- In a form, a second press on a picked single choice takes the pick back, so that notes can go alone. Where one tap answers, on the phone and by a digit, nothing changes.
- Questions left without an answer are not in the request, so a provider that has no field for notes gives the notes as their answer (`questionNote`).

## Alternatives considered

- Keep the pick and drop it once notes are typed: many notes add to a choice, and the form cannot tell which kind it is.
- Show the first option as a suggestion that Return accepts: the agent's order is no recommendation in every case, and one that recommends says so in the option's text.

## Consequences

- A form that used to go out with one key now needs a digit or a press first.

## Verification

- `TestNotesAloneAnswerAForm`, `TestTypedAnswersGoUnderTheirQuestions` and `TestPickQuestionDigitAdvancesThroughSingleChoices` in `internal/state`.
- `TestEachOpenQuestionHasItsOwnField` and `TestAChoiceTakesAnAnswerInOnesOwnWords` in `apps/companion/internal/phone`.
- `TestKajiDeepParityVisualAcceptance` sees that the button is off until an option is chosen.
