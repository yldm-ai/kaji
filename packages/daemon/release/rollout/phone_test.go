//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type phoneTestRepo struct {
	t      *testing.T
	remote string
	work   string
}

func newPhoneTestRepo(t *testing.T) *phoneTestRepo {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	work := filepath.Join(root, "work")

	runGit(t, root, "init", "--bare", "--initial-branch=main", remote)
	runGit(t, root, "clone", remote, work)
	runGit(t, work, "config", "user.name", "Test")
	runGit(t, work, "config", "user.email", "test@example.invalid")

	repoRoot := findRepoRoot(t)
	for _, script := range []string{"phone-ui-files.sh", "phone-accepted.sh", "phone-version.sh"} {
		src := filepath.Join(repoRoot, ".github", "scripts", script)
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		dst := filepath.Join(work, ".github", "scripts", script)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	r := &phoneTestRepo{t: t, remote: remote, work: work}
	r.writeFile("apps/companion/nsgo.yaml", "name: kaji\nversion: 0.2.4\n")
	r.writeFile("apps/companion/main.go", "package main\nfunc main() {}\n")
	r.writeFile("apps/go.mod", "module example.com/apps\n")
	r.writeFile("apps/go.sum", "\n")
	r.writeFile("server/main.go", "package server\n")
	baseSHA := r.commit("Initial release")
	runGit(t, work, "tag", "v0.2.4.100")

	// Record last-build pointing to the initial baseline commit with build number 1.
	r.writeFile("apps/companion/acceptance/last-build", "1 "+baseSHA+"\n")
	r.commit("Record baseline last-build")
	r.push()
	return r
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".github", "scripts", "phone-accepted.sh")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repository root")
		}
		dir = parent
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *phoneTestRepo) writeFile(rel, content string) {
	r.t.Helper()
	full := filepath.Join(r.work, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *phoneTestRepo) commit(msg string) string {
	r.t.Helper()
	runGit(r.t, r.work, "add", "-A")
	runGit(r.t, r.work, "commit", "-m", msg)
	return runGit(r.t, r.work, "rev-parse", "HEAD")
}

func (r *phoneTestRepo) push() {
	r.t.Helper()
	runGit(r.t, r.work, "push", "--tags", "origin", "main")
}

func (r *phoneTestRepo) uiHash(commit string) string {
	r.t.Helper()
	cmd := exec.Command("bash", filepath.Join(r.work, ".github", "scripts", "phone-ui-files.sh"), "--hash", commit)
	cmd.Dir = r.work
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("phone-ui-files.sh --hash: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *phoneTestRepo) writeAcceptance(commit string, changes []string) string {
	r.t.Helper()
	uiHash := r.uiHash(commit)
	// Write a non-empty >=1000 byte dummy PNG payload for the acceptance gate.
	img := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 200)
	fullImg := filepath.Join(r.work, "apps", "companion", "acceptance", "screen.png")
	if err := os.MkdirAll(filepath.Dir(fullImg), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(fullImg, img, 0o644); err != nil {
		r.t.Fatal(err)
	}
	rec := map[string]any{
		"ui":     uiHash,
		"commit": commit,
		"device": "iPhone 18 Pro, iOS 27.0",
		"date":   "2026-12-30",
		"checks": []map[string]any{
			{
				"what":        "Phone shell renders and opens connect dialog",
				"changes":     changes,
				"steps":       []string{"Launched companion app", "Tapped Add host"},
				"result":      "PASS",
				"screenshots": []string{"screen.png"},
			},
		},
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		r.t.Fatal(err)
	}
	r.writeFile("apps/companion/acceptance/acceptance.json", string(raw)+"\n")
	sha := r.commit("Accept phone UI in simulator")
	r.push()
	return sha
}

func TestPhoneRunnerSkipsNonPhoneChanges(t *testing.T) {
	repo := newPhoneTestRepo(t)
	repo.writeFile("server/main.go", "package server\nconst v = 2\n")
	repo.commit("Update daemon server (#1901)")
	repo.push()

	var simCalls, buildCalls, uploadCalls int
	dir := t.TempDir()
	runner := &PhoneRunner{
		Dir: dir,
		Source: &PhoneSource{
			URL:       "file://" + repo.remote,
			Branch:    "main",
			Dir:       dir,
			RequireCI: false,
			RunSimulator: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
				simCalls++
				return PhoneSimulatorResult{Passed: true, Screenshots: []string{"phone/unpaired.png"}}, nil
			},
			BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
				buildCalls++
				return "/tmp/app.ipa", nil
			},
			UploadTestFlight: func(context.Context, string, string) error {
				uploadCalls++
				return nil
			},
		},
	}

	ro, err := runner.Now(context.Background())
	if err != nil {
		t.Fatalf("Now: %v", err)
	}
	if ro.Phase != PhonePhaseSkipped {
		t.Fatalf("phase = %q, want %q", ro.Phase, PhonePhaseSkipped)
	}
	if simCalls != 0 || buildCalls != 0 || uploadCalls != 0 {
		t.Fatalf("non-phone change triggered work: sim=%d build=%d upload=%d", simCalls, buildCalls, uploadCalls)
	}
}

