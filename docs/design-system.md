# PreBell design system — "Saffron Market"

All colours, fonts, motion and the Tailwind/PrimeNG theme live in **one folder**: `web/src/styles/theme/`.
`web/src/styles.css` only imports `styles/theme/index.css`. Components never define colours.

| File | What it holds |
|---|---|
| `tokens.css` | The theme's CSS variables (light, `[data-theme="dark"]`, OS fallback) + helpers `.price .gain .loss .pill .card .btn`. Values: see Tokens below. |
| `tokens.json` | Same values for other tools (Figma, native). Keep in sync with `tokens.css`. |
| `tailwind-theme.css` | Tailwind v4 `@theme inline` mapping utilities → variables, `rounded-card/control`, `shadow-card`, `dark:` variant. |
| `base.css` | Body/font/heading weights, `.page-sub`, `.card-title`/`.chip-icon`, `.tag`, `.banner-warn`, `.link`, `.btn-*`, `.input`, `.seg`, legacy `.num/.up/.down`. |
| `motion.css` | Animations and futuristic accents (see Motion). |
| `primeng-preset.ts` | `definePreset(Aura)`: saffron primary, warm surfaces, semantic tokens → CSS variables, `p-message` colours. |
| `chart-theme.ts` | Reads the live variables for echarts / lightweight-charts. |
| `index.css` | Entry point: Tailwind → tokens → mapping → base → motion → PrimeIcons. |

Font: Plus Jakarta Sans 400/600/700 (Google Fonts link in `web/src/index.html`). Headings 600/700, body 400. There is no 500, so use `font-semibold` rather than `font-medium`.

## Tokens

Saffron Market, light + dark. Light: the page is a warm tan and cards / the sidebar are white so they stand out;
borders are visible and warm. Every text token passes WCAG AA (4.5:1) on white and on the page tan (ratios in the right column, light).

| Token | Light | Dark | Use | AA (light) |
|---|---|---|---|---|
| `--bg` | `#F6EEE4` | `#14100D` | Page background | |
| `--surface` | `#FFFFFF` | `#1D1814` | Cards, popovers, dialogs, inputs | |
| `--sidebar` | `#FFFFFF` | `#1A1511` | App sidebar (`bg-sidebar`) | |
| `--surface-muted` | `#F7EEE6` | `#251D17` | Muted fills: table heads, tracks, segmented control | |
| `--surface-hover` | `#FBF3EA` | `#26201A` | Row / nav / menu-option hover (`hover:bg-surface-hover`) | |
| `--selected` | `#FFE6D1` | `#3A2410` | Active nav item, selected option (PrimeNG highlight) | |
| `--border` | `#E3D2BF` | `#2E2620` | Card and box borders (`border-border`) | |
| `--border-divider` | `#EFE2D3` | `#2A231D` | Rows / sections inside a card (`border-divider`, `divide-divider`), skeletons | |
| `--border-control` | `#D9C5B0` | `#3A3028` | Inputs, selects, date pickers, secondary buttons (`border-control`) | |
| `--text` | `#1F1410` | `#F6EEE6` | Primary text | 18.0 card / 15.7 page |
| `--text-muted` | `#5A463A` | `#C9BAAC` | Secondary text, labels, inactive nav | 8.9 / 7.7 |
| `--text-faint` | `#7C685B` | `#9C8B7C` | Hints, placeholders, captions | 5.3 / 4.6 |
| `--accent` | `#D3460F` | `#F28C38` | Primary buttons, focus ring | white on it 4.51 |
| `--accent-hover` | `#C2410C` | `#F5A05A` | Primary button hover | white on it 5.2 |
| `--accent-soft` | `#FFEFE3` | `#3A2212` | Chips, icon tiles (with `--accent-text`) | accent-text on it 4.6 |
| `--accent-text` | `#C2410C` | `#F5A05A` | Orange text / links | 5.2 / 4.5 |
| `--selected-text` | `#9A3412` | `#F8B070` | Text on `--selected` (`text-selected-text`) | 6.1 on selected |
| `--accent-bar` | `#EA580C` | `#F28C38` | 3px bar of the active nav item | |
| `--on-accent` | `#FFFFFF` | `#1A0F05` | Text on `--accent` | |
| `--gain` | `#157D3C` | `#4ADE80` | P&L up (text) | 5.2 / 4.5, 4.6 on gain-soft |
| `--gain-soft` | `#E3F5E8` | `#12301D` | P&L up background (pills, flash) | |
| `--loss` | `#B91C1C` | `#F87171` | P&L down (text) | 6.5 / 5.6, 5.5 on loss-soft |
| `--loss-soft` | `#FDE8E8` | `#3A1717` | P&L down background | |
| `--neutral` | `#5A463A` | `#C9BAAC` | Unchanged | |
| `--warn-bg` / `--warn-text` / `--warn-border` | `#FFF3D6` / `#7A4B00` / `#F2CF7F` | `#2E2410` / `#F5C96A` / `#5A4716` | Warnings (amber) | 6.7 on warn-bg |
| `--secondary` / `--secondary-soft` | `#0F766E` / `#DDF1EE` | `#2DD4BF` / `#0F2E2B` | Chart series, tags, success/info messages | 5.5 / 4.7 on soft |
| `--info`, `--gold`, `--silver` | `#2563EB`, `#B7791F`, `#7C8794` | `#60A5FA`, `#E0B040`, `#A3ADB8` | Charts | |
| `--shadow-card` | `0 1px 2px rgba(60,30,10,.06), 0 4px 12px rgba(60,30,10,.05)` | `none` | `.card`, `shadow-card` | |
| `--radius-card` / `--radius-control` | `12px` / `8px` | same | | |

