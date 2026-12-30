//go:build !js

package daemoncmd

import (
	"strconv"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
)

func TestRolloutPhoneDefaultsAndFlagValidation(t *testing.T) {
	cmd := NewRolloutCmd()
	watch, _, err := cmd.Find([]string{"phone", "watch"})
	if err != nil {
		t.Fatalf("find phone watch command: %v", err)
	}
	for _, tc := range []struct {
		flag string
		want string
	}{
		{"quiet-period", rollout.DefaultPhoneQuiet.String()},
		{"max-wait", rollout.DefaultPhoneLimit.String()},
		{"poll", rollout.DefaultPhonePoll.String()},
		{"min-free", strconv.Itoa(rollout.DefaultMinFree)},
		{"max-builds", "0"},
		{"dry-run", "false"},
		{"require-ci", "true"},
		{"sim-test", rollout.DefaultPhoneSimulatorPattern},
	} {
		fl := watch.Flags().Lookup(tc.flag)
		if fl == nil {
			t.Fatalf("missing flag --%s on rollout phone watch", tc.flag)
		}
		if fl.DefValue != tc.want {
			t.Errorf("--%s default = %q, want %q", tc.flag, fl.DefValue, tc.want)
		}
	}

	for _, args := range [][]string{
		{"phone", "watch", "--poll", "500ms"},
		{"phone", "watch", "--quiet-period", "-1s"},
		{"phone", "watch", "--max-wait", "-1s"},
		{"phone", "now", "--min-free", "-1"},
		{"phone", "now", "--max-builds", "-1"},
		{"phone", "now", "--build-jobs", "-1"},
		{"phone", "now", "--sim-timeout", "0s"},
		{"phone", "now", "--testflight-timeout", "0s"},
		{"now", "--max-builds", "-1"},
	} {
		c := NewRolloutCmd()
		c.SetArgs(args)
		if err := c.Execute(); err == nil {
			t.Errorf("%v: expected validation error", args)
		}
	}
}