func TestPhoneRunnerRefusesUnacceptedUI(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		name := "live"
		if dryRun {
			name = "dry_run"
		}
		t.Run(name, func(t *testing.T) {
			repo := newPhoneTestRepo(t)
			repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"new ui\") }\n")
			repo.commit("Change phone shell (#1910)")
			repo.push()

			var simCalls, buildCalls, uploadCalls int
			var events []protocol.HookRollout
			var eventTypes []string
			dir := t.TempDir()
			runner := &PhoneRunner{
				Dir:    dir,
				DryRun: dryRun,
				Source: &PhoneSource{
					URL:       "file://" + repo.remote,
					Branch:    "main",
					Dir:       dir,
					RequireCI: false,
					RunSimulator: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
						simCalls++
						return PhoneSimulatorResult{Passed: true, Screenshots: []string{"phone/unpaired.png"}}, nil
					},
					BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
						buildCalls++
						return "/tmp/app.ipa", nil
					},
					UploadTestFlight: func(context.Context, string, string) error {
						uploadCalls++
						return nil
					},
				},
				Tell: func(evType string, r protocol.HookRollout) {
					r.Describe(evType)
					eventTypes = append(eventTypes, evType)
					events = append(events, r)
				},
			}

			ro, err := runner.Now(context.Background())
			if err != nil {
				t.Fatalf("Now returned unexpected error: %v", err)
			}
			if ro.Phase != PhonePhaseFailed {
				t.Fatalf("phase = %q, want %q", ro.Phase, PhonePhaseFailed)
			}
			if !strings.Contains(ro.Error, "acceptance.json is missing") {
				t.Fatalf("error = %q, want mention of missing acceptance.json", ro.Error)
			}
			if simCalls != 0 || buildCalls != 0 || uploadCalls != 0 {
				t.Fatalf("unaccepted UI ran downstream stages: sim=%d build=%d upload=%d", simCalls, buildCalls, uploadCalls)
			}
			if len(eventTypes) < 2 || eventTypes[len(eventTypes)-1] != protocol.HookRolloutBuildFailed {
				t.Fatalf("events = %v, want final %s", eventTypes, protocol.HookRolloutBuildFailed)
			}
			if got := events[len(events)-1].Summary; !strings.Contains(got, "stopped before upload") {
				t.Fatalf("summary = %q, want plain refusal before upload", got)
			}
		})
	}
}

func TestPhoneRunnerBlocksUploadWhenSimulatorFailsOrLacksScreenshots(t *testing.T) {
	cases := []struct {
		name string
		sim  func(context.Context, string, string, int) (PhoneSimulatorResult, error)
	}{
		{
			name: "simulator_error",
			sim: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
				return PhoneSimulatorResult{Passed: false, Detail: "tap failed"}, errors.New("tap failed")
			},
		},
		{
			name: "missing_screenshots",
			sim: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
				return PhoneSimulatorResult{Passed: true, Screenshots: nil}, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newPhoneTestRepo(t)
			repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"v2\") }\n")
			c := repo.commit("Update phone UI (#1912)")
			repo.push()
			repo.writeAcceptance(c, []string{"#1912"})

			var buildCalls, uploadCalls int
			dir := t.TempDir()
			runner := &PhoneRunner{
				Dir: dir,
				Source: &PhoneSource{
					URL:          "file://" + repo.remote,
					Branch:       "main",
					Dir:          dir,
					RequireCI:    false,
					RunSimulator: tc.sim,
					BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
						buildCalls++
						return "/tmp/app.ipa", nil
					},
					UploadTestFlight: func(context.Context, string, string) error {
						uploadCalls++
						return nil
					},
				},
			}

			ro, err := runner.Now(context.Background())
			if err != nil {
				t.Fatalf("Now: %v", err)
			}
			if ro.Phase != PhonePhaseFailed {
				t.Fatalf("phase = %q, want %q", ro.Phase, PhonePhaseFailed)
			}
			if buildCalls != 0 || uploadCalls != 0 {
				t.Fatalf("simulator failure allowed store build/upload: build=%d upload=%d", buildCalls, uploadCalls)
			}
		})
	}
}