Two values differ from the source spec so they pass AA: `--accent` is `#D3460F` (spec `#D9480F` gives white text 4.30:1) and
`--gain` is `#157D3C` (spec `#15803D` is 4.36:1 on the page tan). `--accent-soft` (`#FFEFE3`) is lighter than `--selected`
because `--accent-text` on `#FFE6D1` is only 4.31:1; on `--selected` use `--selected-text`.

## Utilities

- Surfaces: `bg-bg` (app background), `bg-surface`, `bg-sidebar`, `bg-surface-muted`, `hover:bg-surface-hover`, `bg-selected`
- Borders: `border-border` (card / box), `border-divider` + `divide-divider` (rows and sections inside a card: any `border-t/b/y` line), `border-control` (inputs, selects, secondary buttons)
- Text: `text-text`, `text-text-muted`, `text-text-faint`
- Brand: `bg-accent`, `hover:bg-accent-hover`, `bg-accent-soft`, `text-accent-text`, `text-on-accent`, `text-selected-text` (on `bg-selected`), `bg-accent-bar`
- Secondary (charts, tags): `text-secondary`, `bg-secondary-soft` (or `.tag`)
- Market (P&L only): `text-gain`, `bg-gain-soft`, `text-loss`, `bg-loss-soft`
- Status: `bg-warn-bg`, `text-warn-text`, `border-warn-border` (or `.banner-warn`), `text-info`
- Commodities: `text-gold`, `text-silver`
- Shape: `rounded-card` (12px), `rounded-control` (8px), `shadow-card`. Font: `font-sans`.
- Opacity modifiers work: `border-loss/30`, `bg-surface-muted/60`.

Components: `.card` (surface, border, radius and shadow), `.btn` (accent) with `.btn-sm`, `.btn-quiet` and `.btn-danger`, `.input`, `.seg` (segmented control; mark the active button with `aria-pressed="true"`), `.price`, `.pill.gain/.loss`, `.tag`, `.link`, `.banner-warn`, `.page-sub`, `.card-title` + `.chip-icon`.

## Rules of thumb (from the theme README)

1. Prices and percentages use the `price` class, which gives tabular digits.
2. Gain and loss colours are for P&L and price changes only, and always come with a sign or ▲/▼. Use teal `secondary` for chart series and tags.
3. Orange text on a light surface uses `text-accent-text`, not `accent`, for contrast.
4. Buttons are `bg-accent text-on-accent` (`.btn`). The active nav item is `bg-selected` + `text-selected-text` with a 3px `accent-bar` bar (`.nav-active`).
5. Cards are `.card` (white, `--border`, `--shadow-card` in light, no shadow in dark). The app background is `bg-bg`; the sidebar is `bg-sidebar`. Lines inside a card use `border-divider`, control outlines `border-control`. Warnings use the `warn-*` tokens.

## Controls, forms, dialogs, feedback

