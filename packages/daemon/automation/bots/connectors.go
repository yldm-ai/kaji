//go:build !js

package bots

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const slackTimestampTolerance = 5 * time.Minute

// Sentinel errors returned by VerifyConnectorDelivery / HandleConnectorDelivery so
// the HTTP webhook handler maps each failure to the exact HTTP status code.
var (
	ErrConnectorNotFound = errors.New("webhook connector not found")
	ErrConnectorPaused   = errors.New("webhook connector is paused")
	ErrConnectorNoKey    = errors.New("webhook signing key is not configured")
	ErrInvalidSignature  = errors.New("invalid webhook signature")
	ErrCallerNotAllowed  = errors.New("caller is not allowed by Who Can Ask rules")
	ErrTargetMismatch    = errors.New("delivery target does not match connector filter")
)

// ConnectorDeliveryResult is the outcome of processing one inbound GitHub, Slack,
// Linear, or generic webhook delivery for a bot.
type ConnectorDeliveryResult struct {
	// ChallengeResponse, when non-nil, is written directly as 200 JSON (e.g. Slack url_verification).
	ChallengeResponse map[string]any `json:"challengeResponse,omitempty"`
	// Ignored is true for benign non-actionable deliveries (GitHub ping, Slack bot self-messages, target filter mismatch).
	Ignored bool   `json:"ignored,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Chat is populated when the delivery woke the bot.
	Chat *protocol.BotChatResponse `json:"chat,omitempty"`
}

func connectorUsesInboundWebhook(kind protocol.BotConnectorKind) bool {
	return kind.Inbound()
}

// eventOf is an event of conn. repository is "owner/name" when it is of one, and page its address, which a GitHub of a company has on a server of its own.
func eventOf(conn protocol.BotConnector, repository, page string) *inboundEvent {
	name := map[protocol.BotConnectorKind]string{protocol.BotConnectorGitHub: "GitHub", protocol.BotConnectorSlack: "Slack", protocol.BotConnectorLinear: "Linear"}[conn.Kind]
	ev := &inboundEvent{connector: conn.ID, source: strings.TrimSpace(firstNonEmpty(name, "Webhook") + " " + firstNonEmpty(repository, strings.TrimSpace(conn.ChannelOrRepo)))}
	if repository != "" {
		ev.repository = firstNonEmpty(strings.TrimSpace(page), gitHubAddress(repository))
	}
	return ev
}

func gitHubAddress(repository string) string { return "https://github.com/" + repository }

// VerifyConnectorDelivery validates connector existence, enabled state, and platform-native
// HMAC-SHA256 signatures (GitHub X-Hub-Signature-256, Slack v0 timestamped signing,
// Linear Linear-Signature, or Kaji's X-Kaji-Signature-256).
func (s *Service) VerifyConnectorDelivery(botID, connectorID string, headers http.Header, body []byte) (protocol.BotConnector, error) {
	conn, secret, ok, err := s.connector(connectorID)
	if err != nil || !ok || conn.BotID != botID {
		return protocol.BotConnector{}, ErrConnectorNotFound
	}
	if !conn.Enabled {
		return protocol.BotConnector{}, ErrConnectorPaused
	}
	if !conn.SigningEnabled || secret == "" {
		return protocol.BotConnector{}, ErrConnectorNoKey
	}
	if !verifyPlatformSignature(conn.Kind, secret, headers, body, time.Now()) {
		return protocol.BotConnector{}, ErrInvalidSignature
	}
	return conn, nil
}

// HandleConnectorDelivery verifies the inbound signature, handles platform handshakes
// (Slack url_verification, GitHub ping), enforces target filters and Who Can Ask rules,
// and dispatches the normalized event to the bot with untrusted-data framing.
func (s *Service) HandleConnectorDelivery(ctx context.Context, botID, connectorID string, headers http.Header, body []byte) (ConnectorDeliveryResult, error) {
	conn, err := s.VerifyConnectorDelivery(botID, connectorID, headers, body)
	if err != nil {
		return ConnectorDeliveryResult{}, err
	}

	switch conn.Kind {
	case protocol.BotConnectorSlack:
		return s.handleSlackDelivery(ctx, conn, body)
	case protocol.BotConnectorGitHub:
		return s.handleGitHubDelivery(ctx, conn, headers, body)
	case protocol.BotConnectorLinear:
		return s.handleLinearDelivery(ctx, conn, headers, body)
	default:
		res, err := s.chat(ctx, protocol.BotChatRequest{
			BotID:          botID,
			Prompt:         string(body),
			Source:         "webhook:" + connectorID,
			UntrustedInput: true,
		}, nil, eventOf(conn, "", ""))
		if err != nil {
			return ConnectorDeliveryResult{}, err
		}
		return ConnectorDeliveryResult{Chat: &res}, nil
	}
}

func verifyPlatformSignature(kind protocol.BotConnectorKind, secret string, h http.Header, body []byte, now time.Time) bool {
	if kajiSig := strings.TrimSpace(h.Get("X-Kaji-Signature-256")); kajiSig != "" {
		return verifyHMACSHA256(secret, body, kajiSig)
	}
	switch kind {
	case protocol.BotConnectorSlack:
		sig := strings.TrimSpace(h.Get("X-Slack-Signature"))
		tsStr := strings.TrimSpace(h.Get("X-Slack-Request-Timestamp"))
		if sig == "" || tsStr == "" {
			return false
		}
		tsSec, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			return false
		}
		if math.Abs(now.Sub(time.Unix(tsSec, 0)).Seconds()) > slackTimestampTolerance.Seconds() {
			return false
		}
		if !strings.HasPrefix(sig, "v0=") {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte("v0:" + tsStr + ":"))
		mac.Write(body)
		expected := "v0=" + hex.EncodeToString(mac.Sum(nil))
		return hmac.Equal([]byte(strings.ToLower(sig)), []byte(strings.ToLower(expected)))
	case protocol.BotConnectorGitHub:
		sig := strings.TrimSpace(h.Get("X-Hub-Signature-256"))
		return verifyHMACSHA256(secret, body, sig)
	case protocol.BotConnectorLinear:
		sig := strings.TrimSpace(h.Get("Linear-Signature"))
		return verifyHMACSHA256(secret, body, sig)
	default:
		sig := strings.TrimSpace(h.Get("X-Hub-Signature-256"))
		return verifyHMACSHA256(secret, body, sig)
	}
}

func (s *Service) handleSlackDelivery(ctx context.Context, conn protocol.BotConnector, body []byte) (ConnectorDeliveryResult, error) {
	var env struct {
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
		TeamID    string `json:"team_id"`
		Event     struct {
			Type    string `json:"type"`
			SubType string `json:"subtype"`
			BotID   string `json:"bot_id"`
			User    string `json:"user"`
			Channel string `json:"channel"`
			// ChannelType is "im" for a person alone with the app.
			ChannelType string `json:"channel_type"`
			Text        string `json:"text"`
			TS          string `json:"ts"`
			ThreadTS    string `json:"thread_ts"`
		} `json:"event"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return ConnectorDeliveryResult{}, fmt.Errorf("invalid slack event payload: %w", err)
	}
	if env.Type == "url_verification" {
		return ConnectorDeliveryResult{
			ChallengeResponse: map[string]any{"challenge": env.Challenge},
		}, nil
	}
	if env.Event.BotID != "" || env.Event.SubType == "bot_message" {
		return ConnectorDeliveryResult{Ignored: true, Reason: "ignored bot self-message"}, nil
	}
	if strings.TrimSpace(env.Event.Text) == "" {
		return ConnectorDeliveryResult{Ignored: true, Reason: "empty slack event text"}, nil
	}
	if target := strings.TrimPrefix(strings.TrimSpace(conn.ChannelOrRepo), "#"); target != "" {
		ch := strings.TrimPrefix(strings.TrimSpace(env.Event.Channel), "#")
		if ch != "" && !strings.EqualFold(ch, target) {
			return ConnectorDeliveryResult{Ignored: true, Reason: "channel outside connector filter"}, nil
		}
	}
	caller := strings.TrimSpace(env.Event.User)
	allowed, err := s.CheckCallerAllowed(conn.BotID, protocol.BotConnectorSlack, caller, false)
	if err != nil {
		return ConnectorDeliveryResult{}, err
	}
	if !allowed {
		// Slack repeats a delivery that is not acknowledged and turns an app's events off when most of them fail, so a colleague without access must not look like an error.
		return ConnectorDeliveryResult{Ignored: true, Reason: fmt.Sprintf("slack user %q is not in Who Can Ask allowlist", caller)}, nil
	}

	all, err := s.reachesAll(conn, chatapp.Person{ID: caller})
	if err != nil {
		return ConnectorDeliveryResult{}, err
	}

	// Slack reports a mention in a channel that the app reads as an app_mention and as a message, and repeats either when the answer takes more than three seconds.
	delivery := ""
	if env.Event.TS != "" {
		delivery = "slack:" + env.Event.Channel + ":" + env.Event.TS
		fresh, err := s.deps.Store.ClaimWebhookDelivery(conn.ID, delivery, time.Now(), schedule.WebhookReceiptTTL)
		if err != nil {
			return ConnectorDeliveryResult{}, err
		}
		if !fresh {
			return ConnectorDeliveryResult{Ignored: true, Reason: "slack message was already delivered"}, nil
		}
	}

	threadRef := firstNonEmpty(env.Event.ThreadTS, env.Event.TS)
	prompt := fmt.Sprintf("Slack %s in channel %s (thread=%s) from %s:\n%s",
		firstNonEmpty(env.Event.Type, "message"),
		firstNonEmpty(env.Event.Channel, conn.ChannelOrRepo, "unknown"),
		threadRef,
		caller,
		strings.TrimSpace(env.Event.Text),
	)
	from := eventOf(conn, "", "")
	if env.Event.ChannelType == "im" && all {
		from = nil
	}
	res, err := s.chat(ctx, protocol.BotChatRequest{
		BotID:          conn.BotID,
		Prompt:         prompt,
		Source:         "slack:" + firstNonEmpty(env.Event.Channel, conn.ID),
		AskedBy:        caller,
		UntrustedInput: true,
	}, nil, from)
	if err != nil {
		if delivery != "" {
			// Slack's retry must not be taken for a duplicate of a message the bot never got.
			_ = s.deps.Store.ReleaseWebhookDelivery(conn.ID, delivery)
		}
		return ConnectorDeliveryResult{}, err
	}
	return ConnectorDeliveryResult{Chat: &res}, nil
}

