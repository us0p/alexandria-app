# App data lives inside the Library as per-device event logs

Everything the app produces (Claims, Questions, answers, schedules, XP, Note History) lives in a hidden `.alexandria/` folder inside the Library folder. It travels with the Library wherever the user syncs it (Drive, git, a copy). Two machines must never write the same file, so the synced data is an **append-only event log per device** (`.alexandria/events/<device>/…`, plain text). On startup the app merges every device's log and rebuilds its state. The SQLite database is a local cache that is never synced. Note History is the app's own record of the Note Edits it applied, kept in the same log, with reverts and Edit Conflicts handled by a three-way text merge. It does not use git.

## Considered Options

- **Single SQLite file in `.alexandria/`**: rejected. Two devices used before a sync finishes produce a Drive conflict copy or an unmergeable git file, and one session is lost.
- **App data outside the Library**: rejected. The user wants progress to travel with their notes.
- **git (go-git) as the history engine**: rejected. Note History covers only the app's own edits, so a full VCS is unnecessary. A `.git` inside `.alexandria/` would also show up as a nested repository to users who already keep the Library in git.

## Consequences

- App state is derived from events. Every state change has to be recorded as an event, and the cache must be rebuildable from the logs alone.
- The app works the same with or without git installed and with or without the user's own repository. Whether to keep `.alexandria/` out of their own git is the user's call.
- Reverting an applied Note Edit, or applying a pending one, after the user has changed the same text is an Edit Conflict, resolved in an in-app editor written for people who don't know git.
