# The web interface

The web interface is the server's own page: setup, administration and browsing in any browser, from a 360-pixel phone to a large monitor, with a pointer, touch or a keyboard alone. The server serves it from inside its binary at `/`, and it talks to the same API as every other client (`04-api.md`). It has no player until stage 7: a page's main action is there, and plays nothing yet.

It is built with Svelte and TypeScript and bundled with Vite (D41). It works on a plain-HTTP address (D45). The design it is built from, the design system and the drawings of every page, is kept outside the repository (D55). This document says what the web interface does, as built: each pull request that builds a page writes that page here, with what the design does not draw.

**Begun on 29 November 2026.** Section 1 lists the pages planned for stage 5 and where each one stands. The spike built the first one, sign in, and measured the first load (`02-architecture.md`, section 9.1).

## 1. Pages and their addresses

Every page has its own address, so that Back, reload and links work. An address carries ids, never names: a library or a person can be renamed, and an id stays the same for the life of a server's database (`04-api.md`, section 1). Filters, a sort, a chosen season or folder, and a search are in the query, so that they too survive a reload.

| Page | Address | Who | State |
|---|---|---|---|
| Home | `/` | Everyone signed in | Its last row, the libraries, built with the shell; the rest planned |
| Sign in | `/sign-in`, with `next` (the address to go back to) and `add` (another person) | Anyone | Built |
| Who's watching | `/who`, with `next` | A browser that holds two or more people | Built |
| Libraries | `/libraries` | Everyone signed in | Built: every library as a tile, where the navigation leads when the libraries do not fit in it by name |
| First run | `/setup`, then `/setup/library`, `/setup/key`, `/setup/encoding`, `/setup/done` | Anyone holding the setup code, while the server has no person | Planned |
| A library | `/library/{id}`, with `type`, `unwatched`, `genre`, `sort`, `order`, and `folder` in a home-videos library | Everyone signed in | Its heading and count built with the shell; the grid planned |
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
- An address that needs someone signed in, opened by a browser that holds no one, goes to sign-in and comes back after it (`next`). One opened by a tab that has chosen no one of several goes to Who's watching first. While the server has no person, every address goes to the first run, and once it has one, the first run's address goes to Home.
- Links among the page's own addresses change the page without loading it again; Back and Forward work. After a change of page, the focus is on the new page's heading, so that a screen reader says where the person is, and the browser's title names the page and the server: "Films · Larkspur · Runnel".
- The server answers every address under `/` that is not a file of the web interface with the page itself, so that an address typed or reloaded opens the right page. It never does so under `/api/`, `/img/` or `/healthz` (`02-architecture.md`, section 9).

## 2. States

Every page tells the truth about what it can and cannot do (`10-clients.md`, section 3, item 6). These states are shared by every page. A page's own states are written with the page.

| State | What the page does |
|---|---|
| The server stops answering | A warning banner at the top of the content: "Lost touch with the server. Trying again every few seconds; what is on screen stays.", with Try now. It asks the server every 5 s, and goes by itself once it answers. Before the page knows the server at all, the same words stand alone. |
| Signed out from elsewhere | A token this browser kept is refused: that person is forgotten here, and the page goes to Sign in with a banner: "This browser was signed out from another device." Cancel goes back to anyone else signed in on the browser. |
| A page for admins only | Opened by someone who is not an admin: "Only admins can see this", and the Server item is not in their navigation. |
| Nothing to show | An empty state with what to do next, at most one button. |
| Loading | A box of the right shape and colour for each image, and no spinner for anything already known. |
| An item without metadata yet | The title from its file's name, a plain tile in place of artwork. |
| A file that is away | Its artwork dimmed, the reason in words, and what needs the file disabled. |

## 3. What it is made of