func TestPhoneRunnerEndToEndAcceptedBuildAndTestFlightStatus(t *testing.T) {
	repo := newPhoneTestRepo(t)
	repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"accepted ui\") }\n")
	c := repo.commit("Polish phone workspace view (#1920)")
	repo.push()
	repo.writeAcceptance(c, []string{"#1920"})

	var order []string
	var builtVer PhoneVersion
	var events []struct {
		typ string
		r   protocol.HookRollout
	}

	dir := t.TempDir()
	runner := &PhoneRunner{
		Dir: dir,
		Source: &PhoneSource{
			URL:       "file://" + repo.remote,
			Branch:    "main",
			Dir:       dir,
			RequireCI: true,
			RunSimulator: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
				order = append(order, "simulator")
				return PhoneSimulatorResult{
					Passed:      true,
					Screenshots: []string{"phone/unpaired.png", "phone/connect.png"},
					DurationSec: 12,
				}, nil
			},
			CheckClients: func(context.Context, string, string) error {
				order = append(order, "clients-ci")
				return nil
			},
			BuildStore: func(_ context.Context, _ string, v PhoneVersion, _ int) (string, error) {
				order = append(order, "build-store")
				builtVer = v
				return "/tmp/kaji.ipa", nil
			},
			UploadTestFlight: func(context.Context, string, string) error {
				order = append(order, "upload")
				return nil
			},
			VerifyTestFlight: func(_ context.Context, _ string, expectedBuild int) (PhoneTestFlightResult, error) {
				order = append(order, "verify")
				return PhoneTestFlightResult{
					AppID:           "app-1",
					BundleID:        "dev.yldm.kaji.companion",
					Version:         "0.2.4",
					BuildNumber:     expectedBuild,
					ProcessingState: "VALID",
					TestFlightState: "IN_BETA_TESTING",
				}, nil
			},
		},
		Tell: func(evType string, r protocol.HookRollout) {
			r.Describe(evType)
			events = append(events, struct {
				typ string
				r   protocol.HookRollout
			}{evType, r})
		},
	}

	ro, err := runner.Now(context.Background())
	if err != nil {
		t.Fatalf("Now: %v", err)
	}
	if ro.Phase != PhonePhaseDone {
		t.Fatalf("phase = %q (err=%q), want %q", ro.Phase, ro.Error, PhonePhaseDone)
	}
	wantOrder := []string{"simulator", "clients-ci", "build-store", "upload", "verify"}
	if strings.Join(order, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("stage order = %v, want %v", order, wantOrder)
	}
	// Minor-only rule: marketing version stays 0.2.4 while build number increments above 1.
	if builtVer.Version != "0.2.4" || builtVer.BuildNumber <= 1 || builtVer.DesktopVersion != "0.2.4.100" {
		t.Fatalf("built version = %+v, want 0.2.4 (>1) paired with 0.2.4.100", builtVer)
	}
	if ro.TestFlight == nil || ro.TestFlight.ProcessingState != "VALID" || ro.TestFlight.TestFlightState != "IN_BETA_TESTING" || ro.TestFlight.BuildNumber != builtVer.BuildNumber {
		t.Fatalf("testflight = %+v", ro.TestFlight)
	}
	if len(events) != 2 || events[0].typ != protocol.HookRolloutBuildStarted || events[1].typ != protocol.HookRolloutDone {
		t.Fatalf("events = %+v", events)
	}
	wantSummary := fmt.Sprintf("iOS phone client 0.2.4 (%d) is on TestFlight (VALID, IN_BETA_TESTING) with #1920.", builtVer.BuildNumber)
	if events[1].r.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", events[1].r.Summary, wantSummary)
	}

	// Re-running after an unrelated daemon commit skips because the phone UI hash already shipped.
	repo.writeFile("server/main.go", "package server\nconst v = 99\n")
	repo.commit("Daemon-only tweak (#1921)")
	repo.push()
	order = nil
	ro2, err := runner.Now(context.Background())
	if err != nil {
		t.Fatalf("second Now: %v", err)
	}
	if ro2.Phase != PhonePhaseSkipped || len(order) != 0 {
		t.Fatalf("unrelated commit after upload: phase=%q stages=%v, want skipped with no stages", ro2.Phase, order)
	}
}

