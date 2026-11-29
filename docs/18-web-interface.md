# The web interface

The web interface is the server's own page: setup, administration and browsing in any browser, from a 360-pixel phone to a large monitor, with a pointer, touch or a keyboard alone. The server serves it from inside its binary at `/`, and it talks to the same API as every other client (`04-api.md`). It has no player until stage 7: a page's main action is there, and plays nothing yet.

It is built with Svelte and TypeScript and bundled with Vite (D41). It works on a plain-HTTP address (D45). The design it is built from, the design system and the drawings of every page, is kept outside the repository (D55). This document says what the web interface does, as built: each pull request that builds a page writes that page here, with what the design does not draw.

**Begun on 29 November 2026.** Section 1 lists the pages planned for stage 5 and where each one stands. The spike built the first one, sign in, and measured the first load (`02-architecture.md`, section 9.1).

## 1. Pages and their addresses

Every page has its own address, so that Back, reload and links work. An address carries ids, never names: a library or a person can be renamed, and an id stays the same for the life of a server's database (`04-api.md`, section 1). Filters, a sort, a chosen season or folder, and a search are in the query, so that they too survive a reload.

| Page | Address | Who | State |
|---|---|---|---|
| Home | `/` | Everyone signed in | Planned |
| Sign in | `/sign-in` | Anyone | Built in the spike, shown at every address while no one is signed in, until the shell gives it its address |
| Who's watching | `/who` | A browser that holds two or more people | Planned |
| First run | `/setup`, then `/setup/library`, `/setup/key`, `/setup/encoding`, `/setup/done` | Anyone holding the setup code, while the server has no person | Planned |
| A library | `/library/{id}`, with `type`, `unwatched`, `genre`, `sort`, `order`, and `folder` in a home-videos library | Everyone signed in | Planned |
| A film, a series, a collection, a home video | `/item/{id}`; a series with `season` | Everyone signed in | Planned |
| A person | `/person/{id}` | Everyone signed in | Planned |
| Search | `/search`, with `q` | Everyone signed in | Planned |
| A genre | `/genre/{name}` | Everyone signed in | Planned |
| My list | `/my-list`, with `type` and `sort` | Everyone signed in | Planned |
| Settings | `/settings/account`, `/settings/languages`, `/settings/appearance`, `/settings/pair`, `/settings/about` | Everyone signed in | Planned |
| Approve a pairing code | `/pair`, with `code` | Anyone; approving needs a sign-in | Planned |
| Overview | `/server` | Admins | Planned |
| Libraries | `/server/libraries` | Admins | Planned |
| How names were read | `/server/libraries/{id}/names` | Admins | Planned |
| People and devices | `/server/people` | Admins | Planned |
| Review and match | `/server/review`, with `state`; one item `/server/review/{id}` | Admins | Planned |
| Import from Jellyfin | `/server/import` | Admins | Planned |
| Playback | `/server/playback` | Admins | Planned |
| About | `/server/about` | Admins | Planned |

- A season or an episode has no page of its own (D30). Its address is its series' page with the season chosen.
- An address that no page has shows "Nothing at this address", inside the shell, with a way back to Home.
- The server answers every address under `/` that is not a file of the web interface with the page itself, so that an address typed or reloaded opens the right page. It never does so under `/api/`, `/img/` or `/healthz` (`02-architecture.md`, section 9).

## 2. States

Every page tells the truth about what it can and cannot do (`10-clients.md`, section 3, item 6). These states are shared by every page. A page's own states are written with the page.

| State | What the page does |
|---|---|
| The server stops answering | A warning banner at the top of the content says so, and that it is trying again. What is on screen stays. |
| Signed out from elsewhere | The browser's token was revoked on another device: Sign in, with a banner saying why. |
| A page for admins only | Opened by someone who is not an admin: "Only admins can see this", and the Server item is not in their navigation. |
| Nothing to show | An empty state with what to do next, at most one button. |
| Loading | A box of the right shape and colour for each image, and no spinner for anything already known. |
| An item without metadata yet | The title from its file's name, a plain tile in place of artwork. |
| A file that is away | Its artwork dimmed, the reason in words, and what needs the file disabled. |

## 3. What it is made of

- **Style variables** (`web/src/styles/tokens.css`), written from the design's tokens (D55): the colour roles in both colourways, the type styles of the web as classes (`t-display` to `t-label-s`), space, radius, the focus ring, sizes of controls, durations, easing and opacities. Lagoon, the light colourway, is the page's when the system is light, and Paper, the dark one, when it is dark; a person's choice in Settings sets `data-theme` on the root and wins. Only the roles are there, not the steps of the teal scale they are drawn from, and nothing of the TV's or of touch.
- **The typeface:** Figtree in weights 400, 500 and 600, which are all the design uses, as WOFF2 files of its Latin and extended Latin subsets, under the SIL Open Font License 1.1 (`web/src/fonts/OFL.txt`). The extended Latin files load only for a character in them. Other scripts fall back to the system's typeface.
- **Brand files,** as the brand's own script makes them, unchanged: the favicon as SVG and ICO, the Apple touch icon, the manifest with its three PNG icons in `web/public/`, which are served at fixed addresses; and in `web/src/brand/` the lockup in both colourways, which sign-in shows at 40 px, the one for the colourway in use.
- **Components** (`web/src/components/`) are built from the design system's: sizes and states from it, written as each page needs them. So far: the button (primary, tonal, text, danger; disabled; busy with a ring and what is happening) and the outlined text field (its label in the border; focused, in error with what is wrong under it, disabled).

## 4. The pages

### Sign in

Built in the spike. A browser that holds no one sees it.

- A column 400 px wide, centred, outlined: the lockup, "Sign in to" and the server's name as the page's one heading, Name and Password, Sign in as the one primary button across the column, and under it "Forgotten your password? An admin can set a new one." Under 600 px the column takes the width and loses its outline.
- Signing in sends the name, the password and this browser as a device: its id, made once and kept (`02-architecture.md`, section 10), a name read from the browser, such as "Firefox on Linux", and `runnel-web/` with the server's version (`04-api.md`, section 3.2).
- With the keyboard alone: Tab goes Name, Password, Sign in, and Enter in either field signs in.

| State | What the page shows |
|---|---|
| Busy | The button says "Signing in…" with a ring, and takes no second press. |
| Wrong name or password | The password field in error, "Wrong name or password" under it, and the focus back in it. |
| Too many tries | A banner: "Too many tries. Wait a minute and try again." |
| The server cannot be reached | A banner that says so. |
| Signed in | Until the shell is built, the person's name and Sign out. |
