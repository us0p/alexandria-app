# Exclusion Rules are recorded in the event log, not in the Notes or per machine

The user can exclude folders and files of the Library from studying (Notes copied from elsewhere produce wrong Claims). Excluding them retires their Claims, and retirement is recorded in the event log that every device replays (ADR 0004). The choice is stored as events in `.alexandria/`. It is never written into the Notes or into a file the user maintains.

Since M13 (December 2026) the choice is a list of Exclusion Rules in `.gitignore` syntax, edited as text in Settings. A button opens a picker of the Library's folders and files: ticking one adds its line. The first version ignored whole folders through a tree of checkboxes where the user unticked what to leave out. That was hard to read and could not reach single files or extensions. The folders it recorded become rules.

## Considered Options

- **A per-machine setting (`settings.json`)**: rejected. One device would retire Claims that another device still studies, and the two would fight over them through the shared log.
- **A marker in the Notes or an ignore file in the Library (`.alexandriaignore`)**: rejected. The user does not want app configuration mixed with their notes, and Obsidian hides dotfiles, so the file could not be edited there anyway.
- **Folders and extensions only, without patterns**: rejected. `.gitignore` syntax covers folders, extensions and single files with one rule, and many users already know it.

## Consequences

- Every device of a Library excludes the same files.
- A Note that no rule excludes any more gets its Claims back with their history, the same way a deleted Note that comes back does.
- Before saving, Settings previews how many Notes the new text excludes and how many Claims will be retired or restored.
