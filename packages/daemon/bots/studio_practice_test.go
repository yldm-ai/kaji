//go:build !js

package bots

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDailyPracticeSchedule(t *testing.T) {
	s, _ := newTestBotsService(t)
	today := time.Date(2026, 12, 31, 17, 0, 0, 0, time.Local)
	step := func(at time.Time, want int) []protocol.BotItem {
		t.Helper()
		if err := s.practiceStep(at); err != nil {
			t.Fatal(err)
		}
		list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(list) != want {
			t.Fatalf("at %s: %d items, expected %d: %v", at, len(list), want, err)
		}
		return list
	}
	step(today, 0)
	s.deps.StudioPractice = true
	s.SetAppLanguage("en")
	day := step(today, len(protocol.StudioCycle))
	step(today, len(protocol.StudioCycle))
	tomorrow := today.Add(16 * time.Hour)
	step(tomorrow, len(protocol.StudioCycle))
	for _, it := range day {
		it.Status = protocol.BotItemClosed
		it.Studio.Phase = "review"
		if _, err := s.deps.Store.SaveBotItem(it); err != nil {
			t.Fatal(err)
		}
	}
	step(today, len(protocol.StudioCycle))
	step(tomorrow.Add(-time.Minute), len(protocol.StudioCycle))
	op, err := s.StudioOperations()
	if err != nil || !op.Practice || op.Limits.DailyTurns != 40 {
		t.Fatal("missing practice defaults", err)
	}
	set := func(turns int, paused bool) {
		t.Helper()
		op.Limits.DailyTurns, op.Limits.PracticePaused = turns, paused
		op.Limits, err = s.SetStudioLimits(op.Limits)
		if err != nil {
			t.Fatal(err)
		}
	}
	set(40, true)
	step(tomorrow, len(protocol.StudioCycle))
	set(practiceTurns-1, false)
	step(tomorrow, len(protocol.StudioCycle))
	set(40, false)
	step(tomorrow, 2*len(protocol.StudioCycle))
	step(tomorrow, 2*len(protocol.StudioCycle))
	staff, err := s.StudioStaff()
	if err != nil || len(staff) != len(protocol.StudioCycle) {
		t.Fatalf("duplicated leads %d: %v", len(staff), err)
	}
}

func TestDailyPracticePreservesApproval(t *testing.T) {
	s, _ := newTestBotsService(t)
	s.deps.StudioPractice = true
	s.SetAppLanguage("en")
	now := time.Now()
	if err := s.practiceStep(now); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list {
		m := it.Studio
		if m.Stage != 5 {
			continue
		}
		it.Status = protocol.BotItemNeedsYou
		it.Summary = "checked"
		m.Phase, m.Decision = "review", "escalate"
		for _, reason := range []string{"owner", "budget", "project", "other"} {
			m.OwnerReview = reason == "owner"
			m.DecisionReason, m.ProjectID = "", ""
			if reason == "budget" {
				m.DecisionReason = "daily turn limit reached"
			}
			if reason == "project" {
				m.ProjectID = "real-project"
			}
			if reason == "other" {
				m.Cycle = "cycle-manual"
			}
			if _, err = s.deps.Store.SaveBotItem(it); err != nil {
				t.Fatal(err)
			}
			if err = s.practiceStep(now); err != nil {
				t.Fatal(err)
			}
			cur, ok, err := s.deps.Store.GetBotItem(it.ID)
			if !ok || err != nil || cur.Status != protocol.BotItemNeedsYou {
				t.Fatalf("lost %s approval", reason)
			}
		}
		return
	}
	t.Fatal("release stage missing")
}

// A company without a work language rehearses in the language of the app that connected last, and the first rehearsal waits for one to connect.
func TestPracticeSpeaksTheLanguageOfTheApp(t *testing.T) {
	s, _ := newTestBotsService(t)
	s.deps.StudioPractice = true
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.Local)
	open := func(language string) {
		t.Helper()
		if err := s.practiceStep(now); err != nil {
			t.Fatal(err)
		}
		list, err := s.ListItems(protocol.BotItemListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if language == "" {
			if len(list) != 0 {
				t.Fatalf("%d orders before an app connected", len(list))
			}
			return
		}
		brief, objective := practiceScript(protocol.StudioProfile{Kind: protocol.StudioKindGame, Language: language}, now.YearDay())
		if len(list) != len(protocol.StudioCycle) {
			t.Fatalf("%s: %d orders", language, len(list))
		}
		for _, it := range list {
			if it.Title != brief || it.Studio.Language != language {
				t.Fatalf("%s: %q in %q, want %q", language, it.Title, it.Studio.Language, brief)
			}
			if m := it.Studio.Mandate; m != nil && m.Objective != objective {
				t.Fatalf("%s: objective %q", language, m.Objective)
			}
			it.Status, it.Studio.Phase = protocol.BotItemClosed, "review"
			if _, err := s.deps.Store.SaveBotItem(it); err != nil {
				t.Fatal(err)
			}
		}
		now = now.AddDate(0, 0, 1)
	}
	open("")
	s.SetAppLanguage("ja")
	open("ja")
	s.SetAppLanguage("zh-Hans")
	open("zh-Hans")
	// After a restart, before an app is back.
	s.appLanguage.Store(nil)
	open("zh-Hans")
	// An app from before it said its language, and one in a language there is no rehearsal in.
	s.SetAppLanguage("")
	open("en")
	s.SetAppLanguage("fr")
	open("en")
	setProfile(t, s, func(p *protocol.StudioProfile) { p.Language = "ja" })
	open("ja")
}
