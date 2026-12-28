# Agent Note: A visual as a public page

Status: implemented

## Problem

A visual can be copied, saved or opened in the browser of the same computer. To show it to somebody else, the user has to send a file, which many chats and phones do not open. A page with an address is what people expect. It is also the first thing in Kaji that puts content on a server for anybody to read, so it needs a server, somebody who answers for it, and limits on what leaves the computer.

## Decision

### Who does what

- **Only a person shares.** The press says that the page becomes public and shows what goes out: the title, the size, what will be missing and what looks like a secret. The daemon first prepares the page and names it by its hash; publishing takes that hash, so what was shown is what leaves. There is no tool for agents and bots. `kaji pages share` refuses to work inside a Kaji session, as `kaji deploy apply` does. A session has a shell of the same user, so this keeps an agent from doing it in passing, and is no wall against one that sets out to get around it.
- **The daemon talks to the server**, and keeps its address, the key (sealed like the other secrets, never given to a client) and the list of what is shared. The desktop app, the phone and the command ask the daemon, so all show one list for each computer.
- **Only the visual leaves.** The upload holds the page, its title, the number of days and the passcode. It has no session, project, path, host or account name. The title is the visual's own and can be changed before sharing.
- **Secrets**: the page and the title go through the daemon's redactor for saved secrets and through `protocol.MaskKeys`. If either finds something, the app names the kind, and its button says that the page becomes public anyway; it does not mask silently, as a masked page could be wrong without anybody seeing it.

### The server

`apps/pages` is a Cloudflare Worker with a D1 database and an R2 bucket. Its address is a setting of the daemon. Without one, the apps show no way to share: Settings > Shared pages has only the form for the server, and a visual has no button.

- **Who may upload: whoever got a key from the operator.** The operator makes a key for a person and can withdraw it, which also deletes that person's pages. Each key has limits on pages, bytes and uploads per hour, and a page has a largest size. The server stores only the hash of a key.
- **Addresses** have 128 random bits. Every answer has `noindex`. A page lives for 7 days unless the user picks 1, 30 or 90, and the server accepts no page without an end.
- **Passcodes** are hashed with PBKDF2 and a secret that is not in the database, and tries are limited for each visitor and for each page. The server sets no cookie: the right passcode is answered with the page itself, and a reload asks again.
- **The page** stands in a frame with an origin of its own (`sandbox="allow-scripts"`) in a document that has an opaque origin too, by the `sandbox` of its policy. The policy is that of the card, but narrower: pictures only from the page itself, and styles and fonts only from the two public CDNs that scripts may come from. So a request, a form, a picture or a link of the page reaches no address of its author's. One way stays open: browsers have no policy for WebRTC (Chromium does not know the directive `webrtc`), so a hostile script can still pass on what a visitor types. Taking the function away with a script does not hold, because a frame inside the page has a fresh one, and a page without scripts would lose most visuals. Therefore the line below every page says never to enter a password, and the key of whoever uploads, the reports and the takedown remain the actual guard against phishing. Pictures from other addresses are missing on the public page, which the app says before sharing.
- **Stopping deletes.** The content and the title lie in R2 alone and are deleted there; then the row goes. Nothing is cached. If R2 fails, the page is already unreachable and an hourly job deletes the rest. The same job removes what has expired.
- **Abuse**: every page has a link to report it. The operator reads the reports, takes a page down, blocks its content from being uploaded again, or withdraws the key. A page that was taken down cannot be updated.
- **What is stored about visitors**: a number of views. The address of a visitor is only a keyed hash in the counters for limits, which are gone within hours.
- **Where it runs**: on a host name that serves nothing else and gets no cookies of Kaji's other sites.

### In the apps

- A visual has a Share button on the desktop, and one in its open page on a phone. The dialog and the sheet share one model (`reviewdata.ShareForm`), which sends the hash of the page the app shows. If the daemon has another page by then, nothing is shared.
- A page of the same chat can be replaced at its address, and keeps its time and passcode unless the user changes them. A visual that is public already offers this first.
- The passcode is made up by the app and shown once more next to the address, because nobody can read it later.
- Settings > Shared pages lists what the computer shares, with views, expiry and a way to stop. Pages that another computer shares with the same key have no title there, as the server never sends one.

## Alternatives considered

- **Uploads by anybody, with limits for each address** (as alma's server allows without account tokens): the easiest to use, and a free host for anybody's pages. Addresses are cheap, and the operator could only block pages, not people.
- **Accounts, or signing in with GitHub**: it names the uploader without asking the operator. Kaji has no accounts, and it would bring in a third party and personal data for a feature that a key covers. It can be added later as another way to get a key.
- **Encrypting the page with a key in the address**: the operator could not read what is stored. They could not judge a report either, the document around the page would need scripts, and the key would leak wherever the address is pasted all the same.
- **A cookie after the passcode**: no second question on reload, but then the origin has a cookie, which has to be kept away from every page on it.
- **No expiry by default**: forgotten pages would stay public for years.
- **Letting an agent ask to share, with an approval in the app**: useful, and more to get wrong. A person can press the button on the card that the agent has just shown.
- **Publishing through `kaji deploy`**: it needs a platform account and a project, and has no expiry, passcode or list.
- **Pictures from any https address, as in the card**: a page could then send what a visitor types to anybody, inside an address of a picture.

## Consequences

- Nothing is deployed with this. Sharing appears once a server's address and key are in the settings, so somebody has to run one (`apps/pages/README.md`).
- The operator is responsible for what others publish: reports have to be read, and hosting law applies to them. Nothing tells the operator of a new report yet.
- An address that is passed on opens the page for anybody. The passcode only helps as long as it does not travel with the address.
- D1 can restore a database to an earlier time for up to 30 days. That holds the hashes, sizes and times of deleted pages, never their content or title.
- Reloading a page with a passcode asks for it again.
- Somebody can use up the tries of a page with a passcode and keep others out for an hour at a time.
