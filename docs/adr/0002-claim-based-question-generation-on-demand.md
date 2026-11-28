# Questions are generated from Claims, on demand, into reusable pools

LLM-generated Questions have to be coherent with the Note and cheap to reuse. The app does this in two steps. First, it extracts atomic **Claims** from each Note version, each one traceable to the passage it came from. Second, it generates **Questions** per Claim. Questions are produced lazily: only when a Claim's (or a Link's) **Question Pool** runs short of Questions the user hasn't flagged as bad. Some formats (cloze, true/false) are derived from a Claim without calling the LLM.

## Considered Options

- **Per-section generation keyed by content hash**: simpler, but a section is an arbitrary unit. It mixes several facts, and Knowledge Level can't be measured on it.
- **Eager generation for every Note**: wastes LLM calls on content the user may never be asked about.

## Consequences

- Claim is a first-class entity. Knowledge Level is measured per Claim and rolled up to Note and Topic.
- Editing a Note re-extracts Claims only for the passages that changed. The Questions affected go through Revalidation instead of being discarded.
- The first session on a brand-new Note may wait on generation. Challenges avoid this by using only Questions the user has already seen.
