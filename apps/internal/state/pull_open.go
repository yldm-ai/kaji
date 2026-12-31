package state

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PullTarget is a change request that the search names by its number or address and that the list does not have.
type PullTarget struct {
	source pullSource
	// Repository is the owner/name path, or the project's name for a remote without one.
	Repository string
	Number     int
}

// Key identifies the target on the active host.
func (t PullTarget) Key() string { return t.source.id + "#" + strconv.Itoa(t.Number) }

// ShortRepository is the repository's name without its owner.
func (t PullTarget) ShortRepository() string {
	return t.Repository[strings.LastIndexByte(t.Repository, '/')+1:]
}

// pullNumber reads "123" or "#123".
func pullNumber(query string) (int, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(query), "#"), 10, 31)
	return int(n), err == nil && n > 0
}

// pullTargets are the change requests query names in the repositories of sources: of every one for a number, of its own for an address.
func pullTargets(query string, sources []pullSource) []PullTarget {
	ref, isAddress := protocol.ParseChangeRequestURL(query)
	number, isNumber := ref.Number, isAddress
	if !isAddress {
		number, isNumber = pullNumber(query)
	}
	if !isNumber {
		return nil
	}
	var out []PullTarget
	for _, src := range sources {
		if src.remote == "" || isAddress && !gitremote.Same(src.remote, "https://"+ref.Host+"/"+ref.ProjectPath) {
			continue
		}
		remote, _ := gitremote.Parse(src.remote)
		out = append(out, PullTarget{source: src, Repository: cmp.Or(remote.Path, src.name), Number: number})
	}
	return out
}

// Targets are the change requests the search names that are not in the list, which Open reads (tracked).
func (p *PullsState) Targets() []PullTarget {
	repo, items := p.Repository.Get(), p.Items.Get()
	return slices.DeleteFunc(pullTargets(p.Query.Get(), pullSources(p.app.Projects.Get())), func(t PullTarget) bool {
		return repo != "" && !strings.EqualFold(repo, t.Repository) || slices.ContainsFunc(items, func(it PullRequest) bool {
			return it.Info.Number == t.Number && (it.ProjectID == t.source.id || strings.EqualFold(it.Repository, t.Repository))
		})
	})
}

// Elsewhere reports that the search is the address of a change request whose repository is no project of the active host (tracked).
func (p *PullsState) Elsewhere() bool {
	query := p.Query.Get()
	_, ok := protocol.ParseChangeRequestURL(query)
	return ok && len(pullTargets(query, pullSources(p.app.Projects.Get()))) == 0
}

// Open reads the change request t, whatever its state, and selects it. It stays in the list until the app closes or shows another host.
func (p *PullsState) Open(t PullTarget) {
	if p.Opening.GetUntracked() != "" {
		return
	}
	cl := p.app.askedClient()
	if cl == nil {
		return
	}
	p.opening++
	seq := p.opening
	p.Opening.Set(t.Key())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pr, err := cl.GetPRChecks(ctx, t.source.path, t.Number)
		p.app.Scope.Post(func() {
			if p.opening != seq {
				return
			}
			p.Opening.Set("")
			if err != nil {
				p.app.NotifyError(p.app.UserError(err))
				return
			}
			it := newPullRequest(t.source, *pr)
			it.Opened = true
			p.insert(it)
		})
	}()
}

// insert puts an opened change request where its date belongs and selects it.
func (p *PullsState) insert(it PullRequest) {
	p.app.Scope.Batch(func() {
		p.Items.Update(func(items []PullRequest) []PullRequest {
			if _, ok := find(items, it.Key()); ok {
				return items
			}
			items = append(slices.Clone(items), it)
			sortPulls(items)
			return items
		})
		if !it.In(p.Filter.GetUntracked(), p.app.Scope.Now()) {
			p.Filter.Set(PullsAll)
		}
	})
	p.Select(it.Key())
}
