### Connected accounts and Cloudflare service page

- Sign in to Cloudflare, GitHub, Google, and Linear from your phone by tapping Connect, approving in your browser, and returning automatically while your computer encrypts and stores the credentials. Manual API token paste stays tucked away under a collapsed Advanced option.
- Replaced the embedded Cloudflare dashboard with Kaji's native Cloudflare Connected Service page showing live account, domains & DNS, Workers, R2 storage, and D1 database status alongside one-tap actions agents can run (`cloudflare_status`, `cloudflare_dns_records`, `cloudflare_purge_cache`, `cloudflare_d1_query`) without ever seeing raw credentials.
