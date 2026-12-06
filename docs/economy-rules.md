# Economy rules

The rules of Daily Missions, Achievements, the Shop and the Topic Level (M9). The product owner decided them. The pure rules live in `internal/economy` and `internal/progress`, the derivation in `projection.Economy`, and the sessions in `internal/workspace/economy.go`.

## Coins are derived, never recorded

Every Coin comes from a source event, applied in `eventlog.Compare` order:

- A Challenge level's first completion: from `challenge.finished` (`projection.Challenges`).
- Daily Missions and Achievements: from the events that meet them (`projection.Economy`).
- `coins.earned`: only for Coins that no other event implies.

The economy projector runs after every other projector, so when it applies an event, the other tables already include that event and nothing later. It decides what the event earns from the log up to that point. Each credit has a unique key (`mission:<day>:<id>`, `mission_bonus:<day>`, `achievement:<id>`), so it is paid once per merged log. A sync that brings an event sorting before one already applied makes the cache rebuild, so incremental application equals a full replay. Every Coin source has a two-device merge test.

The economy's own events are facts, never credits:

| Event | Fact |
|---|---|
| `mission.drawn` | the day's Daily Missions, as one device drew them |
| `mission.swapped` | the day's swap |
| `mission.review_cleared` | a device saw nothing left due in the day's Daily Review |
| `shop.freeze_bought` | a Streak Freeze purchase, valid or not, with the `price` it was made at |
| `celebration.dismissed` | banners the user closed |

`scan.applied` also carries `closedGaps`: the new paths that Links already pointed to.

## Daily Missions

- **Three per day.** The first is always "Concluir a Daily Review". The other two are drawn from the missions eligible that day, by a shuffle seeded with the local day and the Library id. The same day, Library and eligibility give the same draw on every device.
- **The draw is recorded** on the first look of the day, so the missions do not change as the day goes on. A device that already sees a synced draw of the day uses that draw. Two devices that draw offline each keep their own.
- **Eligibility and completion:**

  | Mission | Eligible when | Done when (on that local day) |
  |---|---|---|
  | Concluir a Daily Review | always | a device records `mission.review_cleared`, after a block or on the dashboard, when nothing is left due (which includes a day when nothing was due) |
  | Responder 2 blocos | ≥ 20 items due | a second block of the day is completed |
  | Completar qualquer nível de Timed Challenge | a level is unlocked and not blocked | a Timed Challenge run is completed (not timed out) |
  | Completar um nível com combo ≥ 50% | same | a completed run with Combo × 2 ≥ Questions |
  | Completar um nível de Connection Challenge | a Connection level is unlocked and not blocked for some Topic | a Connection run is completed (not timed out) |
  | Resolver todos os Rechecks | Rechecks are pending | an answer clears a Recheck and none are left |
  | Fechar uma Knowledge Gap | open Knowledge Gaps exist | a Scan adds a Note, or renames one, to a path that was a Gap |
  | Adicionar conhecimento | always | a Note version's extraction yields ≥ 3 Claims whose text no earlier version of that Note had |

- **One swap per day.** The swapped mission is replaced by the next one in the draw's recorded order. Only the first valid swap of a day, in log order, counts. A swap is valid only for a mission of that day's draw that is not done yet, and the replacement must not be offered already. The Daily Review cannot be swapped.
- **Rewards.** Each mission offered by any of the day's draws and done earns 10 Coins, up to 3 missions. Once every mission of one draw is done, the day also earns the 10-Coin bonus. A day earns at most 40 Coins. A mission met before the draw is paid when the draw arrives. When two devices' eligibility differs, a mission completed on any device counts.

## Achievements

One-time, tiered where listed, and none is secret. None rewards volume. Each is unlocked by the event that makes its measure reach the target, and pays its Coins once.

| Achievement | Coins | Unlocked by |
|---|---|---|
| Streak of 7 / 30 / 100 / 365 days | 25 / 50 / 100 / 100 | the first completed exercise of the day that brings the Streak to the target |
| Primeiro nível | 25 | any completed Challenge level |
| Sem erros (2.0×) | 50 | a completed level with every answer right |
| Os três níveis | 50 | a completion that leaves levels 1–3 of a Topic completed |
| Impecável | 100 | `challenge.impecavel_met` |
| Primeira conexão | 50 | the first completed Connection level |
| 50 / 250 / 1000 Mature Claims | 25 / 50 / 100 | an answer, Dispute or voided answer after which that many active Claims are Mature at once |
| Topic dominado | 100 | a Topic reaching Topic Level 5 |
| Gaps closed 1 / 10 / 50 | 50 / 50 / 100 | Scans that closed that many Knowledge Gaps in total |
| Contradição resolvida | 50 | an applied correction whose Source is `contradiction`: M7 proposes it for a judged Contradiction, and the user approves it |
| Nota corrigida | 25 | an applied Note Edit of kind `correction` that the user flagged (not one for a Contradiction) |

