# Alexandria runs locally as a desktop app pointed at the user's folder

The app is a local desktop program with a native window. The user points it at the folder holding their Library, and it reads, scans and edits that folder in place. We dropped the earlier plan of a hosted web app fed by zip upload, Drive link or GitHub webhook. The competitors people trust for this (Anki, Obsidian plugins) are local-first, a personal Library is private, and working on the folder directly makes Scans and Note Edits trivial. A hosted service had to upload, diff, hand back zips and open PRs.

## Considered Options

- **Hosted web app with zip, Drive or GitHub import**: rejected. Notes leave the user's machine, and Note Edits need a different return channel for each source.
- **Obsidian plugin**: not chosen. It would tie the app to one editor.

## Consequences

- The LLM provider is configurable, online (with the user's own key) or local. No server pays for LLM calls.
- There is no phone use in this model. A native window was chosen over serving the app to a browser on the home network.
- There are no GitHub, zip or Drive integrations. All edits are local file writes.
- Git and Drive keep syncing the folder outside the app. The app never commits or uploads.
- Features that need several users (leagues, rankings) and use away from the machine (a phone outside the home network) need an optional online service later.
