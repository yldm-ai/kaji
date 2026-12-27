package protocol

const (
	// ErrorCodeTurnSignIn marks the timeline error row of a turn the agent's service refused because nobody is signed in to the agent there or its key is wrong.
	ErrorCodeTurnSignIn = "turn_sign_in"
	// ErrorCodeTurnNoCredit marks the timeline error row of a turn the agent's service refused because the account behind it has no credit left.
	ErrorCodeTurnNoCredit = "turn_no_credit"
	// ErrorCodeTurnServiceAway marks the timeline error row of a turn that ended because the model's service was out of reach, broken or overloaded, so that the same message may well work later.
	ErrorCodeTurnServiceAway = "turn_service_away"
)
