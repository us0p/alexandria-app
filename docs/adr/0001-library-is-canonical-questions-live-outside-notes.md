# The Library is canonical and owned by the user; the app changes it only through approved Note Edits

Notes are hand-written Markdown that the user owns and edits with their own tools (Obsidian, git, Drive sync). They are the source of truth for knowledge. Questions, review history and feedback belong to the app and live only in the app, never written inside Notes. The app does need to change files sometimes (adding a missing `id`, and later fixing wrong statements), so that the user can focus on gathering and distilling content. It writes those changes straight into the Library folder as **Note Edits**, but only after the user approves them together in one **Change Review**, a view grouped by file and shown side by side, like approving a pull request. Every version the app records can be compared and reverted file by file in **Note History**. Before writing, the app checks that the file has not changed since it last read it. If it has, it reports a conflict instead of overwriting.

This replaces the earlier approach, where Q/A pairs were written by hand in a `## Flashcards` section and extracted by `flashcard_generator`. That approach was too much work and cluttered the Notes.

## Considered Options

- **Q/A pairs written in Notes (previous approach)**: rejected. Too much upkeep, it pollutes Notes, and it can't produce varied formats.
- **Strictly read-only app**: rejected. The user wants the app to handle structural upkeep so they don't have to.
- **App as owner/editor of the Library**: rejected. The user keeps working in their own tools, and the files are theirs.

## Consequences

- The 397 existing hand-written flashcards are dropped, not imported. The app generates Questions from scratch.
- An approved Note Edit that collides with a change the user made stays pending and is shown as a conflict.
- When a Note changes, the Questions about it are revalidated against the new text rather than edited.
