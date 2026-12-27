package state

import "github.com/nsgo-dev/nsgo/core"

// OffersStudio reports whether the user can open Kaji Studio from here (tracked). It is an app for macOS only, so Kaji on any other system neither shows nor names it. Kaji Studio itself has its office wherever it runs, as its scenarios do on Linux.
func (s *AppState) OffersStudio() bool {
	return s.Shell.LaunchStudio == nil || s.Scope.Env().OS() == core.OSMacOS
}

// OpenStudio opens the office: Kaji Studio from Kaji, whose window stays where it is, and the page of the office in Kaji Studio.
func (s *AppState) OpenStudio() {
	if launch := s.Shell.LaunchStudio; launch != nil {
		launch()
		return
	}
	s.ActiveNav.Set(NavStudio)
}

// OpenMission opens the mission item where the user decides on it: in the office, or on a system without Kaji Studio among the work of the bot that leads it.
func (s *AppState) OpenMission(item string) {
	if core.Untracked(s.Scope, s.OffersStudio) {
		s.OpenStudio()
		return
	}
	for _, it := range s.Bots.StudioItems.GetUntracked() {
		if it.ID == item {
			s.Bots.ActiveTab.Set(BotTabItems)
			s.Bots.SelectBot(it.BotID)
			return
		}
	}
	s.ActiveNav.Set(NavBotHub)
}