One control height everywhere: `--control-h` (36px) for `.input`, PrimeNG inputs, selects, date pickers and buttons; `--control-h-sm` (32px) for `.btn-sm` / `size="small"`. Never use native `<select>`, `<input type="date|month|datetime-local">`, `window.confirm` or `alert`.

| Piece | Where | Use |
|---|---|---|
| `<app-select>` | `shared/select.ts` | Themed dropdown (PrimeNG Select). `[options]` = strings or `{ label, value, icon?, disabled? }`; works with `[(ngModel)]`; `''`/`null` are valid values ("All accounts"). A search box appears above 8 options (`[filter]` to force). `[clearable]`, `ariaLabel`. For multi-select use `p-multiselect` directly. |
| `<app-date-field>` | `shared/date-field.ts` | Themed date picker (PrimeNG DatePicker). Value is an ISO `YYYY-MM-DD` string (`''` when empty), shown as "04 Dec 2026". Future dates are blocked unless `[allowFuture]="true"`; `[min]`, `[max]`, `[clearable]`. |
| `<app-field>` | `shared/field.ts` | Label above the control, then `[error]` (red, under the field) or `[hint]`. `[required]` adds a red `*`. Put fields in `grid sm:grid-cols-2 gap-x-4 gap-y-3` rather than one long column. |
| `<app-form-dialog>` | `shared/form-dialog.ts` | Every Add / Create / New / Edit flow: `[(visible)]`, `title`, `icon`, `subtitle`, `saveLabel`, `[busy]`, `[error]`, `width` (default 36rem; never wider than 95vw, body scrolls inside 90dvh), `(save)`. Enter saves, Esc / Cancel / mask close, the first field gets focus (a date field only if it is the only one, so its calendar doesn't pop open). Bottom sheet on phones. Validate in the `(save)` handler and show messages with `<app-field [error]>`. Footer is pinned (the body scrolls under it): optional `<span slot="status">` on the left, Cancel then the primary button on the right; side by side on phones. |
| `<app-action-bar>` | `shared/action-bar.ts` | Submit/confirm actions of every page-level form or long list (see "Action bar" below). |
| `ConfirmService` | `core/confirm.service.ts` | `if (!(await confirm.ask({ header: 'Delete account', message: "Delete 'Manual' and its 1 holding? …" }))) return;` Red Delete button by default (`danger: false` for neutral, `acceptLabel` to rename). Say exactly what goes. |
| `NotifyService` | `core/notify.service.ts` | Toasts (one global `<p-toast>`, top-right): `success()` / `info()` 3.5 s, `warn()` 6 s, `error(e)` sticky until closed and uses the API's `{error}` message. Every create / update / delete / import / sync / settings save says what happened ("Account 'Manual' deleted"). Keep page banners (`.banner-warn`, `.banner-error`) for persistent state, not action feedback. `NoticeService` (503 / session) now shows a warn toast. |
| `<app-empty-state>` | `shared/empty-state.ts` | Icon chip, title, one line of help and an action (projected buttons/links). Use it for empty lists and empty tab panels. |
| `<app-carousel>` | `shared/carousel.ts` | One slide at a time with autoplay (see below). |
| `<app-tabs>` + `<app-tab-panel>` | `shared/tabs.ts` | Navigation tabs (see below). |

CSS helpers in `base.css`: `.field*`, `.banner-error`, `.icon-btn` (+ `.danger`) for icon-only row actions (always give an `aria-label`), `.chip` + `.chip-held` ("In portfolio") / `.chip-star` ("Bookmarked") row tags.

### Action bar — `app-action-bar`

**Rule:** the actions of a page-level form or a long list (Save, Confirm, Import, Run…) never sit at the end of a long page.
Put `<app-action-bar>` as the **last child** of the form/section: it sticks to the bottom of the viewport while that
container is on screen and rests at the container's end once you scroll past it. Actions are **right-aligned**:
projected extras, then the secondary (Cancel / Back / Reset), then the primary as the rightmost button. Dialogs follow the
same rule through `<app-form-dialog>`'s pinned footer.

```html
<form class="card p-4 md:p-5 flex flex-col gap-4" novalidate (submit)="$event.preventDefault(); save()">
  …fields…
  <app-action-bar [flush]="true" primaryLabel="Save" [busy]="busy()" secondaryLabel="Cancel" (secondary)="back()">
    <span slot="status">12 of 14 rows selected · 2 errors</span>          <!-- optional, left -->
    <p-button type="submit" label="Preview again" [outlined]="true" />   <!-- optional extras, left of secondary -->
  </app-action-bar>
</form>
```

- Inputs: `primaryLabel`, `primaryIcon` (default `pi pi-check`), `primaryType` (`'submit'` default: the surrounding `<form>`
  handles it; `'button'` emits `(primary)`), `secondaryLabel` / `secondaryIcon` + `(secondary)`, `[busy]` (spinner on primary,
  primary and secondary disabled), `[disabled]`, `[danger]`, `[flush]`, `ariaLabel`.
- `[flush]="true"` inside a padded card: the bar bleeds to the card's edges (it reads the parent's padding and corner
  radius; a `display: contents` parent such as `<form class="contents">` is skipped) and shows a top border only.
  Without `flush` it is a standalone rounded panel.
