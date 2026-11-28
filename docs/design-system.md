# Design system

Source for the ITCSS `settings` layer. Every colour pair listed here was checked against WCAG AA: 4.5:1 for text, 3:1 for icons and large text.

## Principles

- **Calm by default, loud on rare moments.** Flat surfaces and short transitions in daily use. Gradients and celebration animations appear only when something special happens (level completed, Topic Level up, Achievement unlocked).
- **Colour is never the only signal.** Every answer state carries an icon and a word ("Correct", "Partial", "Wrong").
- **Dark first.** The light theme inverts the base colours. Accents get darker variants only where they are used as text.

## Base palettes

| Token | Hex | | Token | Hex |
|---|---|---|---|---|
| `orange` | `#FAA916` | | `dark-cyan` | `#21897E` |
| `white` | `#FBFFFE` | | `ocean-mist` | `#3BA99C` |
| `dim-grey` | `#6D676E` | | `pearl-aqua` | `#69D1C5` |
| `carbon-black` | `#1B1B1E` | | `maya-blue` | `#7EBCE6` |
| `deep-crimson` | `#96031A` | | `soft-periwinkle` | `#8980F5` |
| `straw` (partial) | `#ECDD7B` | | `emerald` (Impecável only) | `#2BB673` |
| | | | `lime` (Impecável only) | `#B4E77A` |

## Roles

| Family | Colour | Role |
|---|---|---|
| Base | carbon + surface tints | Backgrounds and surfaces |
| | white | Primary text |
| | dim-grey (text tint below) | Secondary text, borders, locked items |
| Energy | orange | Primary action, focus, links, XP, Streak, Combo, Coins |
| Success | pearl-aqua | **Correct answer** |
| | ocean-mist | **Daily Mission completed**, success states |
| | dark-cyan | Fills only, never text: progress bars, selected item |
| Partial | straw | **Partial answer** |
| Milestone | soft-periwinkle | **Level up** (Challenge Level unlocked, Topic Level) and Achievements |
| Info | maya-blue | Rechecks, pending Change Review, Knowledge Gaps, neutral notices |
| Error | deep-crimson | **Wrong answer**, broken Combo, Purge, Edit Conflict |

Why each answer state gets its own colour: pearl-aqua and maya-blue are almost identical to someone with tritanopia, so they never stand for opposite states. Correct (pearl-aqua), partial (straw) and wrong (crimson) stay distinguishable under deuteranopia, protanopia and tritanopia.

## Theme tokens

### Dark (default)

| Token | Value | Notes |
|---|---|---|
| `surface-0` | `#1B1B1E` | App background |
| `surface-1` | `#252529` | Sidebars, list column |
| `surface-2` | `#2E2E33` | Cards, selected item |
| `surface-3` | `#38383E` | Popovers, menus |
| `text` | `#FBFFFE` | ≥ 11.5 on all surfaces |
| `text-muted` | `#A7A2A8` | ≥ 4.6 on all surfaces |
| `accent-orange-text` | `#FAA916` | |
| `accent-success-text` | `#69D1C5` | |
| `accent-mission-text` | `#40B6A8` | ocean-mist lightened to pass on `surface-3` |
| `accent-partial-text` | `#ECDD7B` | |
| `accent-milestone-text` | `#9F98F7` | periwinkle lightened to pass on `surface-3` |
| `accent-info-text` | `#7EBCE6` | |
| `accent-error-text` | `#FC7B8F` | crimson fails as text on dark (1.9), so a light tint |

### Light

| Token | Value | Notes |
|---|---|---|
| `surface-0` | `#FBFFFE` | |
| `surface-1` | `#F2F6F5` | |
| `surface-2` | `#E9EDEC` | |
| `surface-3` | `#E0E4E3` | |
| `text` | `#1B1B1E` | ≥ 13.4 on all surfaces |
| `text-muted` | `#686269` | ≥ 4.6 on all surfaces |
| `accent-orange-text` | `#954F00` | Saturated, so XP still stands out on light |
| `accent-success-text` | `#006E5F` | Saturated |
| `accent-mission-text` | `#276E66` | |
| `accent-partial-text` | `#765F00` | Saturated |
| `accent-milestone-text` | `#5447F1` | |
| `accent-info-text` | `#1E699B` | |
| `accent-error-text` | `#96031A` | crimson works as text on light (≥ 6.3) |

## Usage rules

1. **An accent used as a fill (button, badge, banner) carries `carbon` text.** This works in both themes without change (orange 8.8, pearl-aqua 9.4, periwinkle 5.3, straw 12.4).
2. **Exception: crimson fills carry `white` text** (9.0).
3. **An accent used as standalone text or an icon** uses that theme's `accent-*-text` token, never the base hex.
4. **dark-cyan never carries or is used as text.** It is under 4.5 against everything.
5. **Answer states are filled chips, never coloured text alone.** Correct, Partial and Wrong show as a filled chip (icon + word), and the card or option behind gets a tint of the same colour (about 12–16% mixed into the surface). XP gains show as a filled orange chip. This keeps them prominent on the light theme, where accent text is necessarily dark and muted.

## Gradients

Used only on celebration screens. Never on permanent elements (XP bar, header).

- **Impecável** (level 3 with no mistakes): `emerald → lime`, a green gradient used for nothing else. Carbon text is at least 6.6 at its darkest point.
- **Every other celebration** (level completed, Topic Level up, other Achievements): `soft-periwinkle → pearl-aqua`.

## Motion

Subtle: short transitions, animated XP count-up, one animation at the end of a level and on Achievements. No sound. Everything respects `prefers-reduced-motion`.

## Typography

- **IBM Plex Mono**: UI chrome, numbers (XP, timer, Combo), code.
- **IBM Plex Sans**: long-form text, including Note excerpts, Questions, Corrections and explanations.
- Both are embedded in the app binary (OFL licence). The app is offline, so no Google Fonts requests.

## Layout

- **Opening screen: today's dashboard.** Streak, items due, Daily Missions and "Start Daily Review".
- **Browsing: three panes** (navigation and Topics, list, detail), as in the reference. Used for the Library, Claims per Note, Knowledge Gaps, Note History, Change Review and Retired items.
- **Sessions: full-screen focus mode.** One Question at a time and nothing around it. Used for the Daily Review and Challenges. Leaving the session returns to the three-pane layout.

Reference: [Super Notes (Dribbble)](https://cdn.dribbble.com/userupload/7738763/file/original-d3463ccdff1201de9eb7eabecaef5a7b.png)