func TestPhoneRunnerDryRunPassesGateWithoutUploading(t *testing.T) {
	repo := newPhoneTestRepo(t)
	repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"dry run ok\") }\n")
	c := repo.commit("Update companion button (#1925)")
	repo.push()
	repo.writeAcceptance(c, []string{"#1925"})

	var simCalls, buildCalls, uploadCalls, verifyCalls int
	dir := t.TempDir()
	runner := &PhoneRunner{
		Dir:    dir,
		DryRun: true,
		Source: &PhoneSource{
			URL:       "file://" + repo.remote,
			Branch:    "main",
			Dir:       dir,
			RequireCI: false,
			RunSimulator: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
				simCalls++
				return PhoneSimulatorResult{Passed: true, Screenshots: []string{"phone/unpaired.png"}}, nil
			},
			BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
				buildCalls++
				return "/tmp/kaji.ipa", nil
			},
			UploadTestFlight: func(context.Context, string, string) error {
				uploadCalls++
				return nil
			},
			VerifyTestFlight: func(context.Context, string, int) (PhoneTestFlightResult, error) {
				verifyCalls++
				return PhoneTestFlightResult{}, nil
			},
		},
	}

	ro, err := runner.Now(context.Background())
	if err != nil {
		t.Fatalf("Now: %v", err)
	}
	if ro.Phase != PhonePhaseDryRun || !ro.DryRun {
		t.Fatalf("got phase=%q dryRun=%v, want dry_run", ro.Phase, ro.DryRun)
	}
	if simCalls != 1 || buildCalls != 0 || uploadCalls != 0 || verifyCalls != 0 {
		t.Fatalf("dry-run calls: sim=%d build=%d upload=%d verify=%d", simCalls, buildCalls, uploadCalls, verifyCalls)
	}
}

func TestPhoneRunnerCoalescesRapidMerges(t *testing.T) {
	repo := newPhoneTestRepo(t)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

	var builtCommits []string
	dir := t.TempDir()
	runner := &PhoneRunner{
		Dir:   dir,
		Quiet: 2 * time.Minute,
		Limit: 10 * time.Minute,
		NowFn: func() time.Time { return now },
		Source: &PhoneSource{
			URL:       "file://" + repo.remote,
			Branch:    "main",
			Dir:       dir,
			RequireCI: false,
			RunSimulator: func(_ context.Context, _ string, commit string, _ int) (PhoneSimulatorResult, error) {
				builtCommits = append(builtCommits, commit)
				return PhoneSimulatorResult{Passed: true, Screenshots: []string{"phone/unpaired.png"}}, nil
			},
			BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
				return "/tmp/app.ipa", nil
			},
			UploadTestFlight: func(context.Context, string, string) error { return nil },
			VerifyTestFlight: func(_ context.Context, _ string, buildNum int) (PhoneTestFlightResult, error) {
				return PhoneTestFlightResult{BuildNumber: buildNum, ProcessingState: "VALID", TestFlightState: "IN_BETA_TESTING"}, nil
			},
		},
	}

	// Initial poll sets Head baseline.
	if err := runner.step(context.Background()); err != nil {
		t.Fatalf("baseline step: %v", err)
	}

	// Merge 1 at T+0.
	repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"m1\") }\n")
	c1 := repo.commit("Merge 1 (#1930)")
	repo.push()
	if err := runner.step(context.Background()); err != nil {
		t.Fatalf("step 1: %v", err)
	}
	if len(builtCommits) != 0 {
		t.Fatalf("expected coalesce wait after merge 1, got %v", builtCommits)
	}

	// Merge 2 at T+1m (before 2m quiet period elapses) + acceptance.
	now = now.Add(time.Minute)
	repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"m2\") }\n")
	c2 := repo.commit("Merge 2 (#1931)")
	repo.push()
	c3 := repo.writeAcceptance(c2, []string{"#1930", "#1931"})
	_ = c1
	if err := runner.step(context.Background()); err != nil {
		t.Fatalf("step 2: %v", err)
	}
	if len(builtCommits) != 0 {
		t.Fatalf("expected coalesce wait after merge 2, got %v", builtCommits)
	}

	// Advance past 2m quiet period: only the latest coalesced commit builds once.
	now = now.Add(2*time.Minute + time.Second)
	if err := runner.step(context.Background()); err != nil {
		t.Fatalf("step 3: %v", err)
	}
	if len(builtCommits) != 1 || builtCommits[0] != c3 {
		t.Fatalf("built commits = %v, want single coalesced commit %s", builtCommits, c3)
	}
}

func TestPhoneRunnerRespectsMinorOnlyBuildNumberRule(t *testing.T) {
	repo := newPhoneTestRepo(t)
	repo.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"v3\") }\n")
	c := repo.commit("Phone tweak (#1940)")
	repo.push()
	repo.writeAcceptance(c, []string{"#1940"})

	dir := t.TempDir()
	// Pre-seed state as if build 9999 was already uploaded on version 0.2.4.
	if err := devrelease.WriteJSON(phoneStatePath(dir), PhoneState{
		LastVersion:     "0.2.4",
		LastBuildNumber: 9999,
	}); err != nil {
		t.Fatal(err)
	}

	var buildCalls int
	runner := &PhoneRunner{
		Dir: dir,
		Source: &PhoneSource{
			URL:       "file://" + repo.remote,
			Branch:    "main",
			Dir:       dir,
			RequireCI: false,
			BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
				buildCalls++
				return "/tmp/app.ipa", nil
			},
		},
	}

	ro, err := runner.Now(context.Background())
	if err != nil {
		t.Fatalf("Now: %v", err)
	}
	if ro.Phase != PhonePhaseFailed || !strings.Contains(ro.Error, "not above the last uploaded TestFlight build 9999") {
		t.Fatalf("got phase=%q err=%q, want monotonic build number refusal", ro.Phase, ro.Error)
	}
	if buildCalls != 0 {
		t.Fatalf("expected 0 build calls, got %d", buildCalls)
	}
}