- Look: frosted surface (`--surface` 88% + blur), `--border` top border, 56px min height, safe-area inset at the bottom;
  a soft upward shadow only while it is pinned (`.stuck`). It lives inside the page column, so it never covers the sidebar
  and always matches the content width. Being in the flow, the last row can always scroll fully above it;
  `html:has(.action-bar-host)` adds `scroll-padding-bottom` so focused fields are not hidden under it.
- Phones (< 640px): the status takes its own line; the buttons share one row, full width, side by side.
- Keyboard: Ctrl/⌘+Enter clicks the primary while focus is inside the bar's container (or when it is the only bar on the page).
- Used on: Add portfolio (quick, dated trade, mutual fund incl. SIP preview, other assets), import upload + import preview
  ("Confirm import" / "Cancel", "N of M rows selected · K new · J updates"), Settings (notifications, alert thresholds),
  Analysis → Settings (limits), Rebalance (targets, "Total N / 100%"), Screener (Run screen).

### Tabs — `app-tabs`

For in-page **navigation** (Analysis sections, Add portfolio methods, Review list scopes, Reports). Small **value toggles** (theme, chart range 1M/1Y) stay `.seg`.

```html
<app-tabs #t [items]="tabs" [(active)]="tab" ariaLabel="Analysis" />
<app-tab-panel [for]="t"> … </app-tab-panel>           <!-- full-width card; [card]="false" for none -->
```

- `items: TabItem[]` — `{ key, label, icon?, badge?, link?, queryParams?, disabled? }`. Badges are counts (`price` digits).
- Key mode: `[(active)]` (or `[active]` + `(activeChange)`). Route mode: give items a `link` (+ `queryParams`); the active tab follows the URL unless `[active]` is set.
- Full-width bar with a bottom border; icon + label; active = `accent-text` with a 2px accent underline that slides between tabs (off under reduced motion); hover = text colour.
- Keyboard: ←/→, Home/End move and activate; `tablist`/`tab`/`tabpanel` roles, the panel is labelled by the active tab.
- Narrow screens scroll horizontally with fading edges; tabs never wrap.

### Carousel — `app-carousel`

For a banner that rotates through a short list (dashboard "Top stories", `features/dashboard/news-carousel.ts`). Not for lists people need to scan: use a list or a table.

```html
<app-carousel [items]="stories()" [(index)]="i" [interval]="6000" ariaLabel="Top stories" [itemKey]="key">
  <div carouselHead>…title, toggles, "View all" link…</div>                   <!-- optional, left of the controls -->
  <ng-template appCarouselSlide [appCarouselSlideOf]="stories()" let-s let-n="index"> … </ng-template>
</app-carousel>
```

