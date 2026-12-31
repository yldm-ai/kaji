//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewKnowledgeCmd manages reusable experiences, rules and skills indexed into new sessions.
func NewKnowledgeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "knowledge",
		Aliases: []string{"know", "kb"},
		Short:   "Manage knowledge entries (experiences, rules, skills) with optimistic locking",
	}
	cmd.AddCommand(newKnowledgeLsCmd(), newKnowledgeGetCmd(), newKnowledgeSetCmd(), newKnowledgeRmCmd())
	return cmd
}

func withKnowledge(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.Knowledge {
			return errors.New("this daemon does not support knowledge entries: update it")
		}
		return fn(ctx, cl)
	})
}

func newKnowledgeLsCmd() *cobra.Command {
	var kind, scope, project, query, tag string
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List knowledge summaries",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := protocol.CheckChoice("--kind", strings.ToLower(strings.TrimSpace(kind)), []string{protocol.KnowledgeKindExperience, protocol.KnowledgeKindRule, protocol.KnowledgeKindSkill}); kind != "" && err != nil {
				return err
			}
			if err := protocol.CheckChoice("--scope", strings.ToLower(strings.TrimSpace(scope)), []string{protocol.KnowledgeScopeProject, protocol.KnowledgeScopeHost, protocol.KnowledgeScopeGlobal}); scope != "" && err != nil {
				return err
			}
			return withKnowledge(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListKnowledge(ctx, protocol.KnowledgeListRequest{
					Kind:      kind,
					Scope:     scope,
					ProjectID: project,
					Query:     query,
					Tag:       tag,
				})
				if err != nil {
					return err
				}
				ids, rows := make([]string, len(list)), make([][]string, len(list))
				for i, e := range list {
					where := e.Scope
					if e.ProjectID != "" {
						where = e.ProjectID
					}
					ids[i] = e.ID
					rows[i] = []string{e.ID, e.Kind, where, e.Key, fmt.Sprintf("v%d", e.Version), cmdutil.OneLine(e.Summary, 80)}
				}
				cmdutil.PrintOutputIDs(list, ids, func() {
					cmdutil.PrintList([]string{"ID", "KIND", "SCOPE", "KEY", "VER", "SUMMARY"}, rows, "No knowledge.")
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&kind, "kind", "", "Filter by kind: experience, rule, or skill")
	f.StringVar(&scope, "scope", "", "Filter by scope: project, host, or global")
	cmdutil.NamedVar(f, &project, "project", "Project ID filter")
	f.StringVar(&query, "query", "", "Filter by substring in key, title, summary or tags")
	f.StringVar(&tag, "tag", "", "Filter by exact tag")
	return cmd
}

func newKnowledgeGetCmd() *cobra.Command {
	var kind, scope, project, key string
	cmd := &cobra.Command{
		Use:   "get [id]",
		Short: "Show a knowledge entry in full",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			if id == "" && key == "" {
				return errors.New("pass an entry ID or --key")
			}
			return withKnowledge(func(ctx context.Context, cl *client.Client) error {
				entry, err := cl.GetKnowledge(ctx, protocol.KnowledgeGetRequest{
					ID:        id,
					Kind:      kind,
					Scope:     scope,
					ProjectID: project,
					Key:       key,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(entry, []string{entry.ID}, func() {
					fmt.Printf("%s [%s/%s] %s (v%d)\n", entry.ID, entry.Kind, entry.Scope, entry.Key, entry.Version)
					if entry.Title != "" {
						fmt.Printf("Title: %s\n", entry.Title)
					}
					if entry.Summary != "" {
						fmt.Printf("Summary: %s\n", entry.Summary)
					}
					if len(entry.Tags) > 0 {
						fmt.Printf("Tags: %s\n", strings.Join(entry.Tags, ", "))
					}
					fmt.Printf("\n%s\n", entry.Body)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&kind, "kind", "", "Entry kind when looking up by --key")
	f.StringVar(&scope, "scope", "", "Entry scope when looking up by --key")
	cmdutil.NamedVar(f, &project, "project", "Project ID when looking up by --key")
	f.StringVar(&key, "key", "", "Entry key")
	return cmd
}

func newKnowledgeSetCmd() *cobra.Command {
	var (
		id, kind, scope, project, key, title, summary, body, bodyFile string
		tags                                                          []string
		expectedVersion                                               int
	)
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Create or update a knowledge entry with optimistic locking",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if bodyFile != "" {
				var raw []byte
				var err error
				if bodyFile == "-" {
					raw, err = io.ReadAll(os.Stdin)
				} else {
					raw, err = os.ReadFile(bodyFile)
				}
				if err != nil {
					return err
				}
				body = string(raw)
			}
			var expPtr *int
			if cmd.Flags().Changed("expected-version") {
				v := expectedVersion
				expPtr = &v
			}
			return withKnowledge(func(ctx context.Context, cl *client.Client) error {
				if id != "" {
					// The daemon stores whole entries, so what no flag names is taken from the one there is.
					old, err := cl.GetKnowledge(ctx, protocol.KnowledgeGetRequest{ID: id})
					if err != nil {
						return err
					}
					keep := func(flag string, value *string, was string) {
						if !cmd.Flags().Changed(flag) {
							*value = was
						}
					}
					keep("kind", &kind, old.Kind)
					keep("scope", &scope, old.Scope)
					if scope == protocol.KnowledgeScopeProject {
						keep("project", &project, old.ProjectID)
					}
					keep("key", &key, old.Key)
					keep("title", &title, old.Title)
					keep("summary", &summary, old.Summary)
					if bodyFile == "" {
						keep("body", &body, old.Body)
					}
					if !cmd.Flags().Changed("tag") {
						tags = old.Tags
					}
					if expPtr == nil {
						expPtr = &old.Version
					}
				}
				if scope == protocol.KnowledgeScopeProject && project == "" {
					var err error
					if project, err = cmdutil.CurrentProjectID(ctx, cl); err != nil {
						return fmt.Errorf("%w, or pass --scope host", err)
					}
				}
				saved, err := cl.SetKnowledge(ctx, protocol.KnowledgeSetRequest{
					Entry: protocol.KnowledgeEntry{
						ID:        id,
						Kind:      kind,
						Scope:     scope,
						ProjectID: project,
						Key:       key,
						Title:     title,
						Summary:   summary,
						Body:      body,
						Tags:      tags,
					},
					ExpectedVersion: expPtr,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(saved, []string{saved.ID}, func() {
					fmt.Printf("Saved %s (%s/%s v%d)\n", saved.ID, saved.Kind, saved.Key, saved.Version)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&id, "id", "", "Entry to change; what no other flag names stays as it is")
	f.StringVar(&kind, "kind", protocol.KnowledgeKindExperience, "Kind: experience, rule, or skill")
	f.StringVar(&scope, "scope", protocol.KnowledgeScopeProject, "Scope: project, host, or global")
	cmdutil.NamedVar(f, &project, "project", "Project ID (default: current directory's project)")
	f.StringVar(&key, "key", "", "Unique key within (kind, scope, project)")
	f.StringVar(&title, "title", "", "Short title")
	f.StringVar(&summary, "summary", "", "One-line summary for session index injection")
	f.StringVar(&body, "body", "", "Full entry body")
	f.StringVar(&bodyFile, "body-file", "", "Read body from file path (or - for stdin)")
	f.StringSliceVar(&tags, "tag", nil, "Tags (repeatable or comma-separated)")
	f.IntVar(&expectedVersion, "expected-version", 0, "Expected current version (0 for create, N for update)")
	return cmd
}

func newKnowledgeRmCmd() *cobra.Command {
	var (
		kind, scope, project, key string
		expectedVersion           int
	)
	cmd := &cobra.Command{
		Use:     "rm [id]",
		Aliases: []string{"delete"},
		Short:   "Delete a knowledge entry",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			if id == "" && key == "" {
				return errors.New("pass an entry ID or --key")
			}
			var expPtr *int
			if cmd.Flags().Changed("expected-version") {
				v := expectedVersion
				expPtr = &v
			}
			return withKnowledge(func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.DeleteKnowledge(ctx, protocol.KnowledgeDeleteRequest{
					ID:              id,
					Kind:            kind,
					Scope:           scope,
					ProjectID:       project,
					Key:             key,
					ExpectedVersion: expPtr,
				})
				if err != nil {
					return err
				}
				target := id
				if target == "" {
					target = key
				}
				cmdutil.PrintDone("deleted", target, fmt.Sprintf("Deleted knowledge %s (v%d)", target, resp.Version))
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&kind, "kind", "", "Entry kind when deleting by --key")
	f.StringVar(&scope, "scope", "", "Entry scope when deleting by --key")
	cmdutil.NamedVar(f, &project, "project", "Project ID when deleting by --key")
	f.StringVar(&key, "key", "", "Entry key")
	f.IntVar(&expectedVersion, "expected-version", 0, "Expected current version for optimistic locking")
	return cmd
}
