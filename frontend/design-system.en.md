---
title: "Clearway Design System"
version: 1.7.0
status: authoritative
language: en (identifiers and code — en)
audience: [LLM coding agents, frontend engineers, designers]
stack_assumed: "framework-agnostic: CSS custom properties + plain CSS classes; API examples in TypeScript"
reference: "vercel.com — precision and neutral base, with measured color; density, sizes and corner radii reworked"
themes: [light, dark]
compliance: "WCAG 2.2 AA"
---

# Clearway Design System — v1.7

> **In one line.** A precise, mostly neutral interface in the spirit of Vercel with a few deliberate spots of color, spacious, large and softly rounded: there are few elements on screen, and each one is easy to see and press.

## Contents
0. How to use (AI — read first)
1. Principles
2. Visual language
3. Tokens
4. Motion
5. Interaction and UX
6. Components
7. Patterns and page templates
8. Themes
9. Accessibility
10. Copy and localization
11. Architecture
12. Ready-made code
13. NEVER / ALWAYS
14. Definition of Done
15. Appendices

---

## 0. How to use this document

### 0.1 Conventions
- **MUST / MUST NOT / SHOULD / MAY** — as defined in RFC 2119. Violating a `MUST` is a bug.
- Tokens, components and patterns have stable IDs: `--bg-surface`, `Button`, `PATTERN-list`, `MO-press`. Use them; do not reinvent values.
- **The only source of values is the CSS in §12.** The tables in §3 explain their purpose. In case of a discrepancy, §12 wins.
- If existing code contradicts the document, the document wins.

### 0.2 Priority in conflicts
1. Clarity and accessibility
2. Size and spaciousness (do not shrink elements to "make everything fit")
3. Performance
4. Visual consistency
5. Animation

### 0.3 UI generation order
1. Identify the screen's **one main action**.
2. Choose a pattern (§7). List the blocks and remove everything the task can be done without (§1.3).
3. Assemble from the components in §6. Create a new component only if the existing ones do not fit (§15.3).
4. Use only semantic tokens.
5. Implement the states (§6.0), and for data — loading, empty and error.
6. Go through §14.

### 0.4 Quick reference card

| Topic | Rule |
|---|---|
| Base unit | 4 px; spacing is mostly a multiple of 8 |
| Body text | **17 px** |
| Minimum text | **15 px**, never smaller |
| Control height | sm **44** · md **52** (default) · lg **60** |
| Minimum hit area | **44 × 44 px** |
| Icons | **20 / 24 / 32 px**, stroke 2; nothing below 20 |
| Badge | height **32 px** |
| Radii | buttons and chips — pill · fields **14** · cards **24** · overlays **32** |
| Main action | `Button primary` (black or white), **one per screen** |
| Accent | blue: focus, links, selection, progress. Not a decorative background |
| Decorative color | `violet`, `pink`, `teal`: marks categories and content, never actions or statuses. **≤ 2 hues per screen** (§3.1.1) |
| Fonts | `Geist` (everything), `Geist Mono` (code and IDs only) |
| Density | ≤ 3 blocks on the first screen, ≤ 3 actions per group |
| Focus | always visible: fields color their border, other controls get an outline (§3.7) |
| Durations | 70 / 120 / 200 / 320 ms |
| Themes | `data-theme="light\|dark"` on `<html>` |

---

## 1. Principles

### 1.1 Context and assumptions
The project domain is not specified, so the system is **universal**: web apps, dashboards, settings, forms, landing pages. Assumptions (changed only on explicit request):
- Responsive, mobile-first; the primary language is Russian, the second is English.
- Light and dark themes are equal.
- Data is asynchronous: loading and errors are normal states.

### 1.2 Principles in descending order of priority

| # | Principle | In practice |
|---|---|---|
| P1 | **One thing at a time** | A screen has one goal and one main button. |
| P2 | **Large and distinct** | Text, icons and pills are readable without squinting. |
| P3 | **Air instead of lines** | Group with spacing and surfaces, not a grid of borders. |
| P4 | **Soft shape** | Generous rounding, concentric radii. |
| P5 | **Neutral base, measured color** | Accent and status colors carry meaning; decorative hues help recognize content. Neutrals dominate. |
| P6 | **Clear without guessing** | Actions have labels, states have words. |

### 1.3 Reference analysis

| Vercel | Decision in Clearway |
|---|---|
| Black-and-white palette, high contrast | **Keep** as the base, **add** three decorative hues |
| Geist, tight large headings | **Keep** (supports Cyrillic) |
| Thin neutral borders | **Keep**, but fewer |
| Overloaded screens | **Change**: density budget below |
| Small 12–14 px text | **Change**: 17 px body, 15 px minimum |
| Small icons and badges | **Change**: icons ≥ 20, badges 32 |
| Small 6–12 px radii | **Change**: 14 / 24 / 32 and pill |
| Decorative grids, technical look | **Remove** |

### 1.4 Density budget (MUST)
- One `primary` button per screen or dialog.
- No more than **3** visible actions per group; the rest go into a "More" menu.
- No more than **3** content blocks on the first screen. A status dashboard is the exception: it MAY show the status hero, the notification list, the metric row and two rows of two cards. The storage page (`PATTERN-storage`) is the same kind of exception.
- Navigation: no more than **5** items on desktop and **4** on mobile.
- List row: a title, one line of description, at most **1** badge and **1** action.
- Table: no more than **5** columns; the rest goes on the detail page.
- Dashboard: no more than **4** metrics in the first row.
- Secondary information is revealed on demand (`Disclosure`, detail page).
- Color budget: ≤ **2** decorative hues per screen (charts: ≤ 3 series), ≤ **1** tinted card per screen, roughly ≤ 10% of the first screen in color.

---

## 2. Visual language
- **Background** is nearly white or nearly black. **Surfaces** (cards) differ by tone and a thin border.
- **Shadows** only on floating elements (menu, dialog, toast).
- **Headings** are large, `font-weight: 600`, with negative tracking. Body text has normal tracking, no ALL CAPS.
- **Buttons** are pills. **Fields** are rounded rectangles. **Cards** have a large radius.
- **Concentricity:** radius of a nested element = parent radius − inner padding (no less than 8 px).
- **Color** comes in small solid shapes: icon tiles, category avatars, chart series. Page, header, navigation, fields and buttons stay neutral.
- **No** gradients, glows, glass or background patterns in the interface. On a landing page, one large illustration per section is allowed.

---

## 3. Tokens

### 3.0 Architecture
Two levels: **semantic** (`--bg-surface`, changed by theme) and **scales** (`--space-4`, shared). Components MUST NOT contain raw colors, radii or durations. A component's own dimensions (for example, the width of Switch) are allowed inside its own styles.

### 3.1 Color

| Token | Purpose |
|---|---|
| `--bg-canvas` | page background |
| `--bg-surface` | cards, fields, menus |
| `--bg-subtle` | nested blocks, tracks, skeleton |
| `--bg-hover` | hover and pressed |
| `--text-primary` | headings and body text |
| `--text-secondary` | descriptions, captions |
| `--text-tertiary` | metadata, placeholder |
| `--border-subtle` | decorative card borders, dividers |
| `--border-control` | borders of fields, checkboxes, radios (≥ 3:1) |
| `--accent` / `--on-accent` | focus, links, selection, progress |
| `--action-bg` / `--action-fg` | main button |
| `--danger-bg` / `--danger-fg` | destructive action button |
| `--{success,warning,error,info}-fg` / `-bg` | statuses: text or icon / backdrop |
| `--{violet,pink,teal}-fg` / `-bg` / `-solid` | decorative: text and icons / tinted backdrop / chart series and graphics |

