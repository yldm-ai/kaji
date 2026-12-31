### Files and Git

- GitHub pull request, issue, check, timeline and webhook conflict reads now automatically fall back to GitHub's REST API when GraphQL hits a rate limit, and the GitHub token pool tracks GraphQL and REST limits separately and falls back to the host login even with a single token in the pool.
