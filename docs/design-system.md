# Design system

The console exists so that a DBA can decide on a change from its evidence. This document is the source of truth for the console's look and behavior; `web/src/styles/tokens.css` and `web/src/components/proof/` implement it. A UI change that departs from it updates this file in the same pull request.

## Principles

1. **A DBA decides in 30 seconds.** The verdict, the reason for it, and the decision panel are visible without scrolling on a 1280×800 screen. The first screen answers: what changes, what it locks, what broke, what was not checked, and can I approve it.
2. **Evidence before opinion.** Every claim on screen points to numbered observations (`O-7`). Model notes are shown last, labelled as model notes, rendered as plain text, and never decide anything. Every proof carries the label "evidence from this workload on this clone".
3. **Color is never alone.** Every status has a color, an icon and a text label. Removing color (grayscale, color-blind modes) loses no information.
4. **Honest about gaps.** Lower-bound values render as "≥ 150 ms". Probe errors render as errors, never as short stalls. "Not checked" and warnings are always shown, even when empty ("None reported").
5. **No surprise actions.** A decision shows the exact content it binds to (proof digest, manifest sha, environment) and requires typing the change id before it is sent. Disabled actions always say why.

## Tokens

All tokens are CSS custom properties on `:root` (light) and `.dark` (dark), exposed to Tailwind through `@theme`. Components use semantic tokens only, never raw palette values.

### Status tones
Each tone has `fg` (text and icon), `bg` (surface) and `border`. Contrast of `fg` on `bg` and on the page background is ≥ 4.5:1 in both themes.

| Tone | Light fg / bg / border | Dark fg / bg / border | Icon (lucide) |
|---|---|---|---|
| `red` | `#b91c1c` / `#fef2f2` / `#fecaca` | `#fca5a5` / `#2a1215` / `#7f1d1d` | `octagon-x` |
| `amber` | `#92400e` / `#fffbeb` / `#fde68a` | `#fcd34d` / `#2a1f0b` / `#78350f` | `triangle-alert` |
| `green` | `#166534` / `#f0fdf4` / `#bbf7d0` | `#86efac` / `#0f2a1a` / `#14532d` | `circle-check` |
| `neutral` | `#334155` / `#f1f5f9` / `#cbd5e1` | `#cbd5e1` / `#1e293b` / `#334155` | `circle-dashed` |

### Status mapping
| Domain | Value | Tone | Label |
|---|---|---|---|
| Proof verdict | `red` / `amber` / `green` | red / amber / green | "Red: do not approve" / "Amber: incomplete evidence" / "Green: evidence holds" |
| Invariant status | `held` / `broken` / `unobserved` | green / red / amber | "Held" / "Broken" / "Unobserved" |
| Attack status | `held` / `broke` / `inconclusive` | green / red / amber | "Held" / "Broke" / "Inconclusive" |
| Change request status | `rehearsed_red` / `_amber` / `_green` | as verdict | "Rehearsed: red" … |
| | `approved`, `approved_with_exception` | green, amber | "Approved", "Approved with exception" |
| | `draft`, `linted`, `stale`, `rejected`, `deployed` | neutral | "Draft", "Linted", "Stale", "Rejected", "Deployed" |

`approved_with_exception` stays amber: an exception never turns a proof green.

### Surfaces and text
| Token | Light | Dark |
|---|---|---|
| `background` | `#ffffff` | `#0b1220` |
| `foreground` | `#0f172a` | `#e2e8f0` |
| `muted` (surface) | `#f8fafc` | `#111a2e` |
| `muted-foreground` | `#475569` | `#94a3b8` |
| `border` | `#e2e8f0` | `#1e293b` |
| `primary` / `primary-foreground` | `#1d4ed8` / `#ffffff` | `#93c5fd` / `#0b1220` |
| `ring` (focus) | `#2563eb` | `#60a5fa` |

### Typography
Sans: system UI stack. Mono (`font-mono`): SQL, ids, digests, numbers in tables (tabular figures).

| Step | Size / line height | Use |
|---|---|---|
| `xs` | 12 / 16 | table meta, timestamps |
| `sm` | 14 / 20 | body in tables and panels |
| `base` | 16 / 24 | body |
| `lg` | 18 / 28 | section titles |
| `xl` | 20 / 28 | page title |
| `2xl` | 24 / 32 | verdict headline |

Weights: 400 body, 500 labels, 600 headings.

### Spacing and radius
Spacing scale (4 px base): `1`=4, `2`=8, `3`=12, `4`=16, `6`=24, `8`=32, `12`=48. Sections are separated by `6`; rows inside a table use `2`. Radius: `sm`=4 px (badges), `md`=6 px (inputs, buttons), `lg`=8 px (cards, panels).

## Themes
Light and dark. The default follows `prefers-color-scheme`; the header toggle stores the choice locally. Both themes use the same semantic tokens; every tone pair is checked for ≥ 4.5:1 contrast.

## Components