- **Style variables** (`web/src/styles/tokens.css`), written from the design's tokens (D55): the colour roles in both colourways, the type styles of the web as classes (`t-display` to `t-label-s`), space, radius, the focus ring, sizes of controls, durations, easing and opacities. Lagoon, the light colourway, is the page's when the system is light, and Paper, the dark one, when it is dark; a person's choice in Settings sets `data-theme` on the root and wins. Only the roles are there, not the steps of the teal scale they are drawn from, and nothing of the TV's or of touch.
- **The typeface:** Figtree in weights 400, 500 and 600, which are all the design uses, as WOFF2 files of its Latin and extended Latin subsets, under the SIL Open Font License 1.1 (`web/src/fonts/OFL.txt`). The extended Latin files load only for a character in them. Other scripts fall back to the system's typeface.
- **Brand files,** as the brand's own script makes them, unchanged: the favicon as SVG and ICO, the Apple touch icon, the manifest with its three PNG icons in `web/public/`, which are served at fixed addresses; and in `web/src/brand/` the lockup in both colourways, which sign-in shows at 40 px, the one for the colourway in use.
- **Icons** (`web/src/lib/icons.ts`): the design system's, as data, each the same as the design's own file (checked by its SHA-256 when it was brought in), drawn inline in the colour of the text around them. Only those the pages use are there. A library's icon says its kind: films and shows have their own; a mixed library has the libraries icon, and a home-videos library the folder icon, which the design does not draw for a library.
- **Components** (`web/src/components/`) are built from the design system's: sizes and states from it, written as each page needs them. So far: the button (primary, tonal, text, danger; disabled; busy with a ring and what is happening), the outlined text field (its label in the border; focused, in error with what is wrong under it, disabled), the icon, the avatar (a person's initial on their colour, the same on every device), the banner (warning or error, with at most one action), the empty state (the one-colour mark, a title, a sentence, at most one action), a library's tile, the person menu, and the shell.

## 4. The shell

Every page of someone signed in sits in it.

- **From 600 px wide:** the navigation rail on the left, 96 px: the simple icon; Home; each library by name, with its kind's icon, at most five and fewer in a short window, or else one Libraries item; and at the bottom the person's avatar. The current page's item has its indicator filled. The content starts 32 px from the rail from 1240 px wide, 24 px below that.
- **Under 600 px:** a top bar with the simple icon and the avatar, the content 16 px from the edges, and a bottom bar of Home and Libraries.
- **The avatar's menu:** the person's name, Switch person (with two or more people on the browser), Add person, Sign out. With the keyboard: Enter opens it with the focus on its first item, the arrows, Home and End move, Escape closes it and puts the focus back on the avatar.
- **The keyboard:** "Skip to content" is the first thing Tab reaches. Every control is reached with Tab and works with Enter.
- Settings, the administration pages, My list and Search join the navigation in the pull requests that build them.

## 5. The pages

### Sign in

A browser that holds no one sees it, and so does a person added to a browser that holds others (`?add=1`).

- A column 400 px wide, centred, outlined: the lockup, "Sign in to" and the server's name as the page's one heading, Name and Password, Sign in as the one primary button across the column, and under it "Forgotten your password? An admin can set a new one." Under 600 px the column takes the width and loses its outline.
- Signing in sends the name, the password and this browser as a device: its id, made once and kept (`02-architecture.md`, section 10), a name read from the browser, such as "Firefox on Linux", and `runnel-web/` with the server's version (`04-api.md`, section 3.2).
- With the keyboard alone: Tab goes Name, Password, Sign in, and Enter in either field signs in.

| State | What the page shows |
|---|---|
| Busy | The button says "Signing in…" with a ring, and takes no second press. |
| Wrong name or password | The password field in error, "Wrong name or password" under it, and the focus back in it. |
| Too many tries | A banner: "Too many tries. Wait a minute and try again." |
| The server cannot be reached | A banner that says so. |
| Signed out from elsewhere | A banner: "This browser was signed out from another device." |
| Others signed in on this browser | Cancel, under Sign in, goes back to them. |

Signing in goes on to the address the person came from, or to Home.

### Who's watching

Opened when the browser holds two or more people and this tab has not chosen one (DS1). The lockup at the top left; "Who's watching?"; a row of people, each a 120 px avatar with the name under it; then Add person; and under them "Each person signs out from their own menu." Choosing one goes on to the address the tab was opened at. Which person a tab shows is the tab's own: another tab asks again.

### Home

So far its last row: Libraries, one tile each, 300 × 72 px on `surface-1`, with the kind's icon, the name, how much it holds ("103 films", "13 series", "1 video", "253 titles" for a mixed library), and a chevron. With no library: "There are no libraries yet", and for an admin "Add a folder of films or shows as a library."

### Pages for admins, nothing at an address

- An address under `/server/` opened by someone who is not an admin: "Only admins can see this", "Ask the person who runs Larkspur." The administration pages come later in the stage.
- An address no page has: "Nothing at this address", "It may have been removed, or the address is not quite right.", Go to Home.