## Streak

- A day counts for the Streak when the user completed at least one exercise with at least one real answer: a Daily Review block, a Challenge played to its end (completed or timed out), or a Focus Session. A block whose positions were all skipped or reported does not count.
- A skip ("Pular") is a Wrong answer with no response, recorded with `skip: true` and never sent to the model. It earns no XP of its own and closes its position. A block earns its XP, and counts for the Streak and the Missions, only when at least one position was really answered, neither skipped nor reported.
- A day with nothing done breaks the Streak unless a Streak Freeze covers it. (Before M12, a day with nothing due did not break it.)
- A Challenge run counts when it ended as completed or timed out (not abandoned) and at least one of its Questions was answered. A block counts when it is closed and at least one position was answered.
- **One list of sources.** `projection.exerciseSources` (`review_queries.go`) lists the SELECTs of the days with a completed exercise: today the Daily Review blocks and the Challenge runs. The Streak, the Freezes, the Achievements and the dashboard all read that list, so a new kind of exercise joins by adding one line to it, and bumping `projection.Economy`'s version. The Focus Session needed no line: it is a Daily Review block of kind `focus` (`review_blocks.kind`), so `countedBlock` already counts it. It earns half the XP the same Questions would earn in blocks: 1 XP per Question (10, 20 or 30 for a full session, pro-rated by the items drawn), is not a Daily Review block for the Missions, and its new Claims do not use the daily intake.
- **A block counts on the day it was completed**, not the day it started: a Focus Session left open can be resumed on a later day, and `block.completed` carries the local day of its completion. (Blocks completed before this fix carry the day they started.)
- The Streak is counted in the order of the log: the first exercise counted on a day adds one day (and may unlock a Streak Achievement), the next ones that day add nothing.

## Shop and Streak Freeze

- The Shop sells only the **Streak Freeze**, at **300 Coins** (raised from 100 in M12: Freezes were too easy to earn). A user holds **at most 2**.
- **The price travels with the purchase.** `shop.freeze_bought` carries the `price` it was bought at. A purchase recorded before M12 has none and counts as 100 (`economy.LegacyFreezePrice`), so it stays valid at the price it had, whatever the date. New purchases write 300. The projection checks the balance against the event's own price and keeps it per purchase (`economy_freezes.price`), so the Coins spent never change when the price does. A purchase an older app writes after M12 (no price) is read as 100 too.
- **A purchase is decided at its place in the log.** It is valid when the balance as of that event is at least the price and fewer than 2 Freezes are held. Otherwise it is recorded as refused (`coins` or `limit`) and costs nothing. When two devices buy the last allowed Freeze offline, the purchase that sorts first is valid and the other is refused.
- **Consumption is automatic.** A local day is closed once an event of a later day is applied. A closed day is missed when no exercise was completed that day (see Streak above). Since M12 a day with nothing due is no exception: a Challenge or a Focus Session is always available. A missed day with a Streak to protect consumes the oldest held Freeze, and the Streak survives (the day neither counts nor breaks it). With no Freeze, the Streak breaks. With no Streak, nothing is consumed. The days the log has not closed yet (no event since) are settled the same way when the dashboard is read, without recording anything. The Streak (`progress.ComputeStreak`) gets these days through the `progress.Freezer` seam.

## Topic Level

- Level n (1–5) needs at least n × 20% of the Topic's active Claims to be Mature (FSRS stability ≥ 21 days). Level 1 is the floor. **Level 5 also needs at least 20 Claims.** The comparison uses exact integer arithmetic.
- Adding a Note adds Claims that are not Mature yet, so it can lower the level.
- Only active Claims count, toward the Topic Level and toward Mature Claims: a Claim matched to an older one (M7) counts once, as the Claim it continues as, and a Retired or Purged Claim counts zero. A match, a Retirement or a Revalidation recomputes every Topic, since a restored Claim brings its card back and a retired one may move to another Note. A level above the Topic's best so far is celebrated once. A new Topic's first level is not.
- The Topic Level shows on Desafios and in the Topic list.

## Celebrations

New Topic Level ups and Achievements show in a banner on Hoje until dismissed. Dismissal is the `celebration.dismissed` event, so a banner does not come back on another device. Achievements use the periwinkle → pearl-aqua gradient, and Impecável uses emerald → lime.

## Open points

- **Topic Level thresholds:** this note reads "20 / 40 / 60 / 80 / 100%" as the share each level needs, so level 5 needs 100% Mature (and 20 Claims). Under the other reading (bands of 20%), level 5 would start at 80%. Switching means changing `progress.TopicLevelThresholds`.
- **Time zones:** a local day is decided by the device's time zone when the cache is built. Devices in different time zones may close a day at different times. A full rebuild on one device always gives the same result.
