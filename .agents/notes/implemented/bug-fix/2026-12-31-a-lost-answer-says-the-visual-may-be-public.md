# Agent Note: A lost answer says that the visual may be public

Status: implemented

## Problem

When the pages server had made a page and its answer was lost, `kaji pages share` ended with "the pages server … does not answer: EOF", and the app said the same in its own words. The visual stayed public, and whoever read that took it for not shared.

An update of a page that the computer could not note, for example on a full disk, ended with the error of the database alone, although the page already showed the new visual.

## Decision

- A request to share that got a connection and no clear answer ends with a code of its own, `shared_page_unconfirmed`. That is a connection that closes, an answer that breaks off, and an answer of the 5xx kind, from the server or from a gateway before it. The message says that the visual may be public, that `kaji pages ls` shows it and that `kaji pages stop` ends it. For an update it says that the page may show the new visual, and that sharing it there again settles it. The apps say it in their language. An app that does not know the code yet shows the message.
- A request that got no connection keeps `shared_page_unreachable`, and a refusal of the server keeps its code: nothing can be public then.
- An update that was not noted says at which address the new visual shows. A new page that was not noted is still deleted again, as before.

## Alternatives considered

- **Finding the page in the server's list and deleting it**: the person would have nothing to do. The server gives a page its ID and lists neither title nor content, and another computer may share with the same key at the same moment. The page of somebody else could be deleted, and one that the server is still making would be missed.
- **An ID or key that the daemon chooses for a page**: a repeated request could then never make a second page, and a lost one could be deleted safely. It changes what the server and the database of every operator accept, and daemons would have to work with servers that do not know it yet. It is worth doing if lost answers turn out to be common.
- **Asking the list whether anything is new, to be able to say that nothing is public**: the server may still be at work when the connection closes, so a list without the page proves nothing.

## Consequences

- A connection that breaks while the page is still being sent also says that the visual may be public, although the server cannot have made it.
- The page found with `kaji pages ls` has no title, because the computer never learned its ID.
- An answer that is lost while the time or the passcode of a page is changed, or while a page is stopped, still only says that the server does not answer. Repeating these does no harm.

## Verification

- `TestALostAnswerSaysThatTheVisualMayBePublic`, `TestARequestThatNeverArrivedLeavesNoDoubt` and `TestAnUpdateThatIsNotNotedSaysWhatThePageShows` in `packages/daemon/media/sharedpages`.
