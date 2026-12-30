package protocol

import "testing"

func TestRolloutEventsSayItPlainly(t *testing.T) {
	pulls := []RolloutPullRequest{{Number: 743}, {Number: 742}}
	live := RolloutHost{Name: "studio", State: RolloutHostLive, Version: "0.2.0.201"}
	laptop := RolloutHost{Name: "laptop", State: RolloutHostWaiting, Version: "0.2.0.200", Reason: "it is offline"}
	for _, c := range []struct {
		event, want string
		everywhere  bool
		r           HookRollout
	}{
		{HookRolloutBuildStarted, "Building b4a57b91 with #743, #742.", false, HookRollout{Commit: "b4a57b91d3ee", PullRequests: pulls}},
		{HookRolloutBuildFailed, "The build of b4a57b91 failed, so no host gets it with #743, #742. Reason: go vet: broken.", false, HookRollout{Commit: "b4a57b91d3ee", PullRequests: pulls, Error: "go vet:\n broken"}},
		{HookRolloutHostRolled, "studio runs 0.2.0.201, before 0.2.0.200 with #743. It is live on 1 of 2 hosts: laptop is waiting (runs 0.2.0.200; it is offline).", false,
			HookRollout{Version: "0.2.0.201", PullRequests: pulls[:1], Host: &RolloutHost{Name: "studio", Version: "0.2.0.201", PreviousVersion: "0.2.0.200"}, Hosts: []RolloutHost{live, laptop}}},
		{HookRolloutHostRolled, "studio runs 0.2.0.200, before 0.2.0.190. It no longer has #743, #742: the version is built from an older commit.", false,
			HookRollout{Version: "0.2.0.200", LostPullRequests: pulls, Host: &RolloutHost{Name: "studio", Version: "0.2.0.200", PreviousVersion: "0.2.0.190"}}},
		{HookRolloutHostFailed, "studio went back from 0.2.0.201 to 0.2.0.200. Reason: it crashed.", false, HookRollout{Version: "0.2.0.201", Error: "it crashed", Host: &RolloutHost{Name: "studio", Version: "0.2.0.200", RolledBack: true}}},
		{HookRolloutHostFailed, "studio could not take 0.2.0.201 and still runs 0.2.0.200. Reason: no space.", false, HookRollout{Version: "0.2.0.201", Error: "no space", Host: &RolloutHost{Name: "studio", Version: "0.2.0.200"}}},
		{HookRolloutDone, "The rollout of 0.2.0.201 with #743, #742 is done. It is live on all 2 hosts.", true, HookRollout{Version: "0.2.0.201", PullRequests: pulls, Hosts: []RolloutHost{live, live}}},
		{HookRolloutFailed, "The rollout of 0.2.0.201 stopped at studio, which went back to 0.2.0.200. Reason: it hangs.", false, HookRollout{Version: "0.2.0.201", Error: "it hangs", Host: &RolloutHost{Name: "studio", Version: "0.2.0.200", RolledBack: true}}},
		{HookReleasePublished, "0.2.0.201 is published as a release with #743, #742.", false, HookRollout{Version: "0.2.0.201", PullRequests: pulls}},
	} {
		c.r.Describe(c.event)
		if c.r.Summary != c.want || c.r.LiveEverywhere != c.everywhere {
			t.Errorf("%s: %q, everywhere %v\nwant %q, %v", c.event, c.r.Summary, c.r.LiveEverywhere, c.want, c.everywhere)
		}
	}
}

func TestClientRolloutEventsSayItPlainly(t *testing.T) {
	pulls := []RolloutPullRequest{{Number: 1910}, {Number: 1911}}
	for _, c := range []struct {
		event, want string
		r           HookRollout
	}{
		{
			HookRolloutBuildStarted,
			"Building iOS phone client 0.2.4 (2417) with #1910, #1911.",
			HookRollout{Client: "ios", Version: "0.2.4", BuildNumber: 2417, PullRequests: pulls},
		},
		{
			HookRolloutBuildStarted,
			"Checking iOS phone client 0.2.4 (2417) with #1910, #1911 (dry run).",
			HookRollout{Client: "ios", Version: "0.2.4", BuildNumber: 2417, PullRequests: pulls, DryRun: true},
		},
		{
			HookRolloutBuildFailed,
			"The iOS phone client rollout of 0.2.4 (2417) stopped before upload with #1910, #1911. Reason: acceptance.json is missing.",
			HookRollout{Client: "ios", Version: "0.2.4", BuildNumber: 2417, PullRequests: pulls, Error: "acceptance.json is missing"},
		},
		{
			HookRolloutDone,
			"iOS phone client 0.2.4 (2417) is on TestFlight (VALID, IN_BETA_TESTING) with #1910, #1911.",
			HookRollout{Client: "ios", Version: "0.2.4", BuildNumber: 2417, ProcessingState: "VALID", TestFlightState: "IN_BETA_TESTING", PullRequests: pulls},
		},
		{
			HookRolloutDone,
			"Dry run passed for iOS phone client 0.2.4 (2417) with #1910, #1911; upload skipped.",
			HookRollout{Client: "ios", Version: "0.2.4", BuildNumber: 2417, PullRequests: pulls, DryRun: true},
		},
		{
			HookRolloutFailed,
			"The iOS phone client rollout of 0.2.4 (2417) failed (INVALID). Reason: TestFlight build 2417 processing failed.",
			HookRollout{Client: "ios", Version: "0.2.4", BuildNumber: 2417, ProcessingState: "INVALID", Error: "TestFlight build 2417 processing failed"},
		},
		{
			HookRolloutDone,
			"The desktop app rollout of 0.2.4.113 is done.",
			HookRollout{Client: "desktop", Version: "0.2.4.113"},
		},
		{
			HookRolloutBuildFailed,
			"The Kaji Muse rollout of 0.1.0.100 stopped before upload. Reason: a test failed.",
			HookRollout{Client: "muse", Version: "0.1.0.100", Error: "a test failed"},
		},
	} {
		c.r.Describe(c.event)
		if c.r.Summary != c.want || c.r.LiveEverywhere {
			t.Errorf("%s: got %q (everywhere=%v), want %q", c.event, c.r.Summary, c.r.LiveEverywhere, c.want)
		}
	}
}
