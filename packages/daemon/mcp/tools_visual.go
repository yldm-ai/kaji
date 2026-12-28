//go:build !js

package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type renderVisualInput struct {
	Title  string `json:"title" jsonschema:"Short title shown above the visual"`
	HTML   string `json:"html" jsonschema:"Self-contained HTML document. Inline CSS and scripts; scripts may load from https://cdn.jsdelivr.net or https://unpkg.com; the page cannot make network requests. Paths to pictures, sounds, videos and fonts in your workspace are taken into the page, in src, srcset, poster and in url() of CSS"`
	Height int    `json:"height,omitempty" jsonschema:"Card height in points, 120 to 640 (default 320)"`
	// Replaces is a visualId an earlier call returned.
	Replaces string `json:"replaces,omitempty" jsonschema:"The visualId of a visual in this chat that this one corrects or updates. The new card takes its place at the end of the chat"`
}

type renderVisualResult struct {
	VisualID string `json:"visualId"`
	Path     string `json:"path"`
	Bytes    int    `json:"bytes"`
	Files    int    `json:"files,omitempty"`
}

// registerVisualTools adds render_visual, which publishes a session-authored HTML visual into the calling session's chat.
func (s *Server) registerVisualTools(c *catalog) {
	if c.caller == "" {
		return
	}
	addTool(c, protocol.KajiToolGroupVisuals, &sdkmcp.Tool{
		Name:        "render_visual",
		Description: "Show a self-contained HTML visual (chart, table, diagram, comparison, mockup) in your chat above your reply. It renders sandboxed and should style itself with the CSS variables --kaji-bg, --kaji-surface, --kaji-text, --kaji-muted, --kaji-accent and --kaji-border, or [data-theme=dark] selectors, to follow the user's theme. An element with onclick=\"kaji.prompt('...')\" offers a follow-up: pressing it puts those words into the user's message box, for the user to send. To correct a visual, pass its visualId as replaces, so that the wrong one leaves the chat",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in renderVisualInput) (*sdkmcp.CallToolResult, any, error) {
		snap, ok := s.callerSnapshot(c)
		if !ok {
			return nil, nil, errors.New("render_visual is only available to Kaji sessions")
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return nil, nil, errors.New("title is required")
		}
		ws, err := s.workspaceOrCaller(c, "")
		if err != nil {
			return nil, nil, err
		}
		// What a group shares came from its chat and stays there.
		groups, err := s.st.ListBotGroups()
		if err != nil {
			return nil, nil, err
		}
		var shut []string
		for _, g := range groups {
			if g.Dir != "" {
				shut = append(shut, g.Dir)
			}
		}
		var replaced []protocol.TimelineRow
		if in.Replaces != "" {
			old, err := s.sessions.ShownVisual(snap.ID, in.Replaces)
			if err != nil {
				return nil, nil, err
			}
			replaced = append(replaced, old)
		}
		page, err := buildVisualPage(in.HTML, ws.Cwd, snap.Cwd, shut...)
		if err != nil {
			return nil, nil, err
		}
		id := uuid.NewString()
		if err := writeVisualPage(ws.Cwd, id, page.HTML); err != nil {
			return nil, nil, err
		}
		if _, err := s.sessions.AppendVisualTimeline(snap.ID, id, title, in.Height, replaced...); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(renderVisualResult{VisualID: id, Path: protocol.VisualPath(id), Bytes: len(page.HTML), Files: page.Files}), nil, nil
	})
}

// writeVisualPage stores a visual's page in the workspace's visuals directory, which ignores itself in git so visuals never show up as changes. The directory may be a link within the workspace, but not one that leads out of it.
func writeVisualPage(root, id string, page []byte) error {
	dir, err := realpath.MakeIn(root, filepath.FromSlash(protocol.VisualsDir), 0o755)
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err := dir.Lstat(".gitignore"); errors.Is(err, os.ErrNotExist) {
		if err := dir.WriteFile(".gitignore", []byte("*\n"), 0o644); err != nil {
			return err
		}
	}
	return dir.WriteFile(id+".html", page, 0o644)
}