`--border-subtle` is not suitable as the only indicator of an interactive element.

**Contrast has been verified by calculation in both themes:** `--text-*`, `--accent` and `--error-fg` are ≥ 4.5:1 on all four backgrounds; status and button pairs are ≥ 4.5:1; `--border-control` on canvas and surface is ≥ 3:1. Every decorative `-fg` is ≥ 4.5:1 on all four backgrounds and on its own `-bg`; every `-solid` is ≥ 3:1 on the same backgrounds; all `--text-*` and `--accent` are ≥ 4.5:1 on every decorative `-bg`. A new color MUST pass the same thresholds.

#### 3.1.1 Color layers

| Layer | Colors | Answers | Where |
|---|---|---|---|
| Neutral | grays, black, white | structure | everything by default, including `primary` |
| Accent | blue | "can I interact, what is selected" | links, focus, selection, progress |
| Status | green, amber, red, blue | "what state is it in" | status badges, banners, field errors |
| Decorative | violet, pink, teal | "what kind of thing is this" | `IconTile`, `Avatar`, tinted `Card`, charts |

Rules:
- Decorative hues MUST NOT be used for buttons, links, fields, focus, selection or statuses.
- A hue is bound to a category (project type, section, person), not to a position in a list. The same thing has the same color on every screen and in both themes.
- Color is never the only difference: a tile has its own icon, an avatar has initials, a chart series has a text label.
- There are exactly three hues. With more categories, the rest stay neutral.
- If a screen looks fine without a colored element and nothing becomes harder to find, leave it neutral.

### 3.2 Typography

| Class | Size / line-height | Weight | Usage |
|---|---|---|---|
| `.t-display` | clamp 40–72 / 1.05 | 600 | landing hero |
| `.t-h1` | clamp 32–44 / 1.15 | 600 | page title |
| `.t-h2` | 28 / 1.25 | 600 | section |
| `.t-h3` | 22 / 1.3 | 600 | card, dialog |
| `.t-body` | **17** / 1.6 | 400 | body text |
| `.t-label` | **16** / 1.4 | 500 | buttons, labels, navigation |
| `.t-meta` | **15** / 1.5 | 400–500 | metadata, badges, hints |

- Weights: only 400, 500, 600.
- Numbers in tables and metrics: `font-variant-numeric: tabular-nums`.
- Paragraph width ≤ 68ch. Only short hero and empty-state content is centered.

### 3.3 Spacing
`--space-1…10` = 4, 8, 12, 16, 24, 32, 48, 64, 96, 128.

| Where | Value |
|---|---|
| icon ↔ label | 8 |
| label ↔ field | 8 |
| between fields | 24 |
| inside a card | 24 mobile, 32 desktop |
| between cards | 16 mobile, 24 desktop |
| between sections | 48 mobile, 96 desktop |

### 3.4 Sizes

| Element | px |
|---|---|
| controls sm / md / lg | 44 / 52 / 60 |
| badge | 32 |
| checkbox, radio | 24 (hit area is the whole row ≥ 44) |
| switch | 52 × 32 |
| list / table row | ≥ 72 / ≥ 60 |
| header | 72 |
| bottom nav | 72 + safe-area |
| icons sm / md / lg | 20 / 24 / 32 |
| status indicator with label | 12 |

### 3.5 Radii

| Token | px | Where |
|---|---|---|
| `--radius-sm` | 10 | checkbox (8), small nested blocks |
| `--radius-md` | 14 | fields, menu items |
| `--radius-lg` | 18 | nested panels, toast |
| `--radius-xl` | 24 | cards, menus |
| `--radius-2xl` | 32 | dialogs, bottom sheet |
| `--radius-full` | 999 | buttons, chips, badges, switch, segmented |

### 3.6 Elevation and layers
- `--shadow-float`: menu, toast. `--shadow-modal`: dialogs.
- Z-index: `--z-header` 10, `--z-overlay` 100, `--z-toast` 200.

### 3.7 Borders and focus
Border 1 px. Focus is always visible, and its shape follows the element:

| Element | Focus |
|---|---|
| field (`.input`) | the border itself takes the color, with no gap: 1 px `--accent` border + 1 px `box-shadow`, `outline: 2px solid transparent` (keeps focus visible in forced-colors mode) |
| invalid field | 1 px `--error-fg` border + 1 px shadow; 2 px shadow when focused |
| button inside a field | `outline: 3px solid var(--accent); outline-offset: -6px` |
| everything else | `outline: 3px solid var(--accent); outline-offset: 2px` |

### 3.8 Icons
- Set: **Lucide**, `stroke-width: 2`, one for the whole project.
- Sizes only 20, 24, 32. Color is `currentColor`.
- An icon without a label is allowed only for universally known actions: close, back, menu, search, "more". `aria-label` is required.
- No decorative icons next to every item and heading. An `IconTile` is allowed where the icon and hue identify a category (§6.25).

### 3.9 Grid

| Breakpoint | Width | Columns | Page margins |
|---|---|---|---|
| base | < 640 | 1 | 20 |
| md | ≥ 640 | 2 | 32 |
| lg | ≥ 1024 | up to 3 (metrics — 4) | 48 |

Containers: `--w-narrow` 640 (forms), `--w-content` 960 (default), `--w-wide` 1200 (tables, dashboards, landing).

---

## 4. Motion

### 4.1 Rules
- Motion explains where an element came from. No decorative looping animations.

### 4.2 Tokens
`--dur-focus` 70 · `--dur-fast` 120 · `--dur-base` 200 · `--dur-slow` 320. `--ease-out` — enter, `--ease-in` — exit.

### 4.3 Patterns

| ID | What happens |
|---|---|
| `MO-press` | `scale(.97)`, fast |
| `MO-field-focus` | field focus and blur: `border-color` + `box-shadow`, `--dur-focus`, `ease-out` |
| `MO-pop` | menu, dialog: opacity + `scale(.96→1)`, base |
| `MO-sheet` | `translateY(100%→0)`, slow |
| `MO-toast` | `translateY(12px→0)` + opacity, base |
| `MO-shimmer` | skeleton highlight via `translateX` |

### 4.4 Reduced motion
With `prefers-reduced-motion: reduce`, disable movement, scaling and shimmer; switch instantly or use a short fade.

---

## 5. Interaction and UX

### 5.1 Basic rules
- Press feedback < 100 ms.
- Hover only enhances; everything is available without hover.
- Undo is better than confirmation: after a reversible action, show a toast with "Undo". Use a dialog only for irreversible actions.
- Do not lose entered data on errors or back navigation.
- On mobile, the main button is at the bottom, full width.

### 5.2 Forms
- One column. The label is always above the field; a placeholder does not replace a label.
- No more than 5 fields per group; split long forms into steps.
- Validate on blur; after an error, validate as the user types.
- Do not disable the submit button because of invalid input: on press, show the errors and move focus to the first one.

