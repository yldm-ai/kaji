//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/hosts"
	"github.com/yldm-ai/kaji/apps/internal/uitest/navigation"
	"github.com/yldm-ai/kaji/apps/internal/uitest/settings"
	"github.com/yldm-ai/kaji/apps/internal/uitest/workspaces"
	"github.com/yldm-ai/kaji/apps/studio/internal/uitest"
)

// NSGo discovers native tests in the app package. Each entry runs the same scenario on the native and headless hosts.

func TestKajiStudioHostSwitch(t *testing.T) { hosts.StudioHostSwitch(t) }

func TestKajiAttentionNotificationRouting(t *testing.T) { navigation.AttentionNotificationRouting(t) }
func TestKajiHideTools(t *testing.T)                    { navigation.HideTools(t) }
func TestKajiSidebarStatus(t *testing.T)                { navigation.SidebarStatus(t) }
func TestKajiSidebarModeMigration(t *testing.T)         { navigation.SidebarModeMigration(t) }

func TestKajiFirstRunOnboarding(t *testing.T)          { settings.FirstRunOnboarding(t) }
func TestKajiFirstRunLanguage(t *testing.T)            { settings.FirstRunLanguage(t) }
func TestKajiFirstRunCompany(t *testing.T)             { settings.FirstRunCompany(t) }
func TestKajiFirstRunCompanyNarrow(t *testing.T)       { settings.FirstRunCompanyNarrow(t) }
func TestKajiFirstRunExistingUserCompany(t *testing.T) { settings.ExistingUserCompany(t) }
func TestKajiFirstRunCompanyConflict(t *testing.T)     { settings.FirstRunCompanyConflict(t) }
func TestKajiFirstRunCompanyOnNewHost(t *testing.T)    { settings.CompanyOnNewHost(t) }
func TestKajiSettingsRegroup(t *testing.T)             { settings.SettingsRegroup(t) }
func TestKajiSettingsDisclosure(t *testing.T)          { settings.SettingsDisclosure(t) }
func TestKajiInterfaceSize(t *testing.T)               { settings.InterfaceSize(t) }

func TestKajiDesignNavigation(t *testing.T) { workspaces.DesignNavigation(t) }

func TestKajiInteractionMotion(t *testing.T) { workspaces.InteractionMotion(t) }

func TestKajiIdleScreens(t *testing.T)        { navigation.IdleScreens(t) }
func TestKajiDisplaySleep(t *testing.T)       { navigation.DisplaySleep(t) }
func TestKajiStudioTeam(t *testing.T)         { navigation.StudioTeam(t) }
func TestKajiStudioFloors(t *testing.T)       { navigation.StudioFloors(t) }
func TestKajiStudioReactions(t *testing.T)    { uitest.StudioReactions(t) }
func TestKajiStudioPractice(t *testing.T)     { navigation.StudioPractice(t) }
func TestKajiStudioStrategy(t *testing.T)     { navigation.StudioStrategy(t) }
func TestKajiStudioManaged(t *testing.T)      { navigation.StudioManaged(t) }
func TestKajiStudioCycle(t *testing.T)        { navigation.StudioCycle(t) }
func TestKajiStudioCompany(t *testing.T)      { navigation.StudioCompany(t) }
func TestKajiStudioAtrium(t *testing.T)       { navigation.StudioAtrium(t) }
func TestKajiStudioPinch(t *testing.T)        { uitest.StudioPinch(t) }
func TestKajiStudioGame(t *testing.T)         { navigation.StudioGame(t) }
func TestKajiStudioDecisions(t *testing.T)    { navigation.StudioDecisions(t) }
func TestKajiStudioOffice(t *testing.T)       { navigation.StudioOffice(t) }
func TestKajiStudioSmallCompany(t *testing.T) { navigation.StudioSmallCompany(t) }
func TestKajiStudioDelivery(t *testing.T)     { navigation.StudioDelivery(t) }
func TestKajiStudioLiveCodex(t *testing.T)    { navigation.StudioLiveCodex(t) }
func TestKajiStudioRecovery(t *testing.T)     { navigation.StudioRecovery(t) }
func TestKajiStudioProject(t *testing.T)      { navigation.StudioProject(t) }
func TestKajiCity(t *testing.T)               { navigation.City(t) }
func TestKajiBeach(t *testing.T)              { navigation.Beach(t) }
func TestKajiCampusGate(t *testing.T)         { navigation.CampusGate(t) }
func TestKajiCampusWalk(t *testing.T)         { navigation.CampusWalk(t) }
func TestKajiCampusStars(t *testing.T)        { navigation.CampusStars(t) }
func TestKajiCampusQuest(t *testing.T)        { navigation.CampusQuest(t) }
func TestKajiJournalReturn(t *testing.T)      { navigation.JournalReturn(t) }
func TestKajiCampus(t *testing.T)             { navigation.Campus(t) }
func TestKajiCampusEquipment(t *testing.T)    { navigation.CampusEquipment(t) }