// The simulator run neither waits for a server build nor holds one back. Only the store build shares the build slot with it.
func TestPhoneSimulatorRunsBesideAServerRollout(t *testing.T) {
	slots := t.TempDir()
	server := &devrelease.BuildSlotPool{Dir: slots, Limit: 1, Poll: 10 * time.Millisecond}
	take := func(when string) *devrelease.BuildSlot {
		t.Helper()
		slot, ok, err := server.TryAcquire("server-rollout")
		if err != nil || !ok {
			t.Fatalf("a server build gets no slot %s: %t, %v", when, ok, err)
		}
		return slot
	}
	phone := &PhoneSource{
		BuildSlots: &devrelease.BuildSlotPool{Dir: slots, Limit: 1, Poll: 10 * time.Millisecond},
		RunSimulator: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
			take("while the simulator runs").Release()
			return PhoneSimulatorResult{Passed: true}, nil
		},
		BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
			if slot, ok, err := server.TryAcquire("server-rollout"); ok || err != nil {
				slot.Release()
				t.Errorf("a server build got the slot of the store build: %v", err)
			}
			return "kaji.ipa", nil
		},
	}
	if _, err := phone.runSimulatorGate(t.Context(), "", "abc12345"); err != nil {
		t.Fatal(err)
	}

	slot := take("before the phone's rollout")
	phone.RunSimulator = func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
		return PhoneSimulatorResult{Passed: true}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := phone.runSimulatorGate(ctx, "", "abc12345"); err != nil {
		t.Errorf("the simulator waits for a server build: %v", err)
	}
	if _, err := phone.buildStorePackage(ctx, "", PhoneVersion{}, "abc12345"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the store build ran beside a server build: %v", err)
	}
	slot.Release()
	if _, err := phone.buildStorePackage(t.Context(), "", PhoneVersion{}, "abc12345"); err != nil {
		t.Error(err)
	}
}

