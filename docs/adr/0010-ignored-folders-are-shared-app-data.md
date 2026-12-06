# Ignored Folders are recorded in the event log, not in the Notes or per machine

The user can exclude folders of the Library from studying (Notes copied from elsewhere produce wrong Claims). Ignoring a folder retires its Claims, and retirement is recorded in the event log that every device replays (ADR 0004). The choice is set in Settings, through a tree of the Library's folders, and stored as events in `.alexandria/`. It is never written into the Notes or into a file the user maintains.

## Considered Options

- **A per-machine setting (`settings.json`)**: rejected. One device would retire Claims that another device still studies, and the two would fight over them through the shared log.
- **A marker in the Notes or an ignore file in the Library**: rejected. The user does not want app configuration mixed with their notes.

## Consequences

- Every device of a Library ignores the same folders.
- Including a folder again restores its Claims with their history, the same way a deleted Note that comes back does.
