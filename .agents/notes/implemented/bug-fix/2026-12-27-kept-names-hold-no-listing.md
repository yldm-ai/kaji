# Agent Note: Names kept from git's output are copies

Status: implemented

## Problem

A Go string cut out of a longer one keeps the whole longer one in memory. Three places in `packages/daemon/repo/git` cut a few short strings out of everything a git command printed and kept them for a long time. The status of a workspace, which the store holds as long as the workspace exists, took its branch, commit and upstream from the list of all changed files. The caches of commit and branch comparisons took names and patches from a diff that also has the changes they leave out, such as those of a large lockfile, and counted only what they show. The cache of file contents took its key, a blob id, from the same diff, so one small file held up to 4 MB, 256 times at most.

## Decision

What is kept is copied: the strings of a status when it is read, the names, ids and patches of a diff when it goes into a cache, and the blob id when it becomes a key. The contents of files are read one by one already and stay shared with the cache of contents. A diff that is only sent is not copied.

## Alternatives considered

- Copy every string where the output is parsed. Rejected: a diff has thousands of them, and most are sent once and forgotten.
- Count the whole output against the limit of a cache. Rejected: a comparison with a lockfile would then not be cached, though what it shows is small.
- Read git's output line by line. Rejected: the patches are needed whole, and the parser of the combined output would have to be written anew.

## Consequences

With 2,000 changed files, eight statuses held 3,271 KB and hold 3 KB now. Six comparisons of commits that each change a 1.4 MB `go.sum` held 15,780 KB and hold about 30 KB now. Putting a comparison into a cache copies up to 4 MB once.

The other long-lived lists of the daemon were looked through and keep what they hold on purpose: the file search and the marks of changed files use all names of their listing, and what comes from `gh` is decoded from JSON, which copies.

## Verification required

`TestKeptStatusHoldsNoListing` and `TestKeptDiffHoldsNoOmittedChanges` in `packages/daemon/repo/git` measure the memory in use after a garbage collection. Both fail without the copies.
