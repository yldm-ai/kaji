//go:build !js

package toolcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/prompts"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/shell"
)

// NewPromptCmd manages saved prompts: named, reusable prompt templates the composer, sessions and this command share.
func NewPromptCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "prompt", Aliases: []string{"prompts"}, Short: "List, show, run, edit, export and import saved prompts, and see their history"}
	cmd.AddCommand(newPromptListCmd(), newPromptShowCmd(), newPromptRunCmd(), newPromptEditCmd(), newPromptMoveCmd(), newPromptResetCmd(), newPromptHistoryCmd(), newPromptExportCmd(), newPromptImportCmd())
	return cmd
}

func newPromptListCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List saved prompts: the workspace repository's (with --workspace), this host's and the built-in ones",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.ListPrompts(ctx, workspaceID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp.Prompts, func() {
					rows := make([][]string, 0, len(resp.Prompts))
					for _, p := range resp.Prompts {
						rows = append(rows, []string{p.Name, describePromptScope(p), promptFieldNames(p), p.DisplayTitle()})
					}
					cmdutil.PrintList([]string{"NAME", "SCOPE", "FIELDS", "TITLE"}, rows, "No prompts.")
					if resp.RepoError != "" {
						fmt.Fprintln(cmdutil.Stderr, "Some repository prompts were skipped:", resp.RepoError)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Include this workspace's repository prompts")
	return cmd
}

func newPromptMoveCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "move <name> <first|last|number>",
		Short: "Give a saved prompt another place in every list",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cmdutil.RequireHandOrder(cl); err != nil {
					return err
				}
				resp, err := cl.ListPrompts(ctx, workspaceID)
				if err != nil {
					return err
				}
				names := make([]string, len(resp.Prompts))
				for i, p := range resp.Prompts {
					names[i] = p.Name
				}
				if names, err = cmdutil.ToPlace(names, args[0], args[1]); err != nil {
					return err
				}
				if err := cl.OrderPrompts(ctx, names); err != nil {
					return err
				}
				cmdutil.PrintOutput(names, func() { fmt.Println(strings.Join(names, "\n")) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Include this workspace's repository prompts")
	return cmd
}

func newPromptShowCmd() *cobra.Command {
	var workspaceID string
	var fieldPairs []string
	var render bool
	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show a saved prompt, or with --render the text it renders to",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := parseFieldPairs(fieldPairs)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if render {
					out, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: args[0], WorkspaceID: workspaceID, Fields: fields})
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(out, func() { fmt.Println(out.Text) })
					return nil
				}
				p, err := findPrompt(ctx, cl, workspaceID, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() {
					fmt.Printf("%s (%s)\n", p.Name, describePromptScope(p))
					if p.Title != "" {
						fmt.Println("Title:      ", p.Title)
					}
					if p.Description != "" {
						fmt.Println("Description:", p.Description)
					}
					if p.Source != "" {
						fmt.Println("Source:     ", p.Source)
					}
					for _, f := range p.Fields {
						req := ""
						if f.Required {
							req = ", required"
						}
						fmt.Printf("Field:       %s (%s%s)\n", f.Name, f.EffectiveType(), req)
					}
					fmt.Println()
					fmt.Println(p.Body)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&workspaceID, "workspace", "", "Resolve the name in this workspace, so its repository prompts win")
	f.StringArrayVar(&fieldPairs, "field", nil, "Field value as key=value, repeatable (with --render); for a file or picture field a path in the workspace")
	f.BoolVar(&render, "render", false, "Print the rendered text instead of the template")
	return cmd
}