| Component | Purpose | Rules |
|---|---|---|
| `VerdictBadge` | Proof verdict | Icon + label text; `size="lg"` in the page header. `aria-label` "Verdict: Red, do not approve". |
| `StatusBadge` | Invariant, attack, change request status | Same tone mapping; label always visible. |
| `InvariantRow` | One invariant in the invariants table | Status, id, required/optional, budget, measured, evidence links to observation rows. Measured is shown for every budget invariant, held ones included, so the margin is visible: the largest value among the cited observations of the invariant's own subject and, for stall budgets, its own probe (read or write), errors left out; "≥ N ms" for a lower bound (screen readers: "at least N ms"); "—" when there is none. A `lock_wait/v1` proof judges stall budgets on lock waits, so their cell shows every cited lock wait and, muted, the total latency that is not budgeted ("lock wait 0–9.2 ms, total 350 ms"), worded as the Markdown comment; one sentence above the table says so. |
| `ObservationTable` | All observations | `<table>` with caption; value column renders "≥ N ms" for lower bounds (screen readers: "at least N ms"), "Error: …" in amber for failed probes; row `id` anchors `obs-O-n`. |
| `AttackCard` | One attack | id, origin, status, invariant, parameters, and the report split into **Tried / expected / got**; falls back to the full report when it cannot be split. |
| `NotCheckedList` | `not_checked` | What + why; states "Never changes the verdict"; "None reported" when empty. |
| `WarningsList` | `warnings` | What + evidence links; states "Never changes the verdict". |
| `ManifestFingerprint` | Proof digest and manifest sha | Mono, shortened with the full value available as text for copy and screen readers. |
| `DecisionPanel` | Approve, approve with exception, reject | Disabled actions list their reason (not a DBA, author of the change, verdict not green, stale). Confirmation shows the exact action, change id, version, verdict, proof digest, manifest sha and environment (for every action, reject included), and requires typing the change id. It is bound to that content: if the change, proof, environments or action availability change while it is open, it closes with a visible notice. Switching action clears the typed id and reason. Exception and reject require a reason (exception ≥ 20 characters). A failed or rejected request shows its error and allows retry. |
| Verdict summary | Reasons beside the verdict badge (`web/src/lib/summary.ts`) | Headline from `proof.verdict`, never from an empty reason list. Broken/unobserved invariants show the measured value next to the budget ("write stall 1,580 ms vs budget 200 ms", "≥" for lower bounds), picked as in `InvariantRow`; on a `lock_wait/v1` proof the lock wait and the total ("write lock wait 250–260 ms vs budget 200 ms; total 350 ms"). Every invariant kind × subject and attack id in a statement's `requires` that is absent from the proof is listed as "Not verified". Optional broken invariants are warnings. "All … held" appears only for a green proof covering every required check. |
| `StatusTimeline` | Change request lifecycle | Ordered list; current step has `aria-current="step"`. |
| `EmptyState` | No data | Title, one sentence, optional action. |
| `ErrorState` | Failed load | `role="alert"`, message, retry action. |
| `GuardedButton` | Any action the viewer may not be allowed to take | Takes an `ActionState`; disabled means `aria-disabled` (still focusable) plus the visible reason linked with `aria-describedby`. Reasons come from `web/src/lib/permissions.ts` (authz matrix, state machine) and `web/src/lib/decision.ts`; the server stays the authority. |
| New change request form | Title, forward (V) and optional undo (U) SQL by paste or file picker | The transactional flag is inferred from a `-- pgairlock:no-transaction` line and shown next to the file, never asked for. Submit creates and lints; findings are listed and "never decide the verdict". Rehearse shows progress with `role="status"`, then opens the proof page. Editing a draft reuses the form. |
| Project page | Change requests, connections, lock budgets | Connections show the DSN masked only; the DSN input is a password field that is cleared after saving. Connection and budget writes are DBA-only; developers see the controls disabled with the reason. Saving a budget says that the project's proofs are now stale. A new DSN revokes the live approvals bound to that environment: the edit dialog warns before saving and the page announces "N approvals revoked" (`role="status"`); renaming the environment revokes nothing. |
| `ConfirmDialog` | Deletes (draft, connection, budget) and the connection edit | `role="dialog"`, `aria-modal`, labelled by its title ("Delete CR-4?") and described by what happens; focus starts on Cancel, Escape cancels, Tab stays inside, focus returns to the opener. A refusal (for example `connection_in_use`) is shown inside with `role="alert"` and the dialog stays open. Deleting a budget says that proofs become stale. The edit dialog never shows the DSN: a new one is typed into a password field, empty keeps the current one. |
| Stale notice | A change whose proof no longer matches its inputs | `role="note"`, amber surface, tells the viewer to lint and rehearse again; the decision panel is disabled with the stale reason. |

Base primitives (Button, Card, Badge, Table, Input, Label, Textarea, Select) follow shadcn/ui and live in `web/src/components/ui/` as local source; there is no runtime registry.

## Logo
The mark is two airlock doors with a check in the chamber between them (`docs/assets/logo/`): a change gets in only after it passes the chamber. Doors use `primary`, the check uses `green` fg; `mark.svg` / `wordmark.svg` carry the light tokens, the `-dark` files the dark ones. The doors are `currentColor` (set on the root), so an inline copy can recolor them. The favicon and the org avatar (`mark-512.png`) put the dark-theme mark on a `background` (dark) tile so it reads on any browser chrome; their doors and check are snapped to the 16 px grid. The wordmark is "pgairlock" in Inter SemiBold (SIL OFL 1.1), converted to outlines, with "pg" in `primary` and "airlock" in `foreground` (both ≥ 4.5:1 in each theme). No gradients, no effects; do not redraw the mark in other colors.

## Accessibility
- Landmarks: one `header`, `main`, `nav`; each section has a heading (`h2`) and tables have a `caption`.
- Roles: status badges are text, not live regions; `ErrorState` is `role="alert"`; the decision result is announced with `role="status"`.
- Keyboard: every action is reachable with Tab in visual order; Enter/Space activate; Escape cancels the decision confirmation; no keyboard traps.
- Focus: visible 2 px ring in `ring` color with 2 px offset on every interactive element; focus moves to the confirmation region when it opens and back to the trigger when it closes.
- Contrast: text and icons ≥ 4.5:1 against their background in both themes; never convey status by color alone.
- Disabled buttons use `aria-disabled` plus a visible reason linked with `aria-describedby`, so the reason is read with the button.
- Motion: no animation needed to understand state; respect `prefers-reduced-motion`.