### 5.3 Loading
| Wait | What to show |
|---|---|
| < 200 ms | nothing |
| page or list loading | `Skeleton` shaped like the upcoming content |
| action triggered by a button | spinner inside the button, width unchanged |
| > 5 s | progress or an explanation, and the option to cancel |

---

## 6. Components

### 6.0 State matrix (MUST for interactive components)

| State | Rule |
|---|---|
| default | base tokens |
| hover | `--bg-hover`, or `opacity: .88` for filled ones; only `(hover: hover)` |
| focus-visible | focus §3.7 |
| pressed | `MO-press` |
| disabled | `opacity: .45`, `cursor: not-allowed`; the reason is written nearby |
| loading | `aria-busy="true"`, repeated presses are ignored |
| selected | fill **and** a checkmark or indicator, not color alone |
| error | color + icon + text, `aria-invalid="true"` |

Components do not set their own outer margins: the parent controls spacing through `gap`.

### 6.1 Button — `.btn`
**Purpose:** an action. For navigation, use `<a class="btn">`.

| Variant | Class | When |
|---|---|---|
| primary | `.btn.btn-primary` | main action, one per screen |
| secondary | `.btn.btn-secondary` | alternative |
| ghost | `.btn.btn-ghost` | cancel, tertiary |
| danger | `.btn.btn-danger` | delete confirmation |

Sizes: `.btn-sm` 44, default 52, `.btn-lg` 60. `.btn-block` — full width.

```ts
interface ButtonProps {
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'; // default 'secondary'
  size?: 'sm' | 'md' | 'lg';                              // default 'md'
  block?: boolean; loading?: boolean; disabled?: boolean;
  type?: 'button' | 'submit';                             // default 'button'
  href?: string;
}
```
The label is a verb, 1–3 words: "Create project", not "OK".

### 6.2 IconButton — `.btn.btn-icon`
A square 44 or 52 px area, round shape, 24 icon. `aria-label` is required. Combines with `.btn-ghost` or `.btn-secondary`.

### 6.3 Link
`--accent`, always underlined within text.

### 6.4 TextField — `.field`
**Anatomy:** label → input → hint or error. Height 52, text 17 px, radius 14. Focus: §3.7.

