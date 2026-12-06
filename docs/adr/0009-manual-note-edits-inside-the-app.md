# Edits the user types inside the app are written straight to the Note

ADR 0001 says the app changes the Library only through Note Edits that the user approves in a Change Review. The user now wants to fix a Note without leaving the Daily Review, by opening it in a side panel and typing. Those edits are the user's own, just as if they were made in their usual editor, so they are written straight to the file and do not go through Change Review. They are not part of Note History either, which records only the app's own edits.

Edits the model proposes from that panel, for example after a web search, are still Note Edits. They are approved in place or later in Change Review.

## Considered Options

- **Route manual edits through Change Review**: rejected. Approving your own typing is ceremony with nothing to review, and it would make a quick fix during a session slow.
- **No in-app editor; open the file in the user's editor**: rejected. It breaks the session, and there is no reliable "open in editor" across every OS and setup.

## Consequences

- Before saving, the app checks that the file has not changed on disk since the panel loaded it. If it has, it refuses to overwrite and offers to reload, the same rule ADR 0001 sets for Note Edits.
- The next Scan picks the change up like any other edit, so Claims are revalidated as usual.