func newPromptRunCmd() *cobra.Command {
	var sessionID, workspaceID, behavior string
	var newSession bool
	var fieldPairs []string
	cmd := &cobra.Command{
		Use:   "run <name>",
		Short: "Render a saved prompt and send it to a session (--session), or start a session with it (--workspace with --new)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := parseFieldPairs(fieldPairs)
			if err != nil {
				return err
			}
			if (sessionID == "") == !newSession {
				return errors.New("pass --session ID, or --workspace ID with --new")
			}
			if newSession && workspaceID == "" {
				return errors.New("--new needs --workspace")
			}
			req := protocol.PromptRunRequest{Name: args[0], SessionID: sessionID, WorkspaceID: workspaceID, NewSession: newSession, Fields: fields, ActiveTurnBehavior: behavior}
			return cmdutil.WithClient(cmdutil.RequestTimeout+time.Duration(len(fieldPairs))*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if sessionID != "" {
					s, err := cmdutil.ResolveSession(ctx, cl, sessionID)
					if err != nil {
						return err
					}
					req.SessionID = s.ID
				}
				if err := sendFieldFiles(ctx, cl, &req, fieldPairs); err != nil {
					return err
				}
				res, err := cl.RunPrompt(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					verb := "Sent to"
					if res.Created {
						verb = "Started"
					}
					fmt.Printf("%s %s (%s)\n", verb, res.Session.ID, res.Session.Title)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	cmdutil.SessionFlag(cmd, &sessionID, "Session to send the prompt to")
	f.StringVar(&workspaceID, "workspace", "", "Workspace to start the new session in (with --new)")
	f.BoolVar(&newSession, "new", false, "Start a new session with the prompt's provider, model and mode")
	f.StringArrayVar(&fieldPairs, "field", nil, "Field value as key=value, repeatable; for a file or picture field a file on this computer, once for each file")
	f.StringVar(&behavior, "behavior", "", "For a running session: queue (default), steer or interrupt")
	return cmd
}

func newPromptHistoryCmd() *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "history <name>",
		Short: "Show what a saved prompt was filled in with before and where it went, the newest first, or forget it with --clear",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if clear {
					if err := cl.ForgetPromptUses(ctx, args[0], ""); err != nil {
						return err
					}
					cmdutil.PrintOutput(map[string]string{"cleared": args[0]}, func() { fmt.Printf("Forgot the history of %s\n", args[0]) })
					return nil
				}
				uses, err := cl.PromptUses(ctx, protocol.PromptUsesRequest{Name: args[0]})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(uses, func() {
					rows := make([][]string, 0, len(uses))
					for _, u := range uses {
						var values []string
						for _, name := range slices.Sorted(maps.Keys(u.Fields)) {
							if v := u.Fields[name]; v != "" {
								values = append(values, name+"="+cmdutil.OneLine(v, 60))
							}
						}
						rows = append(rows, []string{u.At.Local().Format("2006-01-02 15:04"), u.SessionID, strings.Join(values, "  ")})
					}
					cmdutil.PrintList([]string{"USED", "SESSION", "FIELDS"}, rows, "Not used yet.")
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Forget the history of the prompt; the sessions stay")
	return cmd
}

func newPromptEditCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "edit <name>",
		Short: "Create or edit one of this host's saved prompts in $EDITOR (or from --file), as Markdown with YAML front matter; editing a built-in prompt saves a copy that replaces it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			name := strings.TrimSpace(args[0])
			if err := protocol.ValidatePromptName(name); err != nil {
				return err
			}
			var content []byte
			if file != "" {
				b, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				content = b
			} else {
				current := protocol.SavedPrompt{Name: name, Body: "Describe the task. Use {{field}} placeholders and {{branch}}, {{base}}, {{diff_files}} or {{selection}}."}
				if err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					p, err := findPrompt(ctx, cl, "", name)
					if errors.Is(err, errNoPrompt) {
						return nil
					}
					// A lookup that failed must not pass for a new prompt, whose template would replace the saved one.
					if err == nil {
						current = p
					}
					return err
				}); err != nil {
					return err
				}
				// The editor runs outside any daemon call, so it can stay open as long as the user needs.
				if content, err = editInEditor(name, current); err != nil {
					return err
				}
				defer func() {
					if err != nil {
						err = keepEdited(name, content, err)
					}
				}()
			}
			p, err := prompts.ParseFile(name, content)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.UpsertPrompt(ctx, p)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("Saved %s\n", saved.Name) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "Read the prompt from this Markdown file instead of opening $EDITOR")
	return cmd
}

func newPromptResetCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rm <name>",
		Aliases: []string{"reset"},
		Short:   "Delete one of this host's saved prompts; for an edited built-in prompt this restores the default",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeletePrompt(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]string{"deleted": args[0]}, func() { fmt.Printf("Deleted %s\n", args[0]) })
				return nil
			})
		},
	}
}

// editInEditor writes p to a temporary Markdown file, opens it in $VISUAL or $EDITOR (vi when neither is set) and returns what the editor saved.
func editInEditor(name string, p protocol.SavedPrompt) ([]byte, error) {
	content, err := prompts.FormatFile(p)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "kaji-prompt-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, name+".md")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return nil, err
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	argv, err := shell.Fields(editor, nil)
	if err != nil || len(argv) == 0 {
		return nil, fmt.Errorf("cannot run editor %q: %v", editor, err)
	}
	c := exec.Command(argv[0], append(argv[1:], path)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		err = fmt.Errorf("editor %s: %w", argv[0], err)
		// An editor can crash, or be left with an error, after the text was saved.
		if edited, rerr := os.ReadFile(path); rerr == nil && len(edited) > 0 && !bytes.Equal(edited, content) {
			return nil, keepEdited(name, edited, err)
		}
		return nil, err
	}
	return os.ReadFile(path)
}

// keepEdited puts what was written in the editor into a file that stays when it could not be saved, and adds to err how to go on with it.
func keepEdited(name string, content []byte, err error) error {
	f, ferr := os.CreateTemp("", "kaji-prompt-"+name+"-*.md")
	if ferr != nil {
		return errors.Join(err, fmt.Errorf("keep the text: %w", ferr))
	}
	_, ferr = f.Write(content)
	if ferr = errors.Join(ferr, f.Close()); ferr != nil {
		return errors.Join(err, fmt.Errorf("keep the text: %w", ferr))
	}
	return fmt.Errorf("%w\nYour text is kept in %s; kaji prompt edit %s --file saves it from there", err, f.Name(), name)
}

var errNoPrompt = errors.New("no saved prompt named")

// findPrompt resolves name among the prompts workspaceID can use, or fails with errNoPrompt.
func findPrompt(ctx context.Context, cl *client.Client, workspaceID, name string) (protocol.SavedPrompt, error) {
	resp, err := cl.ListPrompts(ctx, workspaceID)
	if err != nil {
		return protocol.SavedPrompt{}, err
	}
	for _, p := range resp.Prompts {
		if p.Name == name {
			return p, nil
		}
	}
	return protocol.SavedPrompt{}, fmt.Errorf("%w %q", errNoPrompt, name)
}

// parseFieldPairs reads --field key=value flags.
func parseFieldPairs(pairs []string) (map[string]string, error) {
	out := make(map[string]string, len(pairs))
	for _, kv := range pairs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("--field %q: want key=value", kv)
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

// sendFieldFiles copies the files of this computer that pairs names for req's file and picture fields to where the prompt runs, and puts their paths there into the fields.
func sendFieldFiles(ctx context.Context, cl *client.Client, req *protocol.PromptRunRequest, pairs []string) error {
	if len(pairs) == 0 {
		return nil
	}
	workspaceID, dir := req.WorkspaceID, ""
	if req.SessionID != "" {
		s, err := cmdutil.ResolveSession(ctx, cl, req.SessionID)
		if err != nil {
			return err
		}
		workspaceID, dir = s.WorkspaceID, s.Cwd
	}
	p, err := findPrompt(ctx, cl, workspaceID, req.Name)
	if err != nil {
		return err
	}
	for _, f := range p.Fields {
		if !f.TakesFiles() {
			continue
		}
		var paths []string
		for _, kv := range pairs {
			if k, v, _ := strings.Cut(kv, "="); strings.TrimSpace(k) == f.Name && v != "" {
				paths = append(paths, v)
			}
		}
		files, err := cmdutil.ReadFiles("--field "+f.Name, paths, f.Type == protocol.PromptFieldImage)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			continue
		}
		if dir == "" {
			ws, err := cmdutil.FindWorkspace(ctx, cl, workspaceID)
			if err != nil {
				return err
			}
			dir = ws.Cwd
		}
		sent, err := cmdutil.Upload(ctx, cl, dir, files)
		if err != nil {
			return err
		}
		paths = paths[:0]
		for _, a := range sent {
			paths = append(paths, a.Path)
		}
		req.Fields[f.Name] = strings.Join(paths, "\n")
	}
	return nil
}

