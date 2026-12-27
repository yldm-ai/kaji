//go:build !js

package workflows

import (
	"slices"
	"sync"
	"testing"
)

func BenchmarkPass8RenderShell(b *testing.B) {
	ctx := benchEvalCtx()
	cmd := `git fetch origin && deploy --env "${{ values.env }}" --region '${{ values.region }}' --sha {{ steps.build.outputs.git.sha }} --webhook {{ webhook_payload }}`
	ctx.vars["webhook_payload"] = "release-v2.1"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, env, err := renderShell(cmd, ctx)
		if err != nil || out == "" || len(env) != 4 {
			b.Fatalf("out=%q env=%v err=%v", out, env, err)
		}
	}
}

func BenchmarkPass8RenderShellHeredocAndArith(b *testing.B) {
	ctx := benchEvalCtx()
	ctx.vars["count"] = "42"
	cmd := "n=$(({{ count }} + 1))\ncat <<'EOF'\nService: ${{ inputs.service }} in ${{ values.env }}\nEOF\nprintf '%s %s' \"$n\" \"${{ steps.build.outputs.git.sha }}\""
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, env, err := renderShell(cmd, ctx)
		if err != nil || out == "" || len(env) != 2 {
			b.Fatalf("out=%q env=%v err=%v", out, env, err)
		}
	}
}

func TestPass8RenderShellCacheParityAndConcurrency(t *testing.T) {
	c1 := &evalContext{vars: map[string]string{"v": "hello\x00world", "webhook_x": "arg with space", "n": "7"}}
	c2 := &evalContext{vars: map[string]string{"v": "second", "webhook_x": "other", "n": "bad"}}

	cmd := `printf '%s %s %s' '{{v}}' "{{v}}" {{webhook_x}}`
	out1, env1, err1 := renderShell(cmd, c1)
	if err1 != nil {
		t.Fatalf("first call err: %v", err1)
	}
	wantOut := `printf '%s %s %s' ''"${KAJI_TEMPLATE_1}"'' "${KAJI_TEMPLATE_2}" "${KAJI_TEMPLATE_3}"`
	if out1 != wantOut {
		t.Fatalf("out1=%q want=%q", out1, wantOut)
	}
	wantEnv1 := []string{"KAJI_TEMPLATE_1=helloworld", "KAJI_TEMPLATE_2=helloworld", "KAJI_TEMPLATE_3=arg with space"}
	if !slices.Equal(env1, wantEnv1) {
		t.Fatalf("env1=%v want=%v", env1, wantEnv1)
	}

	// Second call hits cache with different evalContext.
	out2, env2, err2 := renderShell(cmd, c2)
	if err2 != nil || out2 != wantOut {
		t.Fatalf("second call out=%q err=%v", out2, err2)
	}
	wantEnv2 := []string{"KAJI_TEMPLATE_1=second", "KAJI_TEMPLATE_2=second", "KAJI_TEMPLATE_3=other"}
	if !slices.Equal(env2, wantEnv2) {
		t.Fatalf("env2=%v want=%v", env2, wantEnv2)
	}

	// Arithmetic validation still applies per call even on cached template.
	arithCmd := "echo $(({{n}} + 1))"
	if out, env, err := renderShell(arithCmd, c1); err != nil || out != "echo $((${KAJI_TEMPLATE_1} + 1))" || !slices.Equal(env, []string{"KAJI_TEMPLATE_1=7"}) {
		t.Fatalf("arith ok: out=%q env=%v err=%v", out, env, err)
	}
	if _, _, err := renderShell(arithCmd, c2); err == nil {
		t.Fatal("expected arithmetic error for non-integer value on cached template")
	}

	// Quoted heredoc returns nil env when all slots are in heredoc, and rejects delimiter injection.
	hdocCmd := "cat <<'EOF'\n{{v}}\nEOF"
	if out, env, err := renderShell(hdocCmd, c1); err != nil || env != nil || out != "cat <<'EOF'\nhelloworld\nEOF" {
		t.Fatalf("heredoc: out=%q env=%v err=%v", out, env, err)
	}
	cDel := &evalContext{vars: map[string]string{"v": "line\nEOF\nmore"}}
	if _, _, err := renderShell(hdocCmd, cDel); err == nil {
		t.Fatal("expected delimiter error on cached heredoc template")
	}

	// Concurrent renderShell calls must be race-free.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 50 {
				_, _, err := renderShell(cmd, c1)
				if err != nil {
					t.Errorf("goroutine %d err: %v", id, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
