# Kaji pages

A small server for visuals that people share from Kaji as a public page: a Cloudflare Worker with a D1 database and an R2 bucket. Why it works as it does is in [the note about it](../../.agents/notes/implemented/architecture/2026-12-29-a-visual-as-a-public-page.md).

Whoever runs it answers for what is published on it. Give keys only to people you know, read the reports, and take down what must not be there.

## Run your own

You need a Cloudflare account and [Wrangler](https://developers.cloudflare.com/workers/wrangler/). Passcodes take more CPU time than the free plan of Workers allows, so pages with one need the paid plan.

Use a host name that serves nothing else and gets no cookies from other sites of yours. The `workers.dev` address that a Worker has by itself is one. For a domain of your own, set `routes` in `wrangler.jsonc` and `workers_dev` to `false`.

```sh
pnpm install
pnpm exec wrangler deploy
pnpm exec wrangler d1 migrations apply DB --remote
openssl rand -hex 32 | pnpm exec wrangler secret put HASH_KEY
openssl rand -hex 32 | tee /dev/tty | pnpm exec wrangler secret put OPERATOR_KEY
```

The last command shows the operator key: keep it in a password manager. `HASH_KEY` never has to be seen again; with another one, the passcodes of shared pages stop working.

`vars` in `wrangler.jsonc` holds the limits for each key.

## Operate it

Every request carries `authorization: Bearer <operator key>`.

| Request                                           | What it does                                                                                            |
| ------------------------------------------------- | ------------------------------------------------------------------------------------------------------- |
| `POST /operator/uploaders` with `{"name": "Ada"}` | Makes a key, which is shown this once. It goes into Kaji's settings together with the server's address. |
| `GET /operator/uploaders`                         | Lists who has a key, with their pages and bytes.                                                        |
| `DELETE /operator/uploaders/<id>`                 | Withdraws a key and deletes all its pages.                                                              |
| `GET /operator/reports`                           | Lists what visitors reported, the newest first. Reports are kept for 90 days.                           |
| `DELETE /operator/reports/<page>`                 | Closes the reports about a page.                                                                        |
| `DELETE /operator/pages/<page>`                   | Takes a page down and closes its reports. With `?block`, nobody can upload the same content again.      |

## Work on it

`pnpm dev` runs it on this computer, with `OPERATOR_KEY` and `HASH_KEY` from a `.dev.vars` file. `pnpm test` runs the bundle that a deploy would upload in `workerd`; `pnpm check` checks format, lint and types.
