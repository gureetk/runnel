# The web interface

The web interface is the server's own page: setup, administration and browsing in any browser, from a 360-pixel phone to a large monitor, with a pointer, touch or a keyboard alone. The server serves it from inside its binary at `/`, and it talks to the same API as every other client (`04-api.md`). It has no player until stage 7: a page's main action is there, and plays nothing yet.

It is built with Svelte and TypeScript and bundled with Vite (D41). It works on a plain-HTTP address (D45). The design it is built from, the design system and the drawings of every page, is kept outside the repository (D55). This document says what the web interface does, as built: each pull request that builds a page writes that page here, with what the design does not draw.

**Begun on 29 November 2026,** before any page is built. Section 1 lists the pages planned for stage 5 and where each one stands.

## 1. Pages and their addresses

Every page has its own address, so that Back, reload and links work. An address carries ids, never names: a library or a person can be renamed, and an id stays the same for the life of a server's database (`04-api.md`, section 1). Filters, a sort, a chosen season or folder, and a search are in the query, so that they too survive a reload.

| Page | Address | Who | State |
|---|---|---|---|
| Home | `/` | Everyone signed in | Planned |
| Sign in | `/sign-in` | Anyone | Planned |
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

## 3. The pages

Written as each page is built.