func newPromptExportCmd() *cobra.Command {
	var workspaceID, dir string
	var force bool
	cmd := &cobra.Command{
		Use:   "export [name...]",
		Short: "Write saved prompts as Markdown files, by default all of this host's own; the files also work in a repository's .kaji/prompts",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				names := slices.Clone(args)
				if len(names) == 0 {
					resp, err := cl.ListPrompts(ctx, "")
					if err != nil {
						return err
					}
					for _, p := range resp.Prompts {
						if p.Scope == protocol.PromptScopeDaemon {
							names = append(names, p.Name)
						}
					}
					if len(names) == 0 {
						return errors.New("this host has no prompts of its own; name a built-in one to export it")
					}
				}
				// All of them are here before the first one is written.
				var files []protocol.PromptFile
				for _, name := range names {
					f, err := cl.ExportPrompt(ctx, name, workspaceID)
					if err != nil {
						return err
					}
					files = append(files, f)
				}
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return err
				}
				var paths []string
				for _, f := range files {
					path := filepath.Join(dir, filepath.Base(f.Name))
					if _, err := os.Lstat(path); err == nil && !force {
						return fmt.Errorf("nothing was written: %s exists, and --force replaces it", path)
					}
					paths = append(paths, path)
				}
				for i, f := range files {
					if err := os.WriteFile(paths[i], []byte(f.Content), 0o644); err != nil {
						return err
					}
				}
				cmdutil.PrintOutput(paths, func() { fmt.Println(strings.Join(paths, "\n")) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&workspaceID, "workspace", "", "Resolve the names in this workspace, so its repository prompts win")
	f.StringVar(&dir, "dir", ".", "Directory the files go into")
	f.BoolVar(&force, "force", false, "Replace files that exist")
	return cmd
}

func newPromptImportCmd() *cobra.Command {
	var replace bool
	cmd := &cobra.Command{
		Use:   "import <file...>",
		Short: "Add prompt files to this host's saved prompts, all of them or none; the name of a file is the prompt's",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var files []protocol.PromptFile
			for _, path := range args {
				st, err := os.Stat(path)
				if err != nil {
					return err
				}
				if st.Size() > protocol.PromptFileMaxBytes {
					return fmt.Errorf("%s is larger than the %s of a prompt file", path, protocol.FormatBytes(protocol.PromptFileMaxBytes))
				}
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				files = append(files, protocol.PromptFile{Name: filepath.Base(path), Content: string(b)})
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.ImportPrompts(ctx, files, replace)
				if err != nil {
					return err
				}
				if len(resp.Conflicts) > 0 {
					return fmt.Errorf("nothing was imported: this host has %s already; --replace takes the files instead", strings.Join(resp.Conflicts, ", "))
				}
				cmdutil.PrintOutput(resp.Prompts, func() {
					for _, p := range resp.Prompts {
						fmt.Printf("Saved %s\n", p.Name)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&replace, "replace", false, "Take the place of prompts of the same name")
	return cmd
}

func describePromptScope(p protocol.SavedPrompt) string {
	switch {
	case p.Scope == protocol.PromptScopeDaemon && p.ShadowsBuiltin():
		return "edited builtin"
	case p.Scope == protocol.PromptScopeRepo && p.Source != "":
		return "repo " + p.Source
	}
	return string(p.Scope)
}

func promptFieldNames(p protocol.SavedPrompt) string {
	names := make([]string, 0, len(p.Fields))
	for _, f := range p.Fields {
		names = append(names, f.Name)
	}
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ",")
}