func (s *Service) handleGitHubDelivery(ctx context.Context, conn protocol.BotConnector, headers http.Header, body []byte) (ConnectorDeliveryResult, error) {
	eventName := strings.TrimSpace(headers.Get("X-GitHub-Event"))
	if strings.EqualFold(eventName, "ping") {
		return ConnectorDeliveryResult{Ignored: true, Reason: "github ping ok"}, nil
	}
	var payload struct {
		Action     string `json:"action"`
		Repository struct {
			FullName string `json:"full_name"`
			HTMLURL  string `json:"html_url"`
		} `json:"repository"`
		Sender struct {
			Login string `json:"login"`
		} `json:"sender"`
		PullRequest *struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			HTMLURL string `json:"html_url"`
		} `json:"pull_request"`
		Issue *struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			HTMLURL string `json:"html_url"`
		} `json:"issue"`
		Comment *struct {
			Body    string `json:"body"`
			HTMLURL string `json:"html_url"`
		} `json:"comment"`
		Review *struct {
			State   string `json:"state"`
			Body    string `json:"body"`
			HTMLURL string `json:"html_url"`
		} `json:"review"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ConnectorDeliveryResult{}, fmt.Errorf("invalid github webhook payload: %w", err)
	}
	repo := strings.TrimSpace(payload.Repository.FullName)
	if target := strings.TrimSpace(conn.ChannelOrRepo); target != "" && repo != "" && !strings.EqualFold(repo, target) {
		return ConnectorDeliveryResult{Ignored: true, Reason: "repository outside connector filter"}, nil
	}

	sender := strings.TrimSpace(payload.Sender.Login)
	if ok, err := s.checkConnectorAccessIfConfigured(conn.BotID, protocol.BotConnectorGitHub, sender); err != nil {
		return ConnectorDeliveryResult{}, err
	} else if !ok {
		return ConnectorDeliveryResult{}, fmt.Errorf("%w: github user %q is not in Who Can Ask allowlist", ErrCallerNotAllowed, sender)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "GitHub event: %s", firstNonEmpty(eventName, "webhook"))
	if payload.Action != "" {
		fmt.Fprintf(&b, " (%s)", payload.Action)
	}
	if repo != "" {
		fmt.Fprintf(&b, "\nRepository: %s", repo)
	}
	if sender != "" {
		fmt.Fprintf(&b, "\nSender: @%s", sender)
	}
	if payload.PullRequest != nil {
		fmt.Fprintf(&b, "\nPull Request #%d: %s\nURL: %s", payload.PullRequest.Number, payload.PullRequest.Title, payload.PullRequest.HTMLURL)
		if bodyText := truncateExcerpt(payload.PullRequest.Body, 1200); bodyText != "" {
			fmt.Fprintf(&b, "\nBody:\n%s", bodyText)
		}
	} else if payload.Issue != nil {
		fmt.Fprintf(&b, "\nIssue #%d: %s\nURL: %s", payload.Issue.Number, payload.Issue.Title, payload.Issue.HTMLURL)
		if bodyText := truncateExcerpt(payload.Issue.Body, 1200); bodyText != "" {
			fmt.Fprintf(&b, "\nBody:\n%s", bodyText)
		}
	}
	if payload.Comment != nil && strings.TrimSpace(payload.Comment.Body) != "" {
		fmt.Fprintf(&b, "\nComment (%s):\n%s", payload.Comment.HTMLURL, truncateExcerpt(payload.Comment.Body, 1200))
	}
	if payload.Review != nil {
		fmt.Fprintf(&b, "\nReview [%s] (%s):\n%s", payload.Review.State, payload.Review.HTMLURL, truncateExcerpt(payload.Review.Body, 1200))
	}

	return s.chatOnce(ctx, eventOf(conn, repo, payload.Repository.HTMLURL), headers.Get("X-GitHub-Delivery"), body, protocol.BotChatRequest{
		BotID:          conn.BotID,
		Prompt:         b.String(),
		Source:         "github:" + firstNonEmpty(repo, conn.ID),
		AskedBy:        sender,
		UntrustedInput: true,
	})
}

type linearTeam struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// linearIssueKey finds the identifier of an issue, such as WEB-12, alone or in the address of the issue. It begins with the key of the team.
var linearIssueKey = regexp.MustCompile(`(?:^|/issue/)([A-Za-z0-9]+)-\d+(?:$|[/?#])`)

// linearTeamKey matches a filter that is typed as the key of a team, WEB or web. Website is typed as a name, and so is everything with another character in it.
var linearTeamKey = regexp.MustCompile(`^(?:[A-Z][A-Z0-9]*|[a-z][a-z0-9]*)$`)

// linearOtherTeam reports whether an issue of the team key, whose name the event does not say, is of another team than filter names. A name says nothing about its key, so for one the answer is no. A filter in lower case can be either: it counts as a key, unless key is what a name like it is shortened to, as WEB is for website. One or two letters are too few to say so.
func linearOtherTeam(filter, key string) bool {
	if !linearTeamKey.MatchString(filter) || strings.EqualFold(filter, key) {
		return false
	}
	shortened := len(key) >= 3 && strings.HasPrefix(filter, strings.ToLower(key))
	return !shortened
}

func (s *Service) handleLinearDelivery(ctx context.Context, conn protocol.BotConnector, headers http.Header, body []byte) (ConnectorDeliveryResult, error) {
	var payload struct {
		Action string `json:"action"`
		Type   string `json:"type"`
		URL    string `json:"url"`
		Actor  struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"actor"`
		Data struct {
			ID          string     `json:"id"`
			Identifier  string     `json:"identifier"`
			Title       string     `json:"title"`
			Description string     `json:"description"`
			Body        string     `json:"body"`
			URL         string     `json:"url"`
			Team        linearTeam `json:"team"`
			User        struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"user"`
			// Issue is what a comment, a reaction or an attachment belongs to.
			Issue struct {
				Identifier string     `json:"identifier"`
				Title      string     `json:"title"`
				URL        string     `json:"url"`
				Team       linearTeam `json:"team"`
			} `json:"issue"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ConnectorDeliveryResult{}, fmt.Errorf("invalid linear webhook payload: %w", err)
	}
	issue := payload.Data.Issue
	of := linearTeam{Key: firstNonEmpty(strings.TrimSpace(payload.Data.Team.Key), strings.TrimSpace(issue.Team.Key)), Name: firstNonEmpty(strings.TrimSpace(payload.Data.Team.Name), strings.TrimSpace(issue.Team.Name))}
	keyFromIssue := false
	for _, ref := range []string{payload.Data.Identifier, issue.Identifier, payload.Data.URL, issue.URL, payload.URL} {
		if m := linearIssueKey.FindStringSubmatch(strings.TrimSpace(ref)); m != nil && of.Key == "" {
			of.Key, keyFromIssue = m[1], true
		}
	}
	team := firstNonEmpty(of.Key, of.Name)
	target := strings.TrimSpace(conn.ChannelOrRepo)
	other := team != "" && !strings.EqualFold(of.Key, target) && !strings.EqualFold(of.Name, target)
	if keyFromIssue && of.Name == "" {
		other = linearOtherTeam(target, of.Key)
	}
	if target != "" && other {
		return ConnectorDeliveryResult{Ignored: true, Reason: "linear team outside connector filter"}, nil
	}

	actor := firstNonEmpty(strings.TrimSpace(payload.Actor.Email), strings.TrimSpace(payload.Actor.Name), strings.TrimSpace(payload.Data.User.Email), strings.TrimSpace(payload.Data.User.Name))
	if ok, err := s.checkConnectorAccessIfConfigured(conn.BotID, protocol.BotConnectorLinear, actor); err != nil {
		return ConnectorDeliveryResult{}, err
	} else if !ok {
		return ConnectorDeliveryResult{}, fmt.Errorf("%w: linear user %q is not in Who Can Ask allowlist", ErrCallerNotAllowed, actor)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Linear %s (%s)", firstNonEmpty(payload.Type, "event"), firstNonEmpty(payload.Action, "update"))
	if team != "" {
		fmt.Fprintf(&b, "\nTeam: %s", team)
	}
	if payload.Data.Identifier != "" || payload.Data.Title != "" {
		fmt.Fprintf(&b, "\nIssue: %s %s", payload.Data.Identifier, payload.Data.Title)
	} else if issue.Identifier != "" || issue.Title != "" {
		fmt.Fprintf(&b, "\nIssue: %s %s", issue.Identifier, issue.Title)
	}
	if u := firstNonEmpty(payload.Data.URL, payload.URL, issue.URL); u != "" {
		fmt.Fprintf(&b, "\nURL: %s", u)
	}
	if actor != "" {
		fmt.Fprintf(&b, "\nActor: %s", actor)
	}
	if detail := truncateExcerpt(firstNonEmpty(payload.Data.Body, payload.Data.Description), 1200); detail != "" {
		fmt.Fprintf(&b, "\nDetails:\n%s", detail)
	}

	return s.chatOnce(ctx, eventOf(conn, "", ""), headers.Get("Linear-Delivery"), body, protocol.BotChatRequest{
		BotID:          conn.BotID,
		Prompt:         b.String(),
		Source:         "linear:" + firstNonEmpty(team, conn.ID),
		AskedBy:        actor,
		UntrustedInput: true,
	})
}

// chatOnce hands a delivery to the bot unless it already did. A retry keeps the sender's delivery id, but only the body is signed, so a recorded delivery sent again under a new id is recognized by its body.
func (s *Service) chatOnce(ctx context.Context, from *inboundEvent, id string, body []byte, req protocol.BotChatRequest) (ConnectorDeliveryResult, error) {
	sum := sha256.Sum256(body)
	claims := []string{"body:" + hex.EncodeToString(sum[:])}
	if id = strings.TrimSpace(id); id != "" {
		claims = append(claims, "id:"+id)
	}
	// The sender's retry must not be taken for a duplicate of an event the bot never got.
	release := func(held []string) {
		for _, claim := range held {
			_ = s.deps.Store.ReleaseWebhookDelivery(from.connector, claim)
		}
	}
	for i, claim := range claims {
		fresh, err := s.deps.Store.ClaimWebhookDelivery(from.connector, claim, time.Now(), schedule.WebhookReceiptTTL)
		if err != nil {
			release(claims[:i])
			return ConnectorDeliveryResult{}, err
		}
		if !fresh {
			release(claims[:i])
			return ConnectorDeliveryResult{Ignored: true, Reason: "event was already delivered"}, nil
		}
	}
	res, err := s.chat(ctx, req, nil, from)
	if err != nil {
		release(claims)
		return ConnectorDeliveryResult{}, err
	}
	return ConnectorDeliveryResult{Chat: &res}, nil
}

// checkConnectorAccessIfConfigured enforces Who Can Ask rules for a connector when at
// least one rule exists for that source (allowing signed repo/team webhooks by default
// when no per-user filter has been added yet).
func (s *Service) checkConnectorAccessIfConfigured(botID string, source protocol.BotConnectorKind, principal string) (bool, error) {
	rules, err := s.ListAccessRules(botID)
	if err != nil {
		return false, err
	}
	hasSourceRule := false
	needle := strings.ToLower(strings.TrimSpace(principal))
	for _, r := range rules {
		if r.Source != source {
			continue
		}
		hasSourceRule = true
		p := strings.ToLower(strings.TrimSpace(r.Principal))
		if p == "*" || (needle != "" && p == needle) {
			return true, nil
		}
	}
	if !hasSourceRule {
		return true, nil
	}
	return false, nil
}

func truncateExcerpt(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if maxChars <= 0 {
		return ""
	}
	if len(s) <= maxChars {
		return s
	}
	count := 0
	for idx := range s {
		if count == maxChars {
			return s[:idx] + "…"
		}
		count++
	}
	return s
}
