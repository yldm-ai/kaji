//go:build !js

package server

import (
	"context"
	"fmt"

	"github.com/yldm-ai/kaji/packages/daemon/agents/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireAutoReview gives the auto permission mode its model reviewer: one-shot structured generations through the metadata generation path, on the models config auto_review selects (falling back to metadata_generation's selection, then the small-model defaults and the session's own model). Config and provider reloads apply to the next review.
func (d *Daemon) wireAutoReview() {
	selected := func() protocol.MetadataGenerationConfig {
		cfg := d.cfgMgr.Config()
		if len(cfg.AutoReview.Providers) > 0 {
			return protocol.MetadataGenerationConfig{Providers: cfg.AutoReview.Providers}
		}
		return cfg.MetadataGeneration
	}
	ask := func(ctx context.Context, req autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		var current *metadata.Candidate
		if req.Provider != "" {
			current = &metadata.Candidate{Provider: req.Provider, Model: req.Model}
		}
		src := d.providers()
		candidates := metadata.ResolveCandidates(src.Snapshots(ctx), selected(), current)
		return metadata.GenerateWithFallback(ctx, src, req.Cwd, req.Prompt, autoreview.Schema, autoreview.ValidateVerdict, candidates, autoreview.ReviewTimeout)
	}
	d.sessions.SetAutoReviewer(autoreview.Resting(ask, func(req autoreview.ModelRequest) string {
		return fmt.Sprintf("%+v %s %s", selected().Providers, req.Provider, req.Model)
	}))
}