- Inputs: `items` (required), `index` (two-way; `(indexChange)` alone works too), `interval` (ms, default 6000), `autoplay` (default `true`), `ariaLabel`, `itemKey` (`(item, i) => key`; give it so a data refresh keeps the slide on screen in place). Slide context: `$implicit`, `index`, `count`, `active`. `[appCarouselSlideOf]` only types `let-s`.
- Controls (shown with 2+ slides): dots (a "3 / 10" counter on phones), pause/play, Prev/Next. Swipe on touch, ←/→ while focus is inside.
- Autoplay pauses on hover, keyboard focus, touch, a hidden browser tab and the pause button; it resumes where it stopped. A 2px accent bar shows the time to the next slide.
- Height: all slides share one grid cell, so the carousel is as tall as its tallest slide and never jumps. Give the slide content a `min-height` if empty states must match.
- Motion: the new slide fades and slides 24px in the travel direction. Under `prefers-reduced-motion` autoplay starts off (the play button still works) and slides switch instantly.
- A11y: `region` + `aria-roledescription="carousel"`, slides are `group` / `"slide"` labelled "3 of 10"; hidden slides are `inert`; the live region is `off` while autoplay runs and `polite` otherwise.
- Clickable slides: put one real link in the slide with a stretched `::after` over the slide (see `.ts-link` in news-carousel) and lift inner links (company chips) with `relative z-[2]`.
- Pure helpers for tests and reuse: `wrapIndex(i, n)`, `autoplayRuns(on, count, held)`, `AutoplayClock` (pausable timer).

### Pagination — `app-paginator`

Every list that can grow past 20 rows is paged, 20 per page, with the page in the URL (`?page=N`, page 1 = no param) so back, refresh and deep links work. No "Load more" buttons.

```html
<!-- Fully loaded list (client-side): -->
<div #list class="card"> @for (t of cp.rows(); track t.id) { … }
  <app-paginator class="px-4 py-3 border-t border-border" [page]="cp.page()" [total]="cp.total()" [scrollTarget]="list" (pageChange)="cp.go($event)" />
</div>
<!-- Cursor API (?before=… → { items, nextCursor }), no total: -->
<app-paginator [page]="pg.page()" [pages]="pager.known()" [hasNext]="pager.hasNext(pg.page())" [shown]="items().length" [busy]="loading()" (pageChange)="pg.go($event)" />
```

