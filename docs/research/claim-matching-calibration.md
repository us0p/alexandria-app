# Claim matching calibration (M7)

**Question.** Which cosine thresholds should decide that a new Claim is the same fact as an older one (automatic), probably the same (the user confirms), or new? And which pairs of active Claims are worth asking the LLM about a Contradiction?

**Answer.** `claims.MatchSame = 0.90`, `claims.MatchConfirm = 0.80`, `claims.ContradictionCandidate = 0.60`. The plan started at 0.80 for the automatic tier. Real Claims that state *different* facts in the same shape score up to 0.898, so 0.80 would merge them silently. Instead, 0.80 is where the user starts confirming: below it the pairs were different facts.

## Setup

- Model: `paraphrase-multilingual-MiniLM-L12-v2`, int8, one Claim per run (`embed.ModelID`), as the app runs it.
- Claims: extracted by the app (Gemini, extraction prompt v3) from a copy of the author's Library: `recursion.md`, `linked_lists.md` and `binary_system.md`. Then `binary_system.md` was edited slightly, deleted, and recreated without its id as `binary.md`, so the extractor reworded several facts. That gave 49 Claim texts and 1,176 pairs.
- Vectors came from the app's own vector cache (`embeddings.db`).

## Results

| Pairs | n | median | p95 | max |
|---|---|---|---|---|
| Different Claims, same Note | 355 | 0.474 | 0.880 | 0.898 (excluding identical texts) |
| Different Claims, different Notes | 821 | 0.184 | 0.397 | 0.726 |

The same fact reworded by a second extraction (true matches):

| Old | New | cosine |
|---|---|---|
| A Byte is a group of 8 bits. | A Byte (B) is a group of 8 bits. | 0.972 |
| A Kilobyte is 1024 Bytes. | A Kilobyte (KB) is 1024 Bytes. | 0.972 |
| Each individual bit in the binary system can be either 0 (unset) or 1 (set). | The binary system uses Bits to represent numbers where each single bit… | 0.912 |
| A Terabyte is 1024 Gigabytes. | A Terabyte (TB) is 1024 Gigabytes. | 0.903 |
| Computers use bits because the underlying physical system relies on transistors… | Computers use the binary system because the underlying physical system… | 0.843 |
| (spike) Uma função recursiva precisa de um caso base… / Sem caso base, a recursão nunca para. | | 0.599 |

The different facts that score highest:

| A | B | cosine |
|---|---|---|
| A Kilobyte (KB) is 1024 Bytes. | A Megabyte (MB) is 1024 Kilobytes. | 0.898 |
| A Megabyte (MB) is 1024 Kilobytes. | A Gigabyte (GB) is 1024 Megabytes. | 0.889 |
| Mutual recursion is when two functions call each other… | Mutual recursion occurs when a recursive procedure is divided among two… | 0.880 (near-paraphrase) |
| The search operation for a linked list has an O(n) runtime… | Writes to the middle of a linked list have an O(n) runtime… | 0.816 |
| The binary system uses Bits… each single bit can be 0 or 1. | A Bit (b) is an individual 0 or 1. | 0.795 |

## Decisions

- **Automatic at 0.90.** Lists of parallel facts (units, complexities) sit at 0.80–0.90. When the true old Claim exists, it is the nearest candidate and usually scores ≥ 0.90. When it does not, a sibling fact could still be the nearest at 0.85, and merging it would carry the wrong history. Above 0.90 only rewordings of the same fact were seen. The cost is that some true matches (0.843 above) wait for one click in Continuidade.
- **Confirm from 0.80 to 0.90.** Rewordings of the same fact by a second extraction scored 0.843–0.972. Same-Note near-facts reach the same band (KB vs MB, 0.898). Between 0.80 and 0.90 the two overlap, so a human must decide. Below 0.80 the Claim is simply new. Different Notes peak at 0.726.
  - The first calibration confirmed from 0.55, after the spike's hardest true paraphrase (0.599). On the real Library that tier was mostly noise. Continuidade asked to confirm "A Byte (B) is a group of 8 bits" against "The binary system uses Bits to represent numbers…" (0.58), and "The binary system is also called base-2" against "…default system utilized by computers…" (0.58). Those are different facts.
  - Restoration smoke, re-checked: the TL;DR Claim that scored 58% against its old counterpart is no longer offered. It becomes a new Claim, and the old one stays in Aposentadas.
  - Trade-off: a true match reworded that far (a summary, a TL;DR, the spike's 0.599 paraphrase) loses its review history, and Continuidade cannot restore it. The old Claim's Questions stay in Aposentadas until purged. That cost is rare and visible. A noisy confirm tier costs every re-extraction, and a wrong "É a mesma" carries the wrong history.
- **One heir per old Claim.** An old Claim is inherited by at most one new Claim. When several new Claims propose it, Continuidade offers only the best (highest similarity, then the earliest extracted), and the next best if the user rejects it. The first match in log order, automatic or accepted, inherits it and closes the other proposals. It can be inherited again only after it is Retired again. This keeps sibling facts from piling onto one card.
- **Contradiction candidates from 0.60.** About 2% of cross-Note pairs here (p95 0.397). Combined with the daily cap (10 pairs) and dedup per pair version, the LLM cost stays bounded.
- **Never merged without the LLM or the user when Revalidation just failed.** If the old Claim was retired by Revalidation of the very Note version the new Claim comes from, a high match is downgraded to confirm. The LLM had just said that text no longer supports it.

Recalibrate on a larger sample once more of the Library is extracted. Every vector is cached, so this needs no new model runs.