A value the user only reads and takes elsewhere is not a field: use [CopyField](#627-copyfield--copy).

The label is only as wide as its text, so a click beside it does not focus the field. Pressing the label of a focused field MUST NOT blur it (cancel `mousedown` on the label).
```html
<div class="field">
  <label for="email">Email</label>
  <input class="input" id="email" type="email" autocomplete="email" aria-describedby="email-msg">
  <p class="field-msg" id="email-msg">We will send you a sign-in link</p>
</div>
```
Error: `aria-invalid="true"`; in `.field-msg.is-error`, a 20 `circle-alert` icon and text saying what to fix. `textarea.input` — at least 128 px.

### 6.5 Select and Combobox
- ≤ 4 options — `SegmentedControl` or radio cards.
- 5–12 — native `<select class="input">`.
- \> 12 — Combobox with search following the WAI-ARIA pattern; on mobile, in a `Sheet`. Items ≥ 48 px.

### 6.6 Checkbox, Radio — `.choice`
A native 24 px input inside `<label class="choice">`; the whole row is clickable.

### 6.7 Switch — `.switch`
`<input type="checkbox" role="switch">`. Only for settings applied instantly. The label describes the "on" state.

### 6.8 SegmentedControl — `.segmented`
2–4 short options built on radio inputs. It MAY switch the sections of a page: below 440 px it then takes the free width. Below 440 px the labels shrink to `--text-meta` with 8 px inline padding. If the labels still do not fit at 320 px, replace with `select`; a section switch scrolls inside its own box instead.

### 6.9 Chip — `.chip`
A filter: `<button aria-pressed>`, height 44; selected — checkmark + inverted fill. No more than 5 in a row.

### 6.10 Badge — `.badge`
A status, not a button. Height **32**, text 15/500, an optional 20 status icon before the word. Variants `.is-success|warning|error|info`. Always contains a word: "Error", not just a red dot. Badges do not take decorative hues, so a colored badge always means a state.

A badge without a variant is neutral and has no icon; it names a state that needs no severity (a disabled key).

### 6.11 Card — `.card`
Radius 24, padding 24/32, `--border-subtle` border, no shadow. A clickable card is `<a class="card card-link">` with no nested buttons. A card inside a card is forbidden; only a `.panel` is allowed inside.

`.card.is-tinted.hue-*` is a highlighted card: tinted background, no border. At most one per screen, for the block that should be noticed first (a landing benefit, onboarding, a featured item). Not for forms, errors or warnings.

**Status hero** — the card of a status dashboard that states the most important condition. It is tinted by severity (`--error-bg`, `--warning-bg`, `--info-bg` or `--success-bg`), at most one per screen. Anatomy: a 64 px `IconTile` on `--bg-surface` with the severity icon in the severity `-fg` · h2 title and one short text (≤ 60ch) · one `primary` button when there is something to do.

### 6.12 ListRow — `.row`
Height ≥ 76: [24 icon, 44 `IconTile` or 44 avatar] · title 17/500 + description 15 · on the right a badge **or** a value **or** an action. Rows are combined into a `.list` inside a card, with a divider above every row but the first. Below 640 a row wraps.

A row MAY hold a meter below its description.

A row MAY be a full-width `<button>` with a trailing 20 `chevron-right`; its title underlines on hover. Below 640 its badge moves under the title.

### 6.13 Tabs
2–5 sections, height 52, 3 px indicator. `role="tablist"`, arrow keys switch tabs. No counters on every tab. With 2–4 sections, a `SegmentedControl` MAY switch them instead (§6.8).

### 6.14 Disclosure
Native `<details>/<summary>`, summary ≥ 52 px with a 24 chevron. The title MAY be a card heading; such a disclosure has no divider.

### 6.15 Dialog and Sheet — `.dialog`
`<dialog>` + `showModal()`. Desktop — centered, width ≤ 520; < 640 — pinned to the bottom. Radius 32. A title, 1–2 sentences, ≤ 2 buttons (the entity dialog below has its own content and actions), a 44 close button. `Esc` closes, focus returns. A modal on top of a modal is forbidden.

**Entity dialog** — `.dialog.is-tall`: the card of one object.
- Constant height: `min(40rem, 92dvh)`; below 640 `92dvh`. Opening a `Disclosure` does not change it.
- The header and the action row never move; only the body scrolls, with `scrollbar-gutter: stable`.
- The name of the object is edited in a field of this dialog; there is no separate rename dialog.
- The fixed bottom area holds the action row.
- Operations on the object that keep the dialog open (a check, a token replacement) are in the "Technical details" `Disclosure`, together with its CopyFields: full-width `secondary` buttons with an icon, never `primary`.
- The action row holds up to 3 actions on one line: destructive ghost (`--error-fg`) at the start; "Cancel" ghost (when the dialog has one) and `primary` "Save" at the end. The line never wraps; a button label MAY wrap on a narrow phone.

**Scrollbars** are the thin ones of `base.css` everywhere; a component does not restyle them. Touch devices keep their own.

### 6.16 Menu
Items 48 px, 20 icon optional, ≤ 7 items. The destructive action goes last, `--error-fg`. WAI-ARIA Menu Button pattern.

### 6.17 Toast and Banner
- **Toast** `.toast`: a brief result, 5 s, pauses on hover and focus, no more than 1 at a time. Centered above the bottom edge (`--space-9`); the error toast is tinted `--error-bg`. `role="status"`. With an "Undo" action — 8 s; the action is also available another way.
- **Banner** `.banner`: a persistent message in the page flow; icon + text + ≤ 1 action. Tones: error, success, warning. The action stands on the right; below 640 it takes its own full-width line.
- Do not show errors that require action in a toast.

### 6.18 Tooltip
Supplementary explanation only, 15 px text. Important information in a tooltip is forbidden.

### 6.19 Skeleton, Spinner, Progress
`.skeleton` matches the height of the real content. `.spinner` 24 px — only inside buttons and small areas. `<progress>` 12 px high with a label.

**Meter** `.meter`: a compact `<progress>` for an amount against its limit inside a row or a card. 6 px high, neutral fill; a meter of a limit takes the `--warning-fg` fill when the value reaches the limit. It has an `aria-label`, and the value is written in words next to it.

### 6.20 EmptyState and ErrorState — `.state`
32 icon → h3 title → one sentence → one button, centered in a card. Empty says what to do; Error says what happened and offers "Retry"; loading shows skeletons in place of the button.

### 6.21 App chrome
- **Header** 72 px: logo, ≤ 5 links, one action, profile menu.
- **Sidebar** (apps only, ≥ 640): 264 px expanded, 84 px collapsed (icons only, each item keeps its name as `title`); 48 px items with a 24 icon, ≤ 7, no nested levels. It is collapsed by default from 640 to 1023. The foot holds the theme control, the language control (§6.26a) and "Sign out".
- **BottomNav** (< 640): the first 4 items of the Sidebar, 24 icon + 15 label.
- Use only one: Sidebar **or** links in the Header.

### 6.22 Table — `.table`
≤ 5 columns, rows ≥ 60, text 16, headers 15/500 without ALL CAPS. Numbers are right-aligned. Below 640 it turns into a `.list`.

### 6.23 Metric
15 label → h1 value with `tabular-nums` → a note in words ("+12% this week"). Bar charts: bars ≤ 44 px wide, `--radius-sm` corners at the top and 4 px at the base. Charts: ≤ 3 series, labels ≥ 15 px. A single series uses `--chart-1`; further series use `--chart-2` and `--chart-3`, each with a text label or a distinct line style. Metric values stay neutral.

### 6.24 Avatar and Divider
Avatar 44 or 64 px, round; without a photo, initials on a decorative tint (`.avatar.hue-*`), neutral if no hue is assigned. Divider 1 px `--border-subtle`, only inside lists and menus.

### 6.25 IconTile — `.tile`
**Purpose:** recognize a category at a glance. Not a button.
**Anatomy:** a 44 px (or 64 px, `.tile-lg`) square, radius 14 (18), a 24 (32) icon in the hue's `-fg` on its `-bg`.
```html
<span class="tile hue-violet" aria-hidden="true"><svg class="icon icon-md">…</svg></span>
```
The category MUST also be readable as text nearby. Without `.hue-*` the tile is neutral. Bots use `.hue-violet`, chats use `.hue-teal`, access keys use `.hue-pink`.

```ts
type Hue = 'violet' | 'pink' | 'teal';
// One map per project; categories not listed stay neutral.
const categoryHue: Partial<Record<Category, Hue>> = { shop: 'violet', blog: 'pink', api: 'teal' };
```

### 6.26 ThemeControl
**Purpose:** switch the theme fast, or choose "Light", "Dark" or "Device". It stands in the Sidebar foot.
**Anatomy:** one row of two buttons — the main one (`sun-moon` + "Change theme") and a 44 px arrow (`chevron-down`, `chevron-up` when open) — and a list of three options under the row.

- The main button switches light ↔ dark relative to the theme on screen. It never opens the list.
- The arrow toggles the list and never changes the theme: `aria-expanded`, `aria-controls`, its own `aria-label`.
- The list opens under the row in the normal flow, so the bottom-anchored foot grows upwards. No floating popup.
- Options: "Light" (`sun`), "Dark" (`moon`), "Device" (`monitor`). The selected one has `aria-pressed="true"`, a filled background and a `check` icon.
- The list closes on a choice, `Esc` (focus returns to the arrow), a click outside or a second press of the arrow.
- In the collapsed Sidebar the main button shows only its icon, the arrow stands below it at full width, and the options are icons with `aria-label` and `title`; the selected one has a fill and a border.
- The height animation takes `--dur-base` and is off with reduced motion.

### 6.26a LanguageControl
**Purpose:** choose "Русский", "English" or "Device". It stands in the Sidebar foot under the theme control.
**Anatomy:** one button (`languages` + "Language" + chevron) and a list of three options under it.

- Without a saved choice the language is "Device": the first of Russian or English in the browser's list, English when neither is there.
- A language is named in itself; its icon is its two-letter code. "Device" uses `monitor`.
- The list opens, closes and marks the selected option as in §6.26.
- In the collapsed Sidebar the button and the options show only their icons, with `aria-label` and `title`.

### 6.27 CopyField — `.copy`
**Purpose:** a value the user takes elsewhere: an ID, a username, a key, a secret.
**Anatomy:** a plate on `--bg-subtle`, radius 18 · a column with the caption (`.t-meta`) and the value (`--font-mono`, `--text-meta`, wraps anywhere) · ghost 44 px icon buttons at the end, each with an accessible name and `title`. The last one is Copy (`copy`); the result is a toast.

**Secret variant:** the value starts masked with `•`, one for each character, every time the field appears. An eye button (`eye` / `eye-off`, `aria-pressed`) before Copy reveals and hides it. Copy works in both states. While masked, the dots are hidden from screen readers and a hidden text says that the value is hidden.

- MUST: such a value is shown in a CopyField. MUST NOT: a read-only or disabled input, plain "ID: 123" text or a `code` element in a detail view or dialog.
- Inside a clickable row, a list row or a checkbox label the value stays plain text (buttons are never nested); the CopyField is in the detail view of that entity.
- An input is only for a value the user types.

---

## 7. Patterns and page templates

### 7.1 Page anatomy
```
Header
main (.container)
  h1 + one sentence + primary action
  section 1
  (48/96 spacing)
  section 2
```

### 7.2 Templates

| ID | Container | Composition |
|---|---|---|
| `PATTERN-landing` | wide | hero (display, ≤ 2 lg buttons) → up to 3 benefit cards with `IconTile` (one MAY be tinted) → one demo → CTA |
| `PATTERN-auth` | narrow | one card: h1, ≤ 2 fields, primary block, one link |
| `PATTERN-list` | content | h1 + "Create" → search + ≤ 5 chips → `.list` (tiles by category) → "Show more" |
| `PATTERN-detail` | content | back → h1 + badge → primary → 1–3 cards → `Disclosure` for technical data |
| `PATTERN-dashboard` | wide | h1 → ≤ 4 `Metric` → one main chart or list → "All events". A status dashboard: h1 → status hero → notification list → ≤ 4 `Metric` → two rows of two cards |
| `PATTERN-sections` | wide | h1 + one sentence → `Banner` (only on a problem) → section switch (`SegmentedControl`) + add button → cards of rows → dialogs |
| `PATTERN-storage` | wide | h1 + one sentence + data time → data path card (four stages, each a tile, label, size and a 12 px `--accent` track relative to the largest stage) → two rows of two cards → a collapsed card of technical figures |
| `PATTERN-settings` | narrow | a card per topic; `Switch` saves immediately, forms save with a button in the card |
| `PATTERN-route` | wide | h1 + one sentence → one section per route (h2, one sentence, a badge only on problems) → two cards joined by an arrow → a card of unused entities |
| `PATTERN-wizard` | narrow | "Step 2 of 3" + progress → ≤ 5 fields → "Back" / "Next" |
| `PATTERN-error-page` | narrow | `.state` + "Go to home page" |

---

## 8. Themes
- `<html data-theme="light|dark">`. The user's choice ("Light", "Dark", "System") is stored in `localStorage.theme`.
- To avoid a flash, the script from §12.3 goes in `<head>` before the styles.
- Components do not check the theme; they only use tokens.
- In the dark theme, the main button is white with black text; surfaces are lighter than the background.
- The choice is made with `ThemeControl` (§6.26).

---

## 9. Accessibility
- Text ≥ 4.5:1; control borders, icons and focus ≥ 3:1.
- Everything is keyboard operable; focus order matches visual order.
- Semantic HTML: `button`, `a`, `label`, `dialog`; one `h1`; heading levels are not skipped.
- A "Skip to content" link is first in the DOM.
- 200% zoom and 320 px width without horizontal page scrolling. Font sizes in `rem`.
- Asynchronous results are announced via `aria-live="polite"`.
- On route change, focus moves to the `h1`.

---

## 10. Copy and localization
- Short, calm, addressing the user formally («вы» in Russian). No jargon, exclamation marks or ALL CAPS.
- A button names the result: "Delete project".
- Error: what happened + what to do. "Couldn't save. Check your connection and try again."
- Strings are kept in dictionaries; plurals are handled via `Intl.PluralRules` (one/few/many).
- Dates and numbers via `Intl`.
- The layout withstands 40% text expansion: no fixed-width buttons; labels are not truncated with an ellipsis.
- Use logical properties (`margin-inline`, `inset-block-end`).

---

## 11. Architecture
The frontend follows [Feature-Sliced Design](https://feature-sliced.design). A layer imports only from the layers below it.
```
src/
  app/            entry point, router, global providers
    styles/       tokens.css  base.css   (global styles only)
  pages/<slice>/  one screen: ui/ model/ api/, public API in index.ts
  widgets/        large blocks reused by several pages
  features/       user actions reused by several pages
  entities/       business entities reused by several pages
  shared/         no business logic
    ui/<name>/    Button, TextField, Dialog …, public API in index.ts
    icons/        Lucide re-exports
    api/  auth/  i18n/
```
- Code used by one page stays in that page. It moves to `widgets`, `features` or `entities` when a second page needs it; these layers are not created empty.
- A slice or a `shared` segment is imported only through its `index.ts`.
- Import order: tokens → base, before any component.
- Fonts are self-hosted: `npm i @fontsource-variable/geist @fontsource-variable/geist-mono`; import both packages in the entry point.
- Component props repeat the variant names from §6.
- Styles follow §11.1.
- With Tailwind: map tokens via `@theme inline`; do not use `text-xs`, `text-sm` or arbitrary values.

### 11.1 Where styles live
| What | Where |
|---|---|
| tokens | `app/styles/tokens.css` |
| reset, typography, default focus, reduced motion, utilities that belong to no component (`.icon`, `.container`, `.stack`) | `app/styles/base.css` |
| everything that concerns one component, including its states, media queries and keyframes | `<style scoped>` of that component |

- MUST NOT: put a component's or a page's styles into a global CSS file.
- A style needed by two components means a shared component in `shared/ui`, not a global class. For example, a link that looks like a button is `Button` with `href`.
- A parent may place a child component (position, grid cell, focus offset) from its own styles.

---

## 12. Ready-made code

### 12.1 `tokens.css`
```css
:root {
  color-scheme: light;
  --bg-canvas:#FAFAFA; --bg-surface:#FFFFFF; --bg-subtle:#F2F2F2; --bg-hover:#EBEBEB;
  --text-primary:#0A0A0A; --text-secondary:#454545; --text-tertiary:#636363;
  --border-subtle:#E4E4E4; --border-control:#858585;
  --accent:#005BD3; --on-accent:#FFFFFF;
  --action-bg:#0A0A0A; --action-fg:#FFFFFF;
  --danger-bg:#B4141E; --danger-fg:#FFFFFF;
  --success-fg:#0F6B32; --success-bg:#E7F6EC;
  --warning-fg:#8A4B00; --warning-bg:#FFF1DB;
  --error-fg:#B4141E;   --error-bg:#FDECEC;
  --info-fg:#0054C2;    --info-bg:#E8F1FF;
  --violet-fg:#6B2FD6; --violet-bg:#F1EAFE; --violet-solid:#8B52F0;
  --pink-fg:#B01A66;   --pink-bg:#FDEAF3;   --pink-solid:#DB2F83;
  --teal-fg:#00695F;   --teal-bg:#E0F5F2;   --teal-solid:#0B8A7D;
  --chart-1:var(--accent); --chart-2:var(--pink-solid); --chart-3:var(--teal-solid);
  --scrim:rgb(0 0 0 / .45);
  --shadow-float:0 8px 24px rgb(0 0 0 / .12);
  --shadow-modal:0 24px 64px rgb(0 0 0 / .22);

  --font-sans:"Geist Variable",system-ui,sans-serif;
  --font-mono:"Geist Mono Variable",ui-monospace,monospace;
  --text-display:clamp(2.5rem,1.5rem + 4vw,4.5rem);
  --text-h1:clamp(2rem,1.6rem + 1.5vw,2.75rem);
  --text-h2:1.75rem; --text-h3:1.375rem;
  --text-body:1.0625rem; --text-label:1rem; --text-meta:.9375rem;

  --space-1:.25rem; --space-2:.5rem; --space-3:.75rem; --space-4:1rem; --space-5:1.5rem;
  --space-6:2rem; --space-7:3rem; --space-8:4rem; --space-9:6rem; --space-10:8rem;

  --control-sm:2.75rem; --control-md:3.25rem; --control-lg:3.75rem;
  --icon-sm:1.25rem; --icon-md:1.5rem; --icon-lg:2rem;

  --radius-sm:10px; --radius-md:14px; --radius-lg:18px;
  --radius-xl:24px; --radius-2xl:32px; --radius-full:999px;

  --w-narrow:640px; --w-content:960px; --w-wide:1200px; --gutter:20px;
  --z-header:10; --z-overlay:100; --z-toast:200;

  --dur-focus:70ms; --dur-fast:120ms; --dur-base:200ms; --dur-slow:320ms;
  --ease-out:cubic-bezier(.16,1,.3,1); --ease-in:cubic-bezier(.7,0,.84,0);
}
:root[data-theme="dark"] {
  color-scheme: dark;
  --bg-canvas:#0A0A0A; --bg-surface:#141414; --bg-subtle:#1F1F1F; --bg-hover:#292929;
  --text-primary:#F5F5F5; --text-secondary:#C4C4C4; --text-tertiary:#A3A3A3;
  --border-subtle:#2E2E2E; --border-control:#737373;
  --accent:#5AA2FF; --on-accent:#06121F;
  --action-bg:#F5F5F5; --action-fg:#0A0A0A;
  --danger-bg:#FF8A8F; --danger-fg:#210405;
  --success-fg:#5FD68A; --success-bg:#0F2A19;
  --warning-fg:#FFC266; --warning-bg:#2E2008;
  --error-fg:#FF8A8F;   --error-bg:#33100F;
  --info-fg:#7DB5FF;    --info-bg:#0C203B;
  --violet-fg:#B99BFF; --violet-bg:#21163A; --violet-solid:#9A72F5;
  --pink-fg:#FF8CC3;   --pink-bg:#351224;   --pink-solid:#EC5A9E;
  --teal-fg:#4FD8C6;   --teal-bg:#082A27;   --teal-solid:#22B5A4;
  --scrim:rgb(0 0 0 / .7);
}
@media (min-width:640px)  { :root { --gutter:32px; } }
@media (min-width:1024px) { :root { --gutter:48px; } }
```

### 12.2 `base.css`
```css
*,*::before,*::after { box-sizing:border-box; }
body { margin:0; background:var(--bg-canvas); color:var(--text-primary);
  font:400 var(--text-body)/1.6 var(--font-sans); -webkit-font-smoothing:antialiased; }
h1,h2,h3,p { margin:0; text-wrap:pretty; }
h1,h2,h3 { font-weight:600; letter-spacing:-.025em; }
h1,.t-h1 { font-size:var(--text-h1); line-height:1.15; }
h2,.t-h2 { font-size:var(--text-h2); line-height:1.25; }
h3,.t-h3 { font-size:var(--text-h3); line-height:1.3; }
.t-display { font-size:var(--text-display); line-height:1.05; font-weight:600; letter-spacing:-.04em; }
.t-body { font-size:var(--text-body); }
.t-label { font-size:var(--text-label); font-weight:500; line-height:1.4; }
.t-meta { font-size:var(--text-meta); line-height:1.5; color:var(--text-tertiary); }
a { color:var(--accent); text-underline-offset:.2em; }
button,input,select,textarea { font:inherit; color:inherit; }
:focus-visible { outline:3px solid var(--accent); outline-offset:2px; }
.icon { inline-size:var(--icon-sm); block-size:var(--icon-sm); flex:none; }
.icon-md { inline-size:var(--icon-md); block-size:var(--icon-md); }
.icon-lg { inline-size:var(--icon-lg); block-size:var(--icon-lg); }
.container { inline-size:100%; max-inline-size:calc(var(--w-content) + 2 * var(--gutter));
  margin-inline:auto; padding-inline:var(--gutter); }
.container.is-narrow { max-inline-size:calc(var(--w-narrow) + 2 * var(--gutter)); }
.container.is-wide { max-inline-size:calc(var(--w-wide) + 2 * var(--gutter)); }
.stack { display:flex; flex-direction:column; gap:var(--space-5); }
:root { --scrollbar-size:.5rem; --scrollbar-thumb:color-mix(in srgb, var(--text-tertiary) 35%, transparent); }
/* Standard properties only where the pseudo-elements are unknown: they would override them. */
@supports not selector(::-webkit-scrollbar) {
  * { scrollbar-width:thin; scrollbar-color:var(--scrollbar-thumb) transparent; }
}
/* Touch devices keep their own overlay scrollbars. */
@media (hover:hover) and (pointer:fine) {
  ::-webkit-scrollbar { inline-size:var(--scrollbar-size); block-size:var(--scrollbar-size); }
  ::-webkit-scrollbar-track,::-webkit-scrollbar-corner { background:transparent; }
  ::-webkit-scrollbar-thumb { border:2px solid transparent; border-radius:var(--radius-full);
    background:var(--scrollbar-thumb) padding-box; }
  ::-webkit-scrollbar-thumb:hover { background-color:var(--text-tertiary); }
}
@media (prefers-reduced-motion:reduce) {
  *,*::before,*::after { animation:none !important; transition-duration:.01ms !important; }
}
```

### 12.3 Flash-free theme (`<head>`)
```html
<script>
  let t; try { t = localStorage.getItem('theme'); } catch {}
  if (t !== 'light' && t !== 'dark')
    t = matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  document.documentElement.dataset.theme = t;
</script>
```
In "System" mode, the app also listens for `change` on the same media query.

### 12.4 Component styles
Reference CSS. Each block goes into the `<style scoped>` of its component, when that component is created (§11.1). Do not collect them in one file. Status classes (`.is-*`) and hue classes are declared by each component that uses them.
```css
.btn { display:inline-flex; align-items:center; justify-content:center; gap:var(--space-2);
  min-block-size:var(--control-md); padding:var(--space-2) var(--space-5);
  border:1px solid transparent; border-radius:var(--radius-full); background:transparent;
  font-size:var(--text-label); font-weight:500; line-height:1.3; text-decoration:none;
  color:var(--text-primary); cursor:pointer;
  transition:transform var(--dur-fast), opacity var(--dur-fast), background-color var(--dur-fast); }
.btn:active { transform:scale(.97); }
.btn-sm { min-block-size:var(--control-sm); padding-inline:var(--space-4); }
.btn-lg { min-block-size:var(--control-lg); padding-inline:var(--space-6); font-size:var(--text-body); }
.btn-block { inline-size:100%; }
.btn-icon { inline-size:var(--control-md); padding:0; }
.btn-icon.btn-sm { inline-size:var(--control-sm); }
.btn-primary { background:var(--action-bg); color:var(--action-fg); }
.btn-secondary { background:var(--bg-surface); border-color:var(--border-control); }
.btn-danger { background:var(--danger-bg); color:var(--danger-fg); }
.btn:disabled,.btn[aria-disabled="true"] { opacity:.45; cursor:not-allowed; transform:none; }
@media (hover:hover) {
  .btn-primary:not(:disabled):hover,.btn-danger:not(:disabled):hover { opacity:.88; }
  .btn-secondary:not(:disabled):hover,.btn-ghost:not(:disabled):hover { background:var(--bg-hover); }
}

.field { display:flex; flex-direction:column; gap:var(--space-2); }
.field label { align-self:flex-start; font-size:var(--text-label); font-weight:500; }
.input { inline-size:100%; min-block-size:var(--control-md); padding:var(--space-3) var(--space-4);
  background:var(--bg-surface); border:1px solid var(--border-control); border-radius:var(--radius-md);
  font-size:var(--text-body); box-shadow:0 0 0 0 transparent;
  transition:border-color var(--dur-focus) ease-out,box-shadow var(--dur-focus) ease-out; }
textarea.input { min-block-size:8rem; resize:vertical; }
.input::placeholder { color:var(--text-tertiary); }
.input:focus,.input:focus-visible { outline:2px solid transparent; outline-offset:0;
  border-color:var(--accent); box-shadow:0 0 0 1px var(--accent); }
.input[aria-invalid="true"] { border:1px solid var(--error-fg); box-shadow:0 0 0 1px var(--error-fg); }
.input[aria-invalid="true"]:focus { border-color:var(--error-fg); box-shadow:0 0 0 2px var(--error-fg); }
.field-msg { display:flex; gap:var(--space-2); align-items:center;
  font-size:var(--text-meta); color:var(--text-secondary); }
.field-msg.is-error { color:var(--error-fg); }

.choice { display:flex; align-items:center; gap:var(--space-3);
  min-block-size:var(--control-sm); cursor:pointer; }
.choice input { inline-size:24px; block-size:24px; margin:0; flex:none; accent-color:var(--accent); }

.switch { appearance:none; position:relative; inline-size:52px; block-size:32px; margin:0; flex:none;
  border-radius:var(--radius-full); background:var(--border-control); cursor:pointer; }
.switch::after { content:""; position:absolute; inset-block-start:4px; inset-inline-start:4px;
  inline-size:24px; block-size:24px; border-radius:50%; background:var(--bg-surface);
  transition:transform var(--dur-base) var(--ease-out); }
.switch:checked { background:var(--accent); }
.switch:checked::after { transform:translateX(20px); }
[dir="rtl"] .switch:checked::after { transform:translateX(-20px); }

.segmented { display:flex; gap:var(--space-1); padding:var(--space-1); margin:0; border:0;
  background:var(--bg-subtle); border-radius:var(--radius-full); }
.segmented label { flex:1; position:relative; cursor:pointer; }
.segmented input { position:absolute; opacity:0; }
.segmented span { display:grid; place-items:center; min-block-size:var(--control-sm);
  padding-inline:var(--space-4); border:2px solid transparent; border-radius:var(--radius-full);
  font-size:var(--text-label); font-weight:500; }
.segmented input:checked + span { background:var(--bg-surface); border-color:var(--text-primary); }
.segmented input:focus-visible + span { outline:3px solid var(--accent); outline-offset:2px; }
@media (max-width:439px) {
  .segmented { max-inline-size:100%; overflow-x:auto; }
  .segmented span { padding-inline:var(--space-2); font-size:var(--text-meta); white-space:nowrap; }
}

.chip { display:inline-flex; align-items:center; gap:var(--space-2); min-block-size:var(--control-sm);
  padding-inline:var(--space-4); border:1px solid var(--border-control);
  border-radius:var(--radius-full); background:var(--bg-surface);
  font-size:var(--text-label); cursor:pointer; }
.chip[aria-pressed="true"] { background:var(--action-bg); color:var(--action-fg);
  border-color:var(--action-bg); }

.badge { display:inline-flex; align-items:center; gap:.375rem; min-block-size:2rem;
  padding-inline:var(--space-3); border-radius:var(--radius-full); background:var(--bg-subtle);
  font-size:var(--text-meta); font-weight:500; white-space:nowrap; }
.is-success { background:var(--success-bg); color:var(--success-fg); }
.is-warning { background:var(--warning-bg); color:var(--warning-fg); }
.is-error:not(.field-msg) { background:var(--error-bg); color:var(--error-fg); }
.is-info { background:var(--info-bg); color:var(--info-fg); }

.card { padding:var(--space-5); background:var(--bg-surface);
  border:1px solid var(--border-subtle); border-radius:var(--radius-xl); }
.panel { padding:var(--space-4); background:var(--bg-subtle); border-radius:var(--radius-lg); }
.card-link { color:inherit; text-decoration:none; }

.hue-violet { --hue-fg:var(--violet-fg); --hue-bg:var(--violet-bg); }
.hue-pink { --hue-fg:var(--pink-fg); --hue-bg:var(--pink-bg); }
.hue-teal { --hue-fg:var(--teal-fg); --hue-bg:var(--teal-bg); }
.tile,.avatar { display:inline-grid; place-items:center; flex:none;
  inline-size:var(--control-sm); block-size:var(--control-sm);
  background:var(--hue-bg,var(--bg-subtle)); color:var(--hue-fg,var(--text-primary)); }
.tile { border-radius:var(--radius-md); }
.tile-lg { inline-size:4rem; block-size:4rem; border-radius:var(--radius-lg); }
.avatar { border-radius:50%; font-size:var(--text-meta); font-weight:600; object-fit:cover; }
.avatar-lg { inline-size:4rem; block-size:4rem; font-size:var(--text-body); }
.card.is-tinted { background:var(--hue-bg,var(--bg-subtle)); border-color:transparent; }
.card.is-tinted .t-meta { color:var(--text-secondary); }
.card.is-tinted .tile { background:var(--bg-surface); }
@media (hover:hover) { .card-link:hover { border-color:var(--border-control); } }
@media (min-width:640px) { .card { padding:var(--space-6); } }

.list { list-style:none; margin:0; padding:0; }
.row { display:flex; align-items:center; gap:var(--space-4); min-block-size:4.75rem;
  padding-block:var(--space-2); }
.row + .row { border-block-start:1px solid var(--border-subtle); }
.row-main { flex:1; min-inline-size:0; line-height:1.4; overflow-wrap:anywhere; }
.row-button { display:grid; grid-template-columns:auto minmax(0,1fr) auto auto; flex:1; align-items:center;
  column-gap:var(--space-4); row-gap:var(--space-2); min-inline-size:0; min-block-size:4.25rem; padding:0;
  border:0; background:none; text-align:start; cursor:pointer; }
@media (hover:hover) { .row-button:hover .row-title { text-decoration:underline; text-underline-offset:.2em; } }
@media (max-width:639px) { .row { flex-wrap:wrap; } }

.table { inline-size:100%; border-collapse:collapse; font-size:var(--text-label); }
.table th,.table td { block-size:3.75rem; padding-inline:var(--space-4); text-align:start;
  border-block-end:1px solid var(--border-subtle); }
.table th { font-size:var(--text-meta); font-weight:500; color:var(--text-secondary); }
.table .num { text-align:end; font-variant-numeric:tabular-nums; }

.dialog { inline-size:min(520px,100% - 2 * var(--space-4)); padding:var(--space-6);
  border:1px solid var(--border-subtle); border-radius:var(--radius-2xl);
  background:var(--bg-surface); color:var(--text-primary); box-shadow:var(--shadow-modal); }
.dialog::backdrop { background:var(--scrim); }
.dialog[open] { animation:pop var(--dur-base) var(--ease-out); }
@media (max-width:639px) {
  .dialog { inline-size:100%; max-inline-size:100%; margin-block-end:0;
    border-radius:var(--radius-2xl) var(--radius-2xl) 0 0;
    padding-block-end:calc(var(--space-5) + env(safe-area-inset-bottom)); }
  .dialog[open] { animation:sheet var(--dur-slow) var(--ease-out); }
}
.dialog.is-tall { block-size:min(40rem,92dvh); overflow:hidden; }
.dialog.is-tall[open] { display:flex; flex-direction:column; }
.dialog-head { flex:none; }
.dialog-body { flex:1; min-block-size:0; overflow-y:auto; scrollbar-gutter:stable;
  margin-inline:calc(-1 * var(--space-1)); padding-inline:var(--space-1); }
@media (hover:hover) and (pointer:fine) {
  .dialog::-webkit-scrollbar-track { margin-block:var(--radius-2xl); }
  .dialog-body { margin-inline-end:calc(-1 * var(--space-3));
    padding-inline-end:calc(var(--space-3) - var(--scrollbar-size)); }
}
.dialog-actions { display:flex; flex:none; flex-wrap:nowrap; justify-content:flex-end; gap:var(--space-2); }
@media (max-width:639px) { .dialog.is-tall { block-size:92dvh; } }

.toast { position:fixed; z-index:var(--z-toast); inset-inline:var(--space-4);
  inset-block-end:var(--space-9); inline-size:fit-content; max-inline-size:90vw; margin-inline:auto;
  display:flex; align-items:center; gap:var(--space-2); padding:var(--space-4) var(--space-5);
  background:var(--bg-surface); border-radius:var(--radius-lg);
  box-shadow:var(--shadow-float); animation:toast var(--dur-base) var(--ease-out); }
.toast.is-error { background:var(--error-bg); color:var(--error-fg); }
.banner { display:grid; grid-template-columns:auto 1fr auto; align-items:center; gap:var(--space-3);
  padding:var(--space-4); border-radius:var(--radius-lg); }
@media (max-width:639px) {
  .banner { grid-template-columns:auto 1fr; }
  .banner .btn { grid-column:1 / -1; }
}

.state { display:flex; flex-direction:column; align-items:center; gap:var(--space-4);
  text-align:center; }
.copy { display:flex; align-items:center; gap:var(--space-3); padding:var(--space-3);
  padding-inline-start:var(--space-4); background:var(--bg-subtle); border-radius:var(--radius-lg); }
.copy-text { flex:1; min-inline-size:0; display:flex; flex-direction:column; }
.copy-value { font-family:var(--font-mono); font-size:var(--text-meta); line-height:1.6; overflow-wrap:anywhere; }
.skeleton { position:relative; overflow:hidden; inline-size:100%; block-size:6rem;
  background:var(--bg-subtle); border-radius:var(--radius-lg); }
.skeleton::after { content:""; position:absolute; inset:0; transform:translateX(-100%);
  background:linear-gradient(90deg,transparent,var(--bg-hover),transparent);
  animation:shimmer 1.4s infinite; }
.meter { display:block; appearance:none; inline-size:100%; block-size:6px; overflow:hidden; border:0;
  border-radius:var(--radius-full); background:var(--bg-subtle); }
.meter::-webkit-progress-bar { background:var(--bg-subtle); }
.meter::-webkit-progress-value { background:var(--text-secondary); }
.meter::-moz-progress-bar { background:var(--text-secondary); }
.meter.is-full::-webkit-progress-value { background:var(--warning-fg); }
.meter.is-full::-moz-progress-bar { background:var(--warning-fg); }
.spinner { inline-size:24px; block-size:24px; border-radius:50%;
  border:3px solid currentColor; border-inline-end-color:transparent;
  animation:spin .8s linear infinite; }

@keyframes pop { from { opacity:0; transform:scale(.96); } }
@keyframes sheet { from { transform:translateY(100%); } }
@keyframes toast { from { opacity:0; transform:translateY(12px); } }
@keyframes shimmer { to { transform:translateX(100%); } }
@keyframes spin { to { transform:rotate(360deg); } }
```

### 12.5 Reference screen
```html
<main class="container stack">
  <h1>Projects</h1>
  <div><button type="button" class="btn btn-primary">Create project</button></div>
  <ul class="list card">
    <li class="row">
      <span class="tile hue-violet" aria-hidden="true"><svg class="icon icon-md"><!-- Lucide shopping-bag --></svg></span>
      <div class="row-main">
        <div><a href="/p/1">Online store</a></div>
        <div class="t-meta">Shop · updated 2 hours ago</div>
      </div>
      <span class="badge is-success">Running</span>
    </li>
  </ul>
</main>
```

---

## 13. NEVER / ALWAYS

### 13.1 NEVER
1. Text smaller than 15 px (including charts, badges, hints, navigation labels).
2. Icons smaller than 20 px; status dots without a label.
3. Hit area smaller than 44 × 44 px.
4. Two `primary` buttons on one screen.
5. Shrinking elements to fit more: remove or move them instead.
6. A card inside a card, a modal on top of a modal.
7. Sharp corners on buttons, fields, cards and overlays.
8. Raw colors and radii in components.
9. A placeholder instead of a label.
10. Meaning conveyed by color alone.
11. Clickable `div`s.
12. Decorative gradients, grids, glows.
13. Decorative hues on buttons, links, fields or statuses.
14. More than two decorative hues on a screen (charts excepted), or colors assigned by list position.
15. A value to copy in an input, plain text or `code` in a detail view or dialog.

### 13.2 ALWAYS
1. One clear goal per screen.
2. Both themes and 320 px width.
3. Loading, empty and error.
4. A label for any non-obvious action.
5. When in doubt, add air and remove an element.
6. The same category, the same hue, everywhere.
7. A value the user takes elsewhere in a CopyField.

---

## 14. Definition of Done
- [ ] Density budget §1.4 is met
- [ ] No text < 15 px, icons < 20 px or hit areas < 44 px
- [ ] Only the system's tokens and components are used
- [ ] Values to copy are shown in a CopyField (§6.27)
- [ ] States from §6.0; loading, empty, error
- [ ] Keyboard, visible focus, screen reader names
- [ ] Light and dark themes
- [ ] Color budget §1.4 and layer rules §3.1.1 are met
- [ ] 320 px, 1440 px and 200% zoom
- [ ] Reduced motion
- [ ] Long Russian text breaks nothing

---

## 15. Appendices

### 15.1 What to choose

| Task | Component |
|---|---|
| Action | `Button`, `IconButton`, `Menu` |
| Input | `TextField`, `Select`, `Combobox` |
| Value to copy | `CopyField` |
| Selection | `Checkbox`, `Radio`, `Switch`, `SegmentedControl`, `Chip` |
| Status | `Badge` |
| Category, identity | `IconTile`, `Avatar` |
| Grouping | `Card`, `ListRow`, `Tabs`, `Disclosure` |
| Overlay | `Dialog`/`Sheet`, `Menu`, `Tooltip` |
| Message | `Toast` (temporary), `Banner` (persistent) |
| Waiting, emptiness | `Skeleton`, `Spinner`, `Progress`, `EmptyState`, `ErrorState` |
| Data | `Table`, `Metric` |

### 15.2 Summary for AI
```json
{
  "fontPx": { "body": 17, "label": 16, "min": 15 },
  "controlPx": { "sm": 44, "md": 52, "lg": 60, "hitMin": 44 },
  "iconPx": [20, 24, 32],
  "radiusPx": { "sm": 10, "md": 14, "lg": 18, "xl": 24, "2xl": 32, "full": 999 },
  "breakpointsPx": { "md": 640, "lg": 1024 },
  "density": { "primaryPerView": 1, "actionsPerGroup": 3, "blocksFirstScreen": 3, "tableColumns": 5, "huesPerView": 2, "tintedCardsPerView": 1 },
  "decorativeHues": ["violet", "pink", "teal"],
  "durationMs": { "focus": 70, "fast": 120, "base": 200, "slow": 320 }
}
```

### 15.3 Extending the system
1. Check whether an existing component already solves the task.
2. Describe the new one: purpose, anatomy, states, tokens, a11y. Then the code.
3. Add a new token only for a new meaning; add it to both themes and check the contrast.