- Inputs: `page` (1-based), `pageSize` (default 20, two-way), `total` (known item count) **or** `pages` + `hasNext` (cursor mode), `shown` (items on this page, for "Showing 21–40"), `pageSizes` (e.g. `[20, 50, 100]` adds a rows-per-page `app-select`), `scrollTarget` (scrolled to the top on a page change, clearing the sticky mobile header), `busy`, `ariaLabel`. Output `pageChange`.
- Look: Prev · 1 … 4 **5** 6 … 12 · Next (all pages up to 7), "Showing 21–40 of 230" on the left; phones get Prev · "Page 3 of 12" · Next. 36px controls (`--control-h`); the current page is `accent-soft` + `accent-text` with `aria-current="page"`. The host (with your padding/border classes) is hidden when everything fits on one page.
- Cursor mode never invents a total: it shows the pages visited so far and Next while the last one returned a `nextCursor`.
- State helpers in `shared/pagination.ts`:
  - `injectClientPager(() => items())` → `{ page, size, total, rows, go }` for loaded lists (page clamped to the last page). Call `cp.go(1)` when a filter changes.
  - `injectPageParam()` → `{ page, go }` for `?page=N` alone.
  - `CursorPager` remembers the cursor of every page seen (page 1 = none, page N+1 = page N's `nextCursor`); `loadCursorPage(pager, page, cursor => fetch)` loads a page directly or walks forward to a deep-linked one (max 20 requests), and ends with `{ page, response }` or `{ redirect }` (page past the end → 1; an empty page after a full one → the page before). Reset the pager when the filter changes.
  - Pure: `pageWindow(page, last)`, `pageSlice(items, page)`, `pageCount(total)`, `rangeLabel(page, size, shown)`, `parsePage('3')`, `PAGE_SIZE`.
- Paged today: News (All · My stocks · Filings · company filter; cursor), News picks, company News tab (cursor), Transactions (with 20/50/100), Reports, Recent alerts, Screener results.

## Shared library

Anything used by two or more modules lives in `web/src/app/shared/` (UI, pipes, pure helpers) or `web/src/app/core/` (services). `shared/index.ts` re-exports it all (`import { CardHeader, fmtChange } from '../../shared';`); direct file imports are fine too. Keep APIs small and typed; add a spec for pure helpers.

| Name | File | What it does | Inputs / API | Example |
|---|---|---|---|---|
| `<app-page-header>` | `page-header.ts` | Page `h1` + muted subtitle + actions on the right. | `title`, `subtitle`; projected actions | `<app-page-header title="Transactions" subtitle="…"><a class="btn">Add</a></app-page-header>` |
| `<app-card-header>` | `card-header.ts` | Card title: accent icon chip + 600 title, actions on the right. Replaces hand-written `.card-title` + `.chip-icon` markup. | `icon`, `iconClass`, `level` (`h2` default, `h3`, `div`), `headingId`; title is projected, `[actions]` slot on the right; spacing on the host | `<app-card-header icon="pi pi-bell" class="mb-3">Recent alerts <a actions class="link text-xs">All →</a></app-card-header>` |
| `<app-error-banner>` | `error-banner.ts` | `.banner-error` with `role="alert"`; renders nothing (host hidden) while the message is empty. | `message`; projected extra (Retry) | `<app-error-banner class="mb-4" [message]="error()" />` |
| `<app-paginator>` | `paginator.ts` | Pager, see above. | see above | |
| `<app-brand-logo>` | `brand-logo.ts` | PreBell brand. `wordmark` = rising bars \| "PreBell" + "ANALYZE • TRACK • INVEST" (auth card), drawn in code from tokens ("Pre" `--text`, "Bell" accent gradient, bars `--accent` mixed into `--bg`), so it suits both themes. `mark` = app icon (`public/brand/prebell-mark-128.png`) + "PreBell" (shell sidebar / top bar, auth brand panel). `icon` = image only (`lg` = full tile `prebell-icon-256.png`). Favicons/app icons live in `public/` (`favicon.ico` 16/32/48, `favicon-32.png`, `icon-192/512.png`, `apple-touch-icon.png`). | `variant` (`'wordmark'` \| `'mark'` default \| `'icon'`), `size` (`'sm'` \| `'md'` \| `'lg'`), `tone` (`'auto'` \| `'on-accent'`: currentColor text for `.mesh` panels), `tagline` (wordmark catch line, default on) | `<app-brand-logo variant="wordmark" size="lg" />` |
| `<app-rupee-coin>` | `rupee-coin.ts` | Small gold ₹ coin (Groww-style marker before a price / "Today" line). Decorative (`aria-hidden`), so the text beside it carries the meaning. Gold disc `--gold`, rim `--warn-border`, ₹ in `--surface`. | `size`: `'sm'` (16px, default; cards and rows) \| `'md'` (20px; "Your holding" card) | `<app-rupee-coin size="sm" /> <span class="price">{{ h.ltp \| inr }}</span>` |
| `<app-action-bar>` | `action-bar.ts` | Sticky bottom bar for page-level form / long-list actions: status left, secondary then primary on the right; Ctrl/⌘+Enter = primary. See "Action bar". | `primaryLabel`, `primaryIcon`, `primaryType`, `secondaryLabel`, `secondaryIcon`, `busy`, `disabled`, `danger`, `flush`, `ariaLabel`; `(primary)`, `(secondary)`; `[slot=status]` + projected extras | `<app-action-bar [flush]="true" primaryLabel="Save" [busy]="busy()"><span slot="status">3 changes</span></app-action-bar>` |
| `<app-empty-state>`, `<app-skeleton>`, `<app-select>`, `<app-date-field>`, `<app-field>`, `<app-form-dialog>`, `<app-tabs>`, `<app-carousel>` | | See "Controls, forms, dialogs, feedback" and "Motion". | | |
| Format helpers | `format.ts` | Display formatting, '—' for missing / non-finite values; accept numbers or numeric strings. | `toNum`, `fmtInr(v, 0\|2)` (₹1,23,456.70), `fmtRupees(v, maxDigits)` (₹1,234.5, NAVs), `fmtNum`, `fmtSigned` (+1,234.5), `fmtPct(v, signed, digits)`, `fmtChange` (▲ +1.23%), `fmtFixed`, `fmtCrore` (₹4.79 lakh cr), `plusSign`, `changeArrow` (▲/▼/''), `changeClass` (`text-gain`/`text-loss`/''), `timeAgo` ("3 h ago") | `<td class="price" [class]="tone(x)">{{ x \| change }}</td>` with `tone = changeClass` |
| Pipes | `format.pipes.ts` | Template wrappers of the helpers. | `inr` (`\| inr:0`), `pct` (`\| pct:false`), `num`, `change` (`\| change:1`), `ago` | `{{ it.publishedAt \| ago }}` |
| Privacy ("hide my values") | `privacy.ts` + `core/privacy.service.ts` | Masks the user's own money / quantities when the eye toggle is on. See "Hide my values". | `mask` pipe (`\| mask`, `\| mask:'qty'`, `\| mask:'pct'`, `\| mask:'text'`), `<app-privacy-toggle [label]>`, `maskValue(text, hidden, kind)`, `MASK_MONEY` / `MASK_QTY` / `MASK_RETURN_PCT`, `PrivacyService.hidden()` / `toggle()` | `{{ h.value \| inr:0 \| mask }}` |
| Tone helpers | `tone.ts` | One map from meaning to pill classes (soft bg + text + border); pair with `border rounded-full`. | `TONE_PILL[tone]` (`gain`/`loss`/`warn`/`neutral`/`muted`), `directionTone` / `directionArrow` (AI impact: positive/negative/mixed), `signalTone` / `signalLabel` (buy … avoid, holding labels) | `<span class="px-2 rounded-full border" [class]="signalTone(s)">{{ signalLabel(s) }}</span>` |
| `apiError(e, fallback?)` | `core/api.service.ts` | The API's `{error}` text, else `fallback` (else the HTTP message). Use it for every inline / banner error. | | `error: (e) => this.error.set(apiError(e, 'Could not load news'))` |
| `n()`, `Num`, `PricePoint` | `api-types.ts` | Wire types shared by modules (`n` = `toNum`). | | |

## Adding a colour

1. Add the variable to **all three** blocks in `tokens.css`: `:root`, `:root[data-theme="dark"]` and the `prefers-color-scheme` fallback. Add it to `tokens.json` as well.
2. Map it in `tailwind-theme.css`: `--color-foo: var(--foo);` gives `bg-foo`, `text-foo` and `border-foo`.
3. If PrimeNG or the charts need it, reference `var(--foo)` in `primeng-preset.ts` or read it in `chart-theme.ts`.

Never put hex or `gray-*`/`red-*` utilities in components. Two exceptions remain: the modal/drawer scrim uses `bg-black/30`, and `motion.css` uses `black` inside mask gradients, where it is alpha only.

## Theme switching

- `core/theme.service.ts` holds the choice (`'light' | 'dark' | 'system'`, default `system`) in localStorage under `prebell.theme`. It always writes the **resolved** theme to `<html data-theme>`, and on `system` it follows OS changes live. `resolved()` is a signal.
- An inline script in `index.html` sets `data-theme` before Angular boots, so dark mode loads without a white flash.
- tokens.css, the Tailwind `dark:` variant and PrimeNG (`darkModeSelector: '[data-theme="dark"]'`; Aura's `light-dark()` follows `color-scheme`) all key off that one attribute.
- UI: `<app-theme-toggle />` (`shared/theme-toggle.ts`) appears in the sidebar account menu, the mobile header (`[compact]="true"`), Settings → Appearance and the auth pages.
- Switching adds `html.theme-anim` for about 300 ms, which gives a short colour transition. Initial load has no transition.

## Hide my values (privacy toggle)

An eye button (like Groww) hides the user's **own** money and positions on every page. It sits on the Holdings
summary card and beside the value on the Portfolio header (Settings → Appearance has a switch too); **Shift+H** toggles it
anywhere outside a text field.

- **State:** `core/privacy.service.ts` → `PrivacyService.hidden()` (signal), `toggle()`, `set(bool)`. Saved in localStorage
  under `prebell.hideValues` (`'1'` = hidden), default off. While on, `<html>` has `.values-hidden`.
- **Templates:** chain the impure `mask` pipe (`shared/privacy.ts`) after the formatting pipe. It re-renders the moment the
  signal flips, no reload:
  ```html
  {{ o.totals.value | inr:0 | mask }}          <!-- ₹ •••••• -->
  {{ plus(h.pnl) }}{{ h.pnl | inr:0 | mask }}    <!-- +₹ •••••• (the sign/colour stays: direction is visible from the % anyway) -->
  {{ h.qty | num | mask:'qty' }}                <!-- •• -->
  {{ h.pnlPct | pct | mask:'pct' }}             <!-- visible; masked only if MASK_RETURN_PCT = true -->
  {{ status | mask:'text' }}                    <!-- •••• -->
  ```
  `'—'` / empty values stay as they are. Keep the element's `price` class (tabular digits); the masks are about as wide as
  the numbers, so nothing jumps.
- **TS (chart tooltips, axis labels, strings built in code):** `maskValue(fmtInr(v), privacy.hidden(), 'money')`; read
  `privacy.hidden()` inside the `computed` that builds chart options so they rebuild on a toggle. A chart of the user's
  money over time gets `class="priv-blur"` (blurred while hidden) **and** masked axis/tooltip values.
- **Toggle UI:** `<app-privacy-toggle />` (`.icon-btn`, `pi-eye` / `pi-eye-slash`, `aria-pressed`, title "Hide values" /
  "Show values"); `[label]="true"` adds the word. `[round]="true"` makes it a circle (Holdings summary card). Accent-soft background while values are hidden.
- **Mask:** the user's portfolio value, invested, current value, P&L amounts (total, day, realised, per holding), quantities,
  units, average cost, transaction qty/price/amount/charges, account totals, allocation / rebalance / analysis rupee
  figures, tax amounts, report ₹ figures about the user's portfolio, "Your holding" (company page) / "In portfolio" quantities and values,
  dashboard "your portfolio" section.
- **Never mask:** market data — stock / fund prices (LTP, NAV), index levels, market % changes, news, signals and buy zones.
  The user's return **percentages** (P&L %, day %, XIRR, weights) stay visible too (Groww-style); flip
  `MASK_RETURN_PCT` in `shared/privacy.ts` to hide them with every `| mask:'pct'` binding.
- **Motion:** a toggle adds `html.privacy-anim` for ~300 ms: `.price` / `.priv` text fades in from 15% (260 ms,
  `--ease-out`), so values cross-fade to dots and back. Off under reduced motion. Put `.priv` on a masked element that
  has no `price` class.

## Charts

`chart-theme.ts` provides:

- `readChartTheme()`: resolved colours plus a categorical `palette` (teal first).
- `echartsBase()`: text, tooltip, legend and axis colours.
- `lwcOptions()`: lightweight-charts layout and grid.
- `resolveColor('--secondary')`, `withAlpha()` and `mix()`.

To re-render on a theme change, read `inject(ThemeService).resolved()` inside the `computed`/`effect` that builds the options. `app-ts-chart` (`web/src/app/shared/ts-chart.ts`) accepts `'--token'` or `'var(--token)'` series colours and re-applies its options itself.

## Motion

Motion is CSS-first and lives in `motion.css`. It animates transform and opacity only. The one exception is `.draw`, which animates an SVG stroke. Everything is off under `prefers-reduced-motion`.

| Class / API | Use |
|---|---|
| `withViewTransitions()` + `.vt-page` on `<main>` | Route cross-fade and slide. Skipped when only query params change. |
| `.fade-up` (`--i` for delay), `.stagger` on a grid | Entrance on first render. |
| `.lift` | Hover lift (-2px) with an accent-tinted border and glow. |
| `[appFlash]="value"` (`shared/motion.directives.ts`) | Briefly flashes gain-soft or loss-soft when the number changes. |
| `[appCountUp]="value" [format]="fn"` (same file) | Counts up to the value on load. Used on the dashboard indices. |
| `<app-skeleton variant="lines\|tiles\|cards\|table" [count]>` (`shared/skeleton.ts`) + `.skeleton` | Shimmer placeholders while a page loads. |
| `.nav-item`, `.nav-active`, `.nav-sub` | Sidebar links (active = `--selected` pill, `--selected-text`, 3px `--accent-bar` bar; hover = `--surface-hover`; icons nudge on hover) and collapsible groups (`NAV_GROUPS` in `core/nav.ts`, set per route with `data.nav.group`). One group open at a time; clicking the page closes it; pointer/focus back in the sidebar reopens the current page's group. |
| `.pop-in` / `.pop-in-top` | Menus open with a scale and fade. |
| Global `button` / `.p-button` | Press-down scale, plus an accent glow on `:focus-visible`. |
| `.hairline-top`, `.glow-saffron`, `.glass` | Saffron→teal top hairline, radial glow behind the dashboard header, frosted header and menus. |
| `.ticker` > `.ticker-track` | Auto-scrolling index strip (put the items in twice). Pauses on hover. |
| `.mesh`, `.candle-rise`, `.draw`, `.float-y`, `.shake` | Auth brand panel: drifting gradient, rising candles, self-drawing sparkline, error shake. |