func TestParseTestFlightStatus(t *testing.T) {
	t.Run("ready_valid_in_beta_testing", func(t *testing.T) {
		raw := []byte(`{
			"version": 1,
			"appStore": {
				"app": {"id": "123", "bundleId": "dev.yldm.kaji.companion"},
				"latestBuild": {"id": "b1", "version": "0.2.4", "buildNumber": "2417", "processingState": "VALID"},
				"testFlight": {"internalBuildState": "IN_BETA_TESTING", "externalBuildState": "READY_FOR_BETA_SUBMISSION"}
			}
		}`)
		res, ready, err := ParseTestFlightStatus(raw, 2417)
		if err != nil || !ready {
			t.Fatalf("got (%+v, ready=%v, err=%v), want ready", res, ready, err)
		}
		if res.BuildNumber != 2417 || res.ProcessingState != "VALID" || res.TestFlightState != "IN_BETA_TESTING" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("older_build_still_latest_waits", func(t *testing.T) {
		raw := []byte(`{
			"appStore": {
				"latestBuild": {"buildNumber": "2388", "processingState": "VALID"},
				"testFlight": {"internalBuildState": "IN_BETA_TESTING"}
			}
		}`)
		_, ready, err := ParseTestFlightStatus(raw, 2417)
		if err != nil || ready {
			t.Fatalf("expected wait for newer build 2417, got ready=%v err=%v", ready, err)
		}
	})

	t.Run("invalid_build_fails", func(t *testing.T) {
		raw := []byte(`{
			"appStore": {
				"latestBuild": {"buildNumber": "2417", "processingState": "INVALID"},
				"testFlight": {"internalBuildState": "PROCESSING"}
			}
		}`)
		_, ready, err := ParseTestFlightStatus(raw, 2417)
		if err == nil || ready {
			t.Fatalf("expected fatal error for INVALID build, got ready=%v err=%v", ready, err)
		}
	})

	t.Run("missing_export_compliance_fails", func(t *testing.T) {
		raw := []byte(`{
			"appStore": {
				"latestBuild": {"buildNumber": "2417", "processingState": "VALID"},
				"testFlight": {"internalBuildState": "MISSING_EXPORT_COMPLIANCE"}
			}
		}`)
		_, ready, err := ParseTestFlightStatus(raw, 2417)
		if err == nil || ready {
			t.Fatalf("expected fatal error for MISSING_EXPORT_COMPLIANCE, got ready=%v err=%v", ready, err)
		}
	})

	// The testFlight object has the states of the newest build, here one that came after 2417.
	overtaken := func(states string) []byte {
		return []byte(`{
			"appStore": {
				"latestBuild": {"buildNumber": "2418", "processingState": "VALID", "internalBuildState": "MISSING_EXPORT_COMPLIANCE"},
				"builds": [
					{"buildNumber": "2418", "processingState": "VALID", "internalBuildState": "MISSING_EXPORT_COMPLIANCE"},
					{"buildNumber": "2417", "processingState": "VALID"` + states + `}
				],
				"testFlight": {"internalBuildState": "MISSING_EXPORT_COMPLIANCE", "externalBuildState": "MISSING_EXPORT_COMPLIANCE"}
			}
		}`)
	}
	t.Run("newer_build_does_not_decide", func(t *testing.T) {
		res, ready, err := ParseTestFlightStatus(overtaken(`, "internalBuildState": "IN_BETA_TESTING", "externalBuildState": "READY_FOR_BETA_SUBMISSION"`), 2417)
		if err != nil || !ready || res.TestFlightState != "IN_BETA_TESTING" || res.ExternalState != "READY_FOR_BETA_SUBMISSION" {
			t.Fatalf("got (%+v, ready=%v, err=%v), want ready with the states of 2417", res, ready, err)
		}
	})
	t.Run("state_of_an_older_build_unknown_waits", func(t *testing.T) {
		res, ready, err := ParseTestFlightStatus(overtaken(""), 2417)
		if err != nil || ready || res.TestFlightState != "" {
			t.Fatalf("got (%+v, ready=%v, err=%v), want to wait", res, ready, err)
		}
	})
}

// acceptedPhoneChange pushes a change of the phone app with its acceptance.
func (r *phoneTestRepo) acceptedPhoneChange(text, pull string) string {
	r.t.Helper()
	r.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\""+text+"\") }\n")
	c := r.commit("Change the phone app (" + pull + ")")
	r.push()
	return r.writeAcceptance(c, []string{pull})
}

// phoneRunner returns a runner whose steps pass. done has the steps in their order.
func (r *phoneTestRepo) phoneRunner(dir string) (runner *PhoneRunner, done *[]string) {
	done = new([]string)
	step := func(name string) { *done = append(*done, name) }
	return &PhoneRunner{
		Dir: dir,
		Source: &PhoneSource{
			URL: "file://" + r.remote, Branch: "main", Dir: dir,
			RunSimulator: func(context.Context, string, string, int) (PhoneSimulatorResult, error) {
				step("simulator")
				return PhoneSimulatorResult{Passed: true, Screenshots: []string{"phone/unpaired.png"}}, nil
			},
			BuildStore: func(context.Context, string, PhoneVersion, int) (string, error) {
				step("build")
				return "app.ipa", nil
			},
			UploadTestFlight: func(context.Context, string, string) error {
				step("upload")
				return nil
			},
			VerifyTestFlight: func(_ context.Context, _ string, build int) (PhoneTestFlightResult, error) {
				step("verify")
				return PhoneTestFlightResult{BuildNumber: build, ProcessingState: "VALID", TestFlightState: "IN_BETA_TESTING"}, nil
			},
		},
		Tell: func(event string, _ protocol.HookRollout) { step(event) },
	}, done
}

func phoneNow(t *testing.T, r *PhoneRunner) PhoneRollout {
	t.Helper()
	ro, err := r.Now(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ro
}

func TestPhoneUploadIsKnownWhateverBecomesOfTheWait(t *testing.T) {
	for _, c := range []struct {
		state     string
		wantPhase string
		wantSteps string
	}{
		// App Store Connect did not answer in time: TestFlight has the build.
		{"PROCESSING", PhonePhaseSkipped, ""},
		// Apple refused the build, so nobody has the app yet.
		{"INVALID", PhonePhaseDone, "rollout.build_started simulator build upload verify rollout.done"},
	} {
		t.Run(c.state, func(t *testing.T) {
			repo, dir := newPhoneTestRepo(t), t.TempDir()
			repo.acceptedPhoneChange("one", "#1950")
			runner, _ := repo.phoneRunner(dir)
			runner.Source.VerifyTestFlight = func(_ context.Context, _ string, build int) (PhoneTestFlightResult, error) {
				return PhoneTestFlightResult{BuildNumber: build, ProcessingState: c.state}, errors.New("not ready")
			}
			first := phoneNow(t, runner)
			if first.Phase != PhonePhaseFailed {
				t.Fatalf("phase %q, want failed", first.Phase)
			}
			repo.writeFile("server/main.go", "package server\nconst v = 2\n")
			repo.commit("Change only the server (#1951)")
			repo.push()
			runner, done := repo.phoneRunner(dir)
			second := phoneNow(t, runner)
			if got := strings.Join(*done, " "); second.Phase != c.wantPhase || got != c.wantSteps {
				t.Fatalf("the same app again: phase %q, steps %q; want %q, %q", second.Phase, got, c.wantPhase, c.wantSteps)
			}
			if second.Phase == PhonePhaseDone && second.BuildNumber <= first.BuildNumber {
				t.Fatalf("build %d after %d", second.BuildNumber, first.BuildNumber)
			}
		})
	}
}

func TestStoppedPhoneRolloutGoesOn(t *testing.T) {
	for _, c := range []struct{ stopped, wantSteps string }{
		{"simulator", "rollout.build_started simulator build upload verify rollout.done"},
		{"verify", "verify rollout.done"},
	} {
		t.Run(c.stopped, func(t *testing.T) {
			repo, dir := newPhoneTestRepo(t), t.TempDir()
			commit := repo.acceptedPhoneChange("one", "#1950")
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			runner, done := repo.phoneRunner(dir)
			if c.stopped == "simulator" {
				runner.Source.RunSimulator = func(ctx context.Context, _, _ string, _ int) (PhoneSimulatorResult, error) {
					stop()
					return PhoneSimulatorResult{}, ctx.Err()
				}
			} else {
				runner.Source.VerifyTestFlight = func(ctx context.Context, _ string, build int) (PhoneTestFlightResult, error) {
					stop()
					return PhoneTestFlightResult{BuildNumber: build}, ctx.Err()
				}
			}
			_, _ = runner.Now(ctx)
			if got := strings.Join(*done, " "); strings.Contains(got, "failed") {
				t.Errorf("a stop was reported as a failure: %s", got)
			}

			runner, done = repo.phoneRunner(dir)
			if err := runner.load(); err != nil {
				t.Fatal(err)
			}
			if err := runner.step(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(*done, " "); got != c.wantSteps {
				t.Errorf("after the restart: %q, want %q", got, c.wantSteps)
			}
			if ro := runner.state.Rollout; ro == nil || ro.Phase != PhonePhaseDone || ro.Commit != commit {
				t.Errorf("rollout %+v", ro)
			}
		})
	}
}

func TestPhoneRolloutRemovesWhatAKilledOneLeft(t *testing.T) {
	repo := newPhoneTestRepo(t)
	dir := t.TempDir()
	left := filepath.Join(dir, ".phone-work-killed")
	if err := os.MkdirAll(filepath.Join(left, "source", "apps"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, _ := repo.phoneRunner(dir)
	phoneNow(t, r)
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the clone of a rollout that was killed is still there: %v", err)
	}
}

func TestPhoneDryRunLeavesTheWatchItsWork(t *testing.T) {
	repo, dir := newPhoneTestRepo(t), t.TempDir()
	watch, _ := repo.phoneRunner(dir)
	if err := watch.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	repo.acceptedPhoneChange("one", "#1950")
	dry, _ := repo.phoneRunner(dir)
	dry.DryRun = true
	if ro := phoneNow(t, dry); ro.Phase != PhonePhaseDryRun {
		t.Fatalf("phase %q", ro.Phase)
	}
	watch, done := repo.phoneRunner(dir)
	if err := watch.load(); err != nil {
		t.Fatal(err)
	}
	if err := watch.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*done, " "); !strings.Contains(got, "upload") {
		t.Fatalf("the watch after a dry run did %q", got)
	}
}

func TestPhoneNowSaysThatItLacksSpace(t *testing.T) {
	repo, dir := newPhoneTestRepo(t), t.TempDir()
	repo.acceptedPhoneChange("one", "#1950")
	runner, _ := repo.phoneRunner(dir)
	phoneNow(t, runner)
	repo.acceptedPhoneChange("two", "#1952")
	runner, _ = repo.phoneRunner(dir)
	runner.Source.MinFree, runner.Source.free = 10, func(string) (int64, error) { return 1, nil }
	if ro, err := runner.Now(t.Context()); err == nil {
		t.Fatalf("without space it answered with an earlier rollout: %+v", ro)
	}
}

func TestPhoneBuildThatHangsGivesItsSlotBack(t *testing.T) {
	repo, dir := newPhoneTestRepo(t), t.TempDir()
	repo.acceptedPhoneChange("one", "#1950")
	runner, _ := repo.phoneRunner(dir)
	slots := devrelease.NewBuildSlotPool(t.TempDir(), 1)
	runner.Source.BuildSlots, runner.Source.buildTimeout = slots, 50*time.Millisecond
	runner.Source.BuildStore = func(ctx context.Context, _ string, _ PhoneVersion, _ int) (string, error) {
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Error("nobody stopped the build")
		}
		return "", errors.New("signal: killed")
	}
	ro := phoneNow(t, runner)
	if ro.Phase != PhonePhaseFailed || !strings.Contains(ro.Error, "did not end within") {
		t.Errorf("phase %q, error %q", ro.Phase, ro.Error)
	}
	slot, ok, err := slots.TryAcquire("server")
	if err != nil || !ok {
		t.Fatalf("the slot is still taken: %v", err)
	}
	slot.Release()
}

// TestPhoneSimulatorFindsItsScreenshots runs the gate with a go command that puts its pictures where nsgo does: -screenshots counts from the folder it runs in, not from that of the app.
func TestPhoneSimulatorFindsItsScreenshots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the iOS simulator is on macOS only")
	}
	bin, worktree := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = -screenshots ]; then dir=$2; fi\n  shift\ndone\nmkdir -p \"$dir/phone\"\nhead -c 2000 /dev/zero > \"$dir/phone/unpaired.png\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	res, err := (&PhoneSource{}).defaultRunSimulator(t.Context(), worktree, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed || !slices.Equal(res.Screenshots, []string{"phone/unpaired.png"}) {
		t.Errorf("passed %v with screenshots %v, want the one that was taken", res.Passed, res.Screenshots)
	}
}

// The build of the night needs no acceptance that a person recorded, but the app is tried all the same, and a night that brought nothing new makes no build.
func TestPhoneNightlyIsTriedWithoutARecordedAcceptance(t *testing.T) {
	r := newPhoneTestRepo(t)
	r.writeFile("apps/companion/main.go", "package main\nfunc main() { println(\"new\") }\n")
	r.commit("fix(phone): the list keeps its place (#41) [skip ci]")
	r.push()
	runner, done := r.phoneRunner(t.TempDir())
	if ro := phoneNow(t, runner); ro.Phase != PhonePhaseFailed || slices.Contains(*done, "upload") {
		t.Fatalf("without the night it ended as %s after %q", ro.Phase, *done)
	}

	runner, done = r.phoneRunner(t.TempDir())
	runner.Source.Nightly = true
	failing := true
	runner.Source.CheckClients = func(context.Context, string, string) error {
		*done = append(*done, "tests")
		if failing {
			return errors.New("a test failed")
		}
		return nil
	}
	if ro := phoneNow(t, runner); ro.Phase != PhonePhaseFailed || !strings.Contains(ro.Error, "a test failed") || slices.Contains(*done, "upload") {
		t.Fatalf("with a failing test it ended as %s (%s) after %q", ro.Phase, ro.Error, *done)
	}

	failing = false
	*done = nil
	told := ""
	runner.Source.UploadTestFlight = func(_ context.Context, worktree, _ string) error {
		*done = append(*done, "upload")
		data, err := os.ReadFile(filepath.Join(worktree, "apps", "companion", "store", "ja", "what_to_test.md"))
		told = string(data)
		return err
	}
	r.writeFile("apps/companion/store/en-US/listing.yaml", "name: Kaji\n")
	r.writeFile("apps/companion/store/ja/listing.yaml", "name: Kaji\n")
	r.commit("Add the store's listing")
	r.push()
	ro := phoneNow(t, runner)
	want := []string{protocol.HookRolloutBuildStarted, "simulator", "tests", "build", "upload", "verify", protocol.HookRolloutDone}
	if ro.Phase != PhonePhaseDone || !slices.Equal(*done, want) {
		t.Fatalf("it ended as %s (%s) after %q, want %q", ro.Phase, ro.Error, *done, want)
	}
	if !strings.Contains(told, "- fix(phone): the list keeps its place (#41)") || strings.Contains(told, "skip ci") {
		t.Errorf("testers read %q", told)
	}

	*done = nil
	if ro := phoneNow(t, runner); ro.Phase != PhonePhaseSkipped || len(*done) != 0 {
		t.Errorf("a night without a change ended as %s after %q", ro.Phase, *done)
	}
}

func TestWhatToTestFitsTestFlight(t *testing.T) {
	worktree := t.TempDir()
	store := filepath.Join(worktree, "apps", "companion", "store", "en-US")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "listing.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ro := &PhoneRollout{Commit: "0123456789abcdef"}
	for i := range 300 {
		ro.PendingChanges = append(ro.PendingChanges, fmt.Sprintf("#%d  fix(phone): change %d of the app", i, i))
	}
	if err := writeWhatToTest(worktree, ro); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(store, "what_to_test.md"))
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.TrimSpace(string(data)); len(text) > whatToTest || !strings.Contains(text, "change 299 of") || strings.Contains(text, "change 1 of") {
		t.Errorf("%d characters: %.300s", len(text), text)
	}
}
