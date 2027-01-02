# The web interface

The web interface is the server's own page: setup, administration and browsing in any browser, from a 360-pixel phone to a large monitor, with a pointer, touch or a keyboard alone. The server serves it from inside its binary at `/`, and it talks to the same API as every other client (`04-api.md`). Since stage 7 it also plays films, episodes and home videos (section 5, The player).

It is built with Svelte and TypeScript and bundled with Vite (D41). It works on a plain-HTTP address (D45). The design it is built from, the design system and the drawings of every page, is kept outside the repository (D55). This document says what the web interface does, as built: each pull request that builds a page writes that page here, with what the design does not draw.

**Begun on 29 November 2026.** Section 1 lists the pages planned for stage 5 and where each one stands. The spike built the first one, sign in, and measured the first load (`02-architecture.md`, section 9.1).

## 1. Pages and their addresses

Every page has its own address, so that Back, reload and links work. An address carries ids, never names: a library or a person can be renamed, and an id stays the same for the life of a server's database (`04-api.md`, section 1). Filters, a sort, a chosen season or folder, and a search are in the query, so that they too survive a reload.

| Page | Address | Who | State |
|---|---|---|---|
| Home | `/` | Everyone signed in | Built |
| One of Home's rows in full | `/home/continue`, `/home/next-up`, `/home/recent` | Everyone signed in | Built |
| Sign in | `/sign-in`, with `next` (the address to go back to) and `add` (another person) | Anyone | Built |
| Who's watching | `/who`, with `next` | A browser that holds two or more people | Built |
| Libraries | `/libraries` | Everyone signed in | Built: every library as a tile, where the navigation leads when the libraries do not fit in it by name |
| First run | `/setup`, then `/setup/library`, `/setup/key`, `/setup/encoding`, `/setup/done` | `/setup`: anyone holding the setup code, while the server has no person; the later steps: admins | Built |
| A library | `/library/{id}`, with `type`, `unwatched`, `genre`, `sort`, `order`, and `folder` in a home-videos library | Everyone signed in | Built |
| A film, a series, a collection, a home video | `/item/{id}`; a series with `season` | Everyone signed in | Built |
| A person | `/person/{id}` | Everyone signed in | Built |
| Search | `/search`, with `q` | Everyone signed in | Built |
| A genre | `/genre/{name}` | Everyone signed in | Built |
| My list | `/my-list`, with `type` and `sort` | Everyone signed in | Built |
| The player | `/play/{id}`, with `file` (a version) and `from=start` | Everyone signed in | Built: outside the shell (stage 7) |
| Settings | `/settings`, `/settings/account`, `/settings/languages`, `/settings/subtitles`, `/settings/playback`, `/settings/appearance`, `/settings/about` | Everyone signed in | Built |
| Let a device sign in | `/settings/pair`, with `code` | Everyone signed in | Built |
| Approve a pairing code | `/pair`, with `code` | Anyone; approving needs a sign-in | Built: outside the shell; a browser that holds no one signs in on this address |
| Overview | `/server` | Admins | Built |
| Libraries | `/server/libraries` | Admins | Built |
| How names were read | `/server/libraries/{id}/names`, with `show` | Admins | Built |
| People and devices | `/server/people` | Admins | Built |
| Review and match | `/server/review`, with `state`; one item `/server/review/{id}` | Admins | Built |
| Import from Jellyfin | `/server/import` | Admins | Built |
| Playback | `/server/playback` | Admins | Built |
| About | `/server/about` | Admins | Built |

- A season or an episode has no page of its own (D30). Its address is its series' page with the season chosen; `/item/{id}` with a season's or an episode's id goes there, leaving no step in the history.
- An address that no page has shows "Nothing at this address", inside the shell, with a way back to Home.
- An address that needs someone signed in, opened by a browser that holds no one, goes to sign-in and comes back after it (`next`). One opened by a tab that has chosen no one of several goes to Who's watching first. `/pair` is the one exception: a browser that holds no one signs in on `/pair` itself and stays there. While the server has no person, every address goes to the first run's first step, `/setup`. Once it has one, `/setup` goes to Home, and the first run's later steps are pages for admins, which an admin may open again.
- Links among the page's own addresses change the page without loading it again; Back and Forward work, and return to where the page was scrolled, once it has fetched what it shows, with the focus on the link that was followed from there where it is on screen. After a change of page, the focus is otherwise on the new page's heading, so that a screen reader says where the person is (where a page moves the focus itself, as Review and match does when it chooses the next item, it stays where the page put it), and the browser's title names the page and the server: "Films · Larkspur · Runnel".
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

- **Style variables** (`web/src/styles/tokens.css`), written from the design's tokens (D55): the colour roles in both colourways, the type styles of the web as classes (`t-display` to `t-label-s`), space, radius, the focus ring, sizes of controls, durations, easing and opacities. Lagoon, the light colourway, is the page's when the system is light, and Paper, the dark one, when it is dark; a choice in Settings, Appearance, sets `data-theme` on the root and wins. It is kept in the browser (`runnel.theme` in its local storage), for everyone signed in on it, and set before the first page is drawn. Only the roles are there, not the steps of the teal scale they are drawn from, and nothing of the TV's or of touch.
- **The typeface:** Figtree in weights 400, 500 and 600, which are all the design uses, as WOFF2 files of its Latin and extended Latin subsets, under the SIL Open Font License 1.1 (`web/src/fonts/OFL.txt`). The extended Latin files load only for a character in them. Other scripts fall back to the system's typeface.
- **Brand files,** as the brand's own script makes them, unchanged: the favicon as SVG and ICO, the Apple touch icon, the manifest with its three PNG icons in `web/public/`, which are served at fixed addresses; and in `web/src/brand/` the lockup in both colourways, which sign-in shows at 40 px, the one for the colourway in use.
- **Icons** (`web/src/lib/icons.ts`): the design system's, as data, each the same as the design's own file (checked by its SHA-256 when it was brought in), drawn inline in the colour of the text around them. Only those the pages use are there. The play glyph on a main action is not a stroke icon: it is the brand's island, filled, from the simple icon's own path. A library's icon says its kind: films and shows have their own; a mixed library has the libraries icon, and a home-videos library the folder icon, which the design does not draw for a library. The shuffle icon (`shuffle`) was drawn for Home's random picks and is not from the design's files.
- **Components** (`web/src/components/`) are built from the design system's: sizes and states from it, written as each page needs them. So far: the button (primary, tonal, text, danger; disabled; busy with a ring and what is happening), the round icon button (standard, tonal or image, its label for screen readers and as a tooltip), the outlined text field (its label in the border; focused, in error with what is wrong under it, disabled), the icon, the avatar (a person's initial on their colour, the same on every device), the banner (warning or error, with at most one action), the empty state (the one-colour mark, a title, a sentence, at most one action), filter chips for one choice of a few (a radio group to the keyboard), the switch (a whole row that turns it, with a line under its label), the data table (on `surface-1`; under 600 px each row a block, each cell with its column's name), the status pill, the progress bar, a row that opens a page, a tile that opens a library or a folder of home videos, the folder browser, what a library holds, the person menu, the shell, and the first run's frame with its steps. For settings: a block of rows under a heading with a note, a row with a value or a button at its end, and a row that opens a menu of one choice. For pairing: the code's six boxes, below. For browsing: the card (poster or wide, below), Home's row of random picks with its large card, the row, the search field, a filter chip that is on or off, a filter chip with a menu of one choice, and the letter column. For items: the backdrop with Back on it, the info chips, File details, the person card (a 3:4 photo, or the person icon on `surface-3`, the name and the character or job), the episode item, the dialog, the menu and the snackbar, below.
- **The dialog** is the browser's own modal dialog (`<dialog>` opened with `showModal()`): 480 px, File details and a library's 560, on `surface-3` over the scrim, its title, what it asks or shows, and its actions at the foot, Cancel before the action. A body taller than the window scrolls between the title and the actions. The page behind it cannot be reached; Escape closes it, and the focus goes back to what opened it.
- **The menu** opens at a point, on its first item: the arrows, Home and End move; Enter chooses; Escape and Tab close it, and Escape puts the focus back where it was. An action that cannot be taken now, such as Play while the file is away, is in it and says so to a screen reader (`aria-disabled`).
- **The snackbar** says what an action did, at the foot of the page in the middle (above the bottom bar under 600 px), on `inverse`, with at most one action, such as Undo. It stays 4 s, and longer while the pointer or the focus is on it; a screen reader reads it as it appears (`role="status"`). It goes when the person at the browser changes, since what it says, and its Undo, are about the one who was there; a mark whose answer comes after that says nothing.
- **A card's menu:** a right click on a card, or the Menu key or Shift+F10 while it has the focus, opens a menu of what can be done with the item without opening it: Resume or Play and Play from the beginning (disabled while the file is away), Mark as played or unplayed, Add to My list or Remove from My list, File details, and on an episode Go to series. On a series or a collection, Mark as played asks first. A mark from a menu shows at once on every card of the item on the page.
- **Cards.** A card is a link to its item's page, or in Continue watching and Next up to the player, named for a screen reader by its title and its second line, with "Resume" or "Play" before it where it plays, and "played" or "its file is away" where that is so. Its picture is in a box of its shape (2:3 for a poster, 16:9 for a wide card) in its placeholder colour until it loads, lazily, from `GET /img` at the narrowest stored width the browser needs (`srcset`). Without a picture the box shows the title on `surface-3`. On the picture: the played mark (a check), or on a series in Recently added how many episodes are new ("2 new"); the folder-away mark instead of either when the item is away; and a progress bar while it is started. An item is away when its card says so or its library folder is away (`04-api.md`, section 4.1); its picture is then dimmed. A home video has a frame and no poster: in a poster box the frame is shown whole, on its placeholder colour. Hovering dims the picture.
- **The second line of a card** says what the row or grid needs: in Continue watching where it is and what is left ("S1 E5 · 16 min left", "Film · 1 h 11 min left"); in Next up the episode ("S1 E3 · The Second Frost", or "S1 · The Lighthouse" for an episode without a number, A5); in Recently added the year, or for a series "2 new episodes"; in a grid the year, a series' seasons ("2 seasons"), a home video's date ("12 March 2019"); in search and in a mixed library its kind first ("Film · 2014", "Series · 2 seasons"). An episode's card is titled with its series and opens the series' page with its season chosen (D30).
- **Rows and grids to the keyboard.** In a row the left and right arrows move from card to card, and Home and End to its ends; in a grid the four arrows move by where the cards are drawn. Tab still reaches every card. A row scrolls sideways; with a pointer, round buttons at its ends scroll it a screen at a time.
- **The API client** (`web/src/lib/api.ts`) sends every call to the server that served the page, under `/api/v1`, with the page's own name and version in `X-Runnel-Client`: `runnel-web/` and the server's version, as `GET /server` gave it when the page started, and `(web)` (`04-api.md`, section 1). The server serves the page, so the two are one version, and a tab left open across an upgrade goes on sending the version it started with. Until `GET /server` has answered the version is not known, and no header is sent. A call refused with `client_too_old` is an error like any other, shown as the page shows an error; a banner that asks for a reload is not built. The types of the answers are written by hand, in `api.ts` and `admin.ts`, and a test holds every name in them to one that `04-api.md` gives (`fields.test.ts`), so that a name the server does not send cannot slip in.

## 4. The shell

Every page of someone signed in sits in it, but the player.

- **From 600 px wide:** the navigation rail on the left, 96 px: the simple icon; Home; each library by name, with its kind's icon, at most five and fewer in a short window, or else one Libraries item; and at the bottom Settings and the person's avatar. The current page's item has its indicator filled. The content starts 32 px from the rail from 1240 px wide, 24 px below that.
- **Under 600 px:** a top bar with the simple icon, Settings as a round button, and the avatar, the content 16 px from the edges, and a bottom bar of Home, Libraries, My list and Search. The bottom bar is fixed over the foot of the window, so the page scrolls what the keyboard moves to above it, not behind it (`scroll-padding-bottom`).
- **The avatar's menu:** the person's name, Switch person (with two or more people on the browser), Add person, Sign out. With the keyboard: Enter opens it with the focus on its first item, the arrows, Home and End move, Escape closes it and puts the focus back on the avatar.
- **The keyboard:** "Skip to content" is the first thing Tab reaches. Every control is reached with Tab and works with Enter.
- **Search** is in the rail after the libraries, and in the bottom bar after Libraries. The `/` key, pressed anywhere but in a field, puts the focus in the page's own search field when it has one (Home, a library), and otherwise opens Search.
- **My list** is in the rail after the libraries, before Search, and in the bottom bar before Search. The rest of the rail takes 552 px of the window's height, and each library by name 64 px more: five need a window 872 px tall.
- **Server,** for admins only: in the rail after Settings, above the avatar, and under 600 px a round button after Settings in the top bar. It opens Overview. An admin's rail has 64 px less for libraries by name.
- **The administration pages** sit in a frame of their own inside the shell: a second list beside the rail, 256 px on `surface-1`, with the server's name, "Runnel 0.1.0 · up 6 days", and the pages, the current one marked, Review and match with how many wait as a badge; under 900 px a menu chip at the top of the content, "Server page", in its place. The list gains each page in the pull request that builds it. The frame and its pages are a script of their own, fetched when an address under `/server` is first opened, not with the first load (`02-architecture.md`, section 9.1); if it cannot be fetched, a banner says so with Try again.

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
| Too many tries | A banner: "Too many tries. Wait a minute and try again." With more than a minute to wait, as when a name was tried too often from many addresses (`04-api.md`, section 3.2), it says how many: "Wait 10 minutes". |
| The server cannot be reached | A banner that says so. |
| Signed out from elsewhere | A banner: "This browser was signed out from another device." |
| Others signed in on this browser | Cancel, under Sign in, goes back to them. |

Signing in goes on to the address the person came from, or to Home.

### First run

The whole screen, before anyone exists: the lockup at the top left, the steps on the left (Make the first person, Add a library, Metadata key, Check encoding, Done), 240 px, and the step on the right, 720 px from 112 px beside them. Under 960 px the steps are a line above the step; under 600 px they are numbers, and only the current step is named. A step that is done has a check in its circle; the current one is filled. Before the first person exists no other step can be opened; after, every step but the first can be, from the steps or by its address, and the first cannot be opened again. "Skip to content" is the first thing Tab reaches, as in the shell. The browser's title names the step.

**1. Make the first person** (`/setup`). "Welcome to Runnel", one sentence, then Setup code (with "From the server's log when it first started. The command runnel setup-code prints it again." under it), Name, Password ("At least 10 characters."), Password again, and Continue. The code is taken in either case, with or without its dash (`04-api.md`, section 3.4). The person made is an admin, and the browser is signed in as them, as a sign-in would sign it in.

| State | What the page shows |
|---|---|
| A field left empty, a short password, two passwords that differ | What is wrong under the field, the first such field focused, nothing sent |
| A wrong code | "That is not this server's setup code." under the code |
| Too many tries | A banner: "Too many tries. Wait a minute and try again." |
| Someone made the first person meanwhile | A banner, "Someone has made this server's first person already.", with Sign in |
| Busy | "Making the first person…" with a ring |

**2. Add a library** (`/setup/library`). One sentence on what a library is, the name, what it holds, the folder browser, and "Add library and continue" with "Skip for now".

- **What it holds** (A1, which the design does not draw): four chips, Films, Shows, Mixed and Home videos, with one line under them on what the chosen one means: "Each film is a folder of its own, or a file.", "Each folder is a series, with its seasons.", "Each folder is read as a film or a series.", "Every video is its own item. Nothing is looked up." Films, Shows and Mixed have a switch, "Match as anime"; Home videos have none, since a home-videos library matches nothing and the server takes the default profile only (`04-api.md`, section 8.2). For Films the profile looks each film up among the anime files' film entries before any search (`06-library-and-metadata.md`, section 6.5). The switch's line says how it is matched, "Each film" for Films and "Each folder" for the others: "through the anime lists first, then by TMDB" when an admin has agreed to the anime files, and otherwise that the lists are off and TMDB matches alone until an admin turns them on in About (D54), or below while the notice is shown. Turning the switch on does not turn the files on by itself: when they are off, a notice under the switch says that anime matching is not fully on yet, lists each file's name, project source and licence (shared with About), and offers a "Download the anime files" button as the admin's agreement. Turning them on there says they are being downloaded, keeps keyboard focus inside the form or dialog, and updates the page without a reload; leaving them off, or a failed request (shown in the notice), still lets the library be saved as anime.
- **The name** follows the kind until it is typed: Films, Shows, Films and shows, Home videos.
- **The folder browser:** the folder shown, with a button up, and the folders in it, each with what it holds ("103 files and folders", "Empty", or that the server cannot read it, which cannot be chosen), at most 500 and a line that says so. A click chooses a folder; a double click or its chevron goes in. To the keyboard it is a list: the arrows choose, passing over the folders that cannot be read, Enter or the right arrow goes in, the left arrow or Backspace goes up, and going up chooses the folder just left. Under the browser, "The folder:" names the one that will be added: the chosen one, or else the one shown.
- A name taken already is the name's error. A folder that is, holds or lies inside one that a library scans is a banner. After a library is added, coming back to this step lists the libraries there are, and offers "Add it and continue" and "Continue".

**3. Metadata key** (`/setup/key`). One sentence on what the key is for and where to get one, the field, and Continue with "Skip: show titles from file names". The field takes TMDB's API key or its API read access token (A8). The key is checked as soon as it is entered: when the field is left, on Enter, on a paste, and on Continue. It is sent to the server once, kept there only if TMDB takes it, and never kept in the browser.

| State | What the page shows |
|---|---|
| Checking | "Checking it with TMDB…" with a ring |
| TMDB takes it | "The key works." with a check, in `primary`, and the key as set |
| TMDB refuses it | "TMDB didn't accept this key." under the field; the same key is not sent again |
| TMDB cannot be reached | "TMDB could not be reached. Try again." under the field |
| A key is set | "Ends in c41f · checked today" (or "A key is set", for a key too short to show its end), with Change and Remove; "TMDB refused it when asked today" in `error` when the last request with it was refused |
| Set by the server's environment | The same line, and "Set by the server's environment.", with no field |

**4. Check encoding** (`/setup/encoding`). One sentence on re-encoding, then a table of what the server found it can encode: a row for each of the twelve targets it can make (`05-playback.md`, section 8), named by codec and bit depth ("HEVC, 10-bit", "H.264", "VP9, 8-bit", "AV1, 10-bit"; D77), with how (hardware with its interface, or software) and a pill, "Works" or "Not available" with the server's reason under it. "Checked today at 10:42." under the table, then Continue and "Check again". The design draws an AV1 row; the server now makes AV1 and VP9 as well, and the page lists every row the server gives, so the table is twelve rows long on a server that has none of the GPU encoders. When nothing works, a banner says devices then play only what they decode as it is. While a transcode runs, Check again says to try once it has finished.

**5. Done** (`/setup/done`). "Runnel is ready", and for each library where its scan is, asked for every 2 s while one runs: "Films is being scanned: 214 of 1,284 files read so far. Everything found can be browsed straight away; details and artwork follow.", with a bar, then "Films is scanned: it holds 103 films." The design says "watched" where the page says "holds". A step skipped is listed under "Still to do", as a row that opens it. Under "Next", the design's next steps as rows: Let a device sign in (`/settings/pair`), Import from Jellyfin (`/server/import`) and Add a person (`/server/people`). "Open Runnel" goes to Home.

### Who's watching

Opened when the browser holds two or more people and this tab has not chosen one (DS1). The lockup at the top left; "Who's watching?"; a row of people, each a 120 px avatar with the name under it; then Add person; and under them "Each person signs out from their own menu." Choosing one goes on to the address the tab was opened at. Which person a tab shows is the tab's own: another tab asks again. A tab whose person has been signed out, here or from elsewhere, does not go over to another by itself: it asks, even with one person left.

### Home

"Home" with the search field, 320 px, on the right; typing in it opens Search with what was typed, the focus still in the field. Then, from `GET /home/pick` and `GET /home`:

- **The random picks:** a row of up to three large cards, each a film or series that the server picked for the signed-in person today (D103, D127). The row is named "Random picks" for a screen reader and has no heading. A card is 16:9 at every width, with `var(--radius-m)` corners: the backdrop (`object-fit: cover` on its placeholder colour, loaded at once and not lazily), a shade that darkens towards the foot, and over it, 20 px from the sides and 18 px from the bottom, the kind with at most two genres ("Film · Adventure, Drama", "Series · Drama"; `t-body-m`, `--on-image-2`), the title (`t-title-l`), each on one line with an ellipsis, and from 1280 px up two lines of the overview. The stops of the shade are measured from the foot, so that they stay with the lines of text whatever the card's height, and the text can be read on white artwork. The whole card is one link, to the item's page. From 900 px there are three equal columns, 20 px apart, and with one or two cards still three, so that a card does not grow; from 600 to 899 px two columns, the third card below. Under 600 px see the end of this list.
- **Shuffle** ("Show another three", `IconButton` with `variant="image"`) is one round button for the row, 12 px from its top and right and outside every link; it is hidden when `count` is 3 or less. It asks for the next three, keeps the keyboard focus on itself, and announces the new titles politely.
- **Which picks.** The page asks `GET /home/pick` for `skip`, `skip + 1` and `skip + 2` together and draws the answers in that order, an item that comes twice only once: one or two eligible titles give one or two cards. Shuffle adds 3 to `skip`. The three are replaced together, when all three answers are there; if one fails, what is on screen stays. Answers of different days are asked for again from 0. `skip` is kept in memory while the tab is open, so going to an item and back shows the same three; a reload or a new `day` starts at 0, and switching person clears the picks and `skip` at once. With nothing eligible, or when the first load fails, there is no row, and the rows below start under the heading without moving down after they appear.
- **Continue watching** and **Next up**, wide cards 300 px; **Recently added** and **My list**, posters 150 px; each row's heading with "See all" at its end, which opens the row in full as a grid (`/home/continue`, `/home/next-up`, `/home/recent`, up to 200 items). My list's opens My list.
- **Libraries:** one tile each, 300 × 72 px on `surface-1`, with the kind's icon, the name, how much it holds ("103 films", "13 series", "1 video", "253 titles" for a mixed library), and a chevron.
- A row with nothing in it is left out. With no library: for an admin, "There are no libraries yet" and "Add a folder of films or shows as a library."; for someone who is not an admin, "No libraries have been shared with you yet" (the same on `/libraries`).
- Home asks again (both `GET /home` and `GET /home/pick`) when the browser tab comes back into view.
- A card opens its item's page, except in Continue watching and Next up, where it plays at once, from where the person was. Its menu has the rest, and a card whose file is away opens the page.
- Under 600 px: the random picks are one row that scrolls sideways and snaps to a card, 12 px apart, each 88% of the width, so that the next one shows at the edge; Shuffle is 44 px, on the first card (`right: calc(12% + 12px)`), and stays there while the cards scroll under it; a card that the keyboard moves to is scrolled in whole; wide cards are 240 px, posters 110 px; the search field is not on the page (Search is in the bottom bar).

A card's menu (section 3) has the actions of its item's page.

### A library

`/library/{id}`: the name with its count beside it ("1,284"; for a mixed library "212 films · 41 series", A2) and the search field on the right; a line of filter chips; then every item as a grid of posters, `minmax(140px, 1fr)` with gaps of 28 × 20 px, and three columns under 600 px, where the chips are one line that scrolls sideways and the search field is left to the bottom bar.

- **Filters**, each kept in the address: for a mixed library "All, Films, Series" (A2); Unwatched; Genre, a menu of the library's genres (`GET /genres?library=`), when it has any; Sort, a menu: Title A to Z (the default) or Z to A, Date added newest or oldest first, Release date newest or oldest first, Rating highest first. A chip that holds a choice is filled.
- **The grid** is as long as the list from the start: the first 100 items come with the page, and a place not loaded yet is a box of the right shape on `surface-2`. A box near the screen asks for its page of 100 (`GET /items` with `offset`), so a jump to any place loads only that place.
- **The letter column**, while the grid is sorted by title A to Z: `#` and A to Z, and `…` for titles in other scripts when there are any, from `GET /items/letters` with the same filters (`04-api.md`, section 4.3). A letter without titles is dimmed and cannot be chosen; the letter of the first line on screen is filled. Choosing a letter scrolls to its first title and puts the focus on it. To the keyboard the column is one stop: Up and Down move, Enter jumps.
- A card's second line is the year, a series' seasons, or in a mixed library with both kinds its kind first.

| State | What the page shows |
|---|---|
| The library is empty | "This library is empty", "Nothing has been found in its folders yet.", and for an admin, "Open Libraries" |
| Filters match nothing | "Nothing unwatched in Films" (Unwatched alone) or "Nothing in Films matches these filters", and "Show everything" |
| The list could not be loaded | An error banner with Try again |
| No such library | Nothing at this address |

### A home-videos library

A library of home videos is browsed by folder (A3; D49), from `GET /items/folders` and `GET /items` with `folder` (`04-api.md`, section 4.3); the top is asked for as `folder=/`, since the interface leaves an empty value out of a query, and that would be the whole library. The folder is in the address, `/library/{id}?folder=2019/Summer`, so Back, a reload and a link come back to it. Going into a folder or up is going to another page: the focus goes to its heading, and the browser's title names the folder, then the library ("Summer · Home videos").

- **The path** as a line of links above the heading: the library's name, then each folder down to this one ("Home videos › 2019 › Summer"), the last not a link. The heading is the folder's name, or the library's at the top, with how many videos are directly in it.
- **Chips:** Unwatched, and Sort, a menu of Date newest first (the default), Date oldest first, and Title. No Genre, and no letter column. Both are kept in the address with the folder, and a folder opened from a tile keeps them.
- **Folders:** the folders in this one as tiles, the same as Home's libraries, each with the folder icon, its name and how many videos it holds at any depth ("4 videos").
- **Videos:** the videos directly in this folder as a grid of wide cards, `minmax(240px, 1fr)`, each with its frame, its title, its date and length ("12 March 2019 · 2 min"), the played mark and its progress. The grid is as long as the list from the start, as a library's.

| State | What the page shows |
|---|---|
| The library holds nothing | "This library is empty", as for any library |
| Unwatched, and nothing unwatched in a folder without folders | "Nothing unwatched in Summer", and "Show everything" |
| Unwatched, and nothing unwatched directly in a folder with folders | The folders, and "Nothing unwatched directly in 2019." with a link to show everything |
| A folder that holds no video at any depth, such as one a scan has removed | Nothing at this address |
| The folder could not be loaded | A warning banner with Try again |

### Search

`/search`, with `q`. The search field, 640 px, has the focus on arrival. What is typed goes into the address and, a fifth of a second after the last key, to `GET /search`; the results replace the page's below the field, in the order the server ranks them, under "Results" and their count, as a grid of posters whose second line is the kind first ("Series · 2 seasons", "Film · 2014", "Video · 12 March 2019"). Under them: "Matches any part of a title, its original title and its other titles. Up and down move between the field and the results." Down from the field goes to the first result; Up from the first line of results goes back to the field.

- **Nothing typed:** "Browse by genre", every genre as a tile in four columns (two under 900 px), 72 px tall on `surface-1`, with its count. A genre that one library holds opens that library with the genre chosen; one that several hold opens its own page.
- **No results:** "Nothing matches “xqz”", "Try fewer letters, or another part of the title."
- The page's heading, "Search", is for screen readers; the field is what the page shows first.

### A genre

`/genre/{name}`: the genre as the heading, then for each library that holds it a row of its first 20 titles, whose "See all" opens that library with the genre chosen.

### An item's page

`/item/{id}` is a film's, a series', a collection's or a home video's page, from `GET /items/{id}` (`04-api.md`, sections 2.2 and 2.3). It draws at once from what the tab has: a detail fetched before in this tab (the last 40 are kept, for the person who fetched them), or else the card that was opened, which has the title, the artwork, the overview, the genres, the rating and the progress. The facts of the file and the credits come with the detail: until then the row of info chips keeps its height and is empty, and Cast and crew is not drawn, so nothing else moves when they arrive (D36). The page asks again after every mark, so that a series' counts and what plays next stay true. The browser's title is the item's.

The main action plays (The player, below), and is disabled while the file is away. As the page opens, it asks the server to get the playback ready (`prepare` with `extract`, `04-api.md`, section 7.5) and fetches the fonts of the subtitle track Play would show (D67), so that they are there when the picture is. When the file that Play would start has no subtitles but pictures, the line under the actions says "Its subtitles are pictures, which can't be shown in a browser." (D40).

**A film.** The backdrop across the content, 540 px tall, faded into the page downwards and to the left, with Back on it at the top left. From 300 px down, in a column 760 px wide: the title; the year, the runtime, the certificate and the rating with a star; the info chips; the actions; the overview. Beside it, from 1100 px wide (under it otherwise), a short list: Genres, Director or Directors, Writer or Writers, Original title where it differs, Added.

- **The main action** says what it would do: "Play", or "Resume · 1 h 11 min left" for a film that is started, with Play from the beginning beside it. Then My list (a toggle, "Add to My list", on: "On My list") and Mark as played (a toggle).
- **The info chips** are one button, named "File details: 1080p, H.264, SDR, 5.1, Subtitles, 2 versions" for a screen reader: the main version's picture, codec, range, the default audio track's channels, Subtitles when there are any, and the number of versions when there are several. It opens File details.
- **File details**, a dialog 560 px: with several versions, a radio list of them first, each with its label (or "Version 2") and its picture, length and parts, which chooses the version the sections below describe; then Video (resolution, codec with profile and bit depth, range with what stands behind it, "Dolby Vision, profile 8.1 · PQ" or "HDR10+ · PQ", frame rate), Audio and Subtitles (one line a track: language, title, codec, channels, Forced, SDH, Default, "Beside the file" for a file next to the video), and File (container, size, duration, bit rate, chapters). A version in parts is described by its first part, and says so. While the file is away, a warning banner says "The disk holding this file is away." above the facts.
- **Below:** Cast and crew, a row of person cards 120 px: the cast in billing order, then those who directed, then those who wrote, each with the character (and on a series how many episodes) or the job. Then the film's collection, when the library shows one (D33): a row of its films in order, each with its place and year ("1 · 2019"), and "See all", which opens the collection's page.
- **The file is away** (the item's card or its library folder says so): the backdrop at 40%, the main action "Not available", and the line under the actions in `warn`: "The disk holding this file is away."
- **No details yet** (a film or a series without artwork whose match is not made): no backdrop; a plain tile 200 × 300 beside the title from its file's name, the actions, and for an admin "Match it", which opens Review and match on this item (`/server/review/{id}`). An item that was left unmatched is not on that list, so "Match it" first forgets that choice (`04-api.md`, section 8.4), which puts it back.
- **Change match,** for an admin, after the other actions of a film or a series that is matched: it opens the match dialog of Review and match here, on the match the item has (`GET /admin/items/{id}/match`). The dialog says what it is matched to now, and for a series how its files are numbered and with what offsets, with the preview. Change finds another title in the dialog: the search, the candidates and Match by TMDB id, with "Matched now" on the one it has, and Back. Save is the one button that writes. Saved as it was, nothing changes, and the snackbar says "Nothing was changed"; over a match that Runnel made itself, the dialog says so, and that it is kept by folder once it is changed. After a change the page asks again a few times over half a minute, as the folder is built and the details are fetched in the background. Until the page knows the match, the button is there and waits, so that nothing moves (D36). An item without a match that has pictures of its own beside its file has "Match it" in the same place.
- With several versions, a button beside the main action, "Play another version", opens a menu of them, each with its picture, length and parts.
- Where it differs from the design: the design system's text orders the chips picture, range, codec; its drawings, and this page, picture, codec, range.

**A home video (A4).** Its frame at the left as a 16:9 picture at most 780 px wide, not across the page, with Back above it; beside it from 1100 px wide (under it otherwise): the title, the date it was recorded and the runtime, the info chips, the actions and the line under them. No overview, cast, genres or Match it.

**A series.** The top as a film's: the year, the seasons, the certificate and the rating; the info chips of the episode the main action would play, which open its File details; the main action ("Resume S1 E5 · 16 min left", "Play S1 E6", "Play from start" when every episode is played, those without a number (D51) not counted; "S1" for an episode without a number, A5), My list, Mark the series as played (a toggle that asks first) and Play from the first episode; the facts: Genres, Created by, Seasons ("2 · 24 episodes"), Unwatched.

- **The seasons:** a chip for each, in order with the specials last, as one choice of several (a radio group to the keyboard); a season not chosen says what is left in it ("Season 2 · 3 unwatched") when it is started and not finished. The season chosen is in the address (`?season=2`), and a reload keeps it; without one, the season of the episode the main action would play. A series of one season has its name as a heading instead. On the right, "Mark season 1 as played", or "as unplayed" when every episode of it is played, which asks first.
- **The episodes** of the season, from `GET /items?parent={season id}`: each with its frame 240 px wide and the played mark or its progress; "5. The Quiet Morning", or its title alone for an episode without a number (A5); its length, its date and what is left ("24 min · 12 Apr 2021 · 16 min left"); two lines of its overview; and at its end the played toggle and More. More is a menu: Play from the beginning, File details, and Mark earlier episodes as played, one request for every episode before it in the season that is not played (`PUT /items/played`). An episode has no page of its own (D30): pressing it anywhere but those two buttons plays it, from where the person was.
- Then Cast and crew, as on a film's page, with each person's episodes.
- Under 600 px an episode's frame is 128 px and its overview is left out.

**A collection.** Its backdrop, 440 px tall; "Collection" with its icon above the title; how many films, the years from first to last and how many are in progress ("2 films · 2019–2023 · 1 in progress"); the main action ("Resume Paper Comets": the first film in order not played, `04-api.md`, section 2.3) and Mark the collection as played, which asks first; the overview. Then "Films, in order": its films as posters 180 px wide, each with its place and year.

### The player

`/play/{id}`, outside the shell, over the whole window and in the dark colourway. It plays a film, an episode or a home video through the server's two streams for a page (`05-playback.md`, section 13; `04-api.md`, section 7.9), asking for each as it is where the browser says it can decode it, and else re-encoded: the video as H.264 where nothing better is known, at most 1080 lines, the audio as AAC. It starts where the person was, on the version they were on, or with `from=start` at the beginning. It chooses the audio and subtitle tracks by `10-clients.md`, section 3, rule 5, going from the season's choice to the series', the library's default and the general one, each of the two on its own, and reports progress as that section says.

- **The bar** at the bottom: the seek bar, with what is buffered, the chapters as gaps and the time under the pointer; then Play or Pause, Back 10 seconds, Forward 30 seconds, mute and volume, the time, and at the end Audio, Subtitles, Next episode, Playback stats and Full screen. A button is there only where it can do something. The title, and on an episode its number and name, are at the top with Back. Both go after 3 seconds of rest while it plays. On a narrow screen the time has a line of its own and there is no mute button.
- **The keyboard:** Space or K plays and pauses, the left and right arrows skip 10 seconds, up and down change the volume, F is full screen, M mutes, C goes through the subtitles, N plays the next episode, I shows the stats, Escape closes what is open and then leaves.
- **A pointer:** a click plays or pauses, a double click is full screen. **Touch:** a tap shows or hides the controls, two taps at a side skip 10 seconds back or 30 forward.
- **Audio and Subtitles** are menus. An audio track changes without the picture stopping, under "Switching to English 5.1…". On an episode the choice is kept for its season and as the series' choice, or for the specials alone (D110; `04-api.md`, section 7.8), and the line at the foot of the menus says so: "Remembered for season 2 of Harbor Lantern, and for its seasons without a choice of their own." On a film it is not kept. Subtitles has Off, the tracks, and Forced only where a track is forced, which keeps a subtitle language that the file has and otherwise takes that of the audio, and ends with Subtitle appearance. Picture subtitles are not listed, and the menu says why.
- **Plain subtitles** (SubRip, WebVTT) are drawn by the page, in the size and place chosen in Settings, in any script the browser has fonts for. **Styled ones** (ASS) keep their look and are drawn by jassub (D97) with the file's own fonts, loaded when the first one is shown.
- **Seeking** inside what is buffered is at once. Elsewhere the last picture stays while new streams are asked for, and playing goes on from the keyframe at or before the place asked.
- **Up next:** over an episode's last 30 seconds a card names the next one, with Play now and Hide. With Play the next episode on, it says when it starts, and starts by itself at the end. A film of several parts plays them as one.
- **Playback stats:** whether it plays as it is or re-encoded, with the encoder, the resolution, the dropped frames, how long it took to start, and for a copy the file's bit rate.
- **What goes wrong** is said over the picture, with Try again, Back and the error's code: a busy server with who is watching, a disk that is away, a file that is gone, a video that this browser cannot play and the server cannot convert, with the reason where it is in a kind of Dolby Vision that the server cannot map (D117). A stream the browser fails to decode is asked for another way first. A connection that ends early, as a reverse proxy ends one that was not read for a while, is asked for again from where it got to.
- **A browser that wants a press first:** where it refuses to start by itself, the player waits, paused, with its controls showing.
- The system's media controls (a headset's buttons, a lock screen) reach it through `navigator.mediaSession` where the browser has it.

| State | What the page shows |
|---|---|
| Loading | The last picture if there is one, and "Loading…" |
| The buffer runs out | "Buffering…" |
| Nothing to play at this address | "There is nothing to play here." or "This item has no file to play.", with Try again and Back |
| The browser has no Media Source Extensions | "This browser can't play video here", and why |

Tested in a development sandbox on 24 December 2026, in Chrome for Testing 159, Firefox 162 and WebKitGTK 2.52, on generated files (`05-playback.md`, section 13.4). Untested: Safari on a Mac or an iPhone, a phone's own browser and touch, a real network, real files and any hardware decoder.

### A person

`/person/{id}`, from `GET /people/{id}` and `GET /items?person={id}`: Back; the photo, 220 px wide at 3:4 (the person icon on `surface-3` without one); beside its foot the name and what the person is known for with how many titles here credit them ("Acting · 5 titles in this library"). Then "In this library": the titles as a grid of posters, newest first, each with the person's credit on it as its second line: the character, with a series' episodes ("Edda · 12 episodes"), or the job. An id that is no one's: Nothing at this address.

### My list

`/my-list`, with `type` and `sort`: "My list" with its count; the chips All, Films, Shows, and Home videos where the person has a library of them; Sort, a menu of Date added (newest first, the default) and Title. Then the grid, as a library's, from `GET /items?list=true`, unavailable items included with their away mark. With All, each card says its kind first ("Film · 2014"). Taking an item off the list leaves its card on the page until the page is opened again, so that Undo has somewhere to put it back.

| State | What the page shows |
|---|---|
| Nothing on the list | "Nothing on your list yet", "Add films, shows and home videos with the My list button on their pages, or from a card's menu." |
| Nothing of the kind chosen | "No shows on your list", and "Show everything" |
| The list could not be loaded | A warning banner with Try again |

### Played, unplayed and Undo

- Marking one film, episode or home video as played or unplayed does not ask. A season, a series or a collection asks first, in a dialog that says how many episodes or films it changes and that their progress is cleared: "Mark the whole series as played?", "All 24 episodes of Harbor Lantern will be marked as played, and their progress cleared.", Cancel, Mark as played.
- Every mark asks the server what it replaced (`?return=previous`, `04-api.md`, section 7.7) and, when something changed, says so in the snackbar with Undo: "S1 E5 marked as played", "Season 1 marked as played", "3 earlier episodes marked as played". Undo sends back what was replaced (`PUT /items/state`, 2000 entries a request) with the `seq` that the mark answered as `if_seq`, which puts back the played mark, the position and the play count of every item that nothing has written to since, and the snackbar says "Put back as it was". If another device has reported on one of them meanwhile, that item is left as the report made it, and the snackbar says "Put back, except what has changed since".
- My list says "Added to My list" or "Removed from My list", with Undo, which does the opposite. An item taken off and put back is listed anew (`04-api.md`, section 4.7).
- A mark shows at once on every card of the item on the page, and the page then asks again for what it changes beyond the item, such as a series' counts. If the server refuses or cannot be reached, the snackbar says "That didn't work. Try again." and nothing on the page changes.

### Settings

The person's own settings, for everyone signed in: a list of its pages on the left, 260 px, the one chosen selected, and the page on the right, at most 720 px, made of blocks, each a heading over its rows on `surface-1` and a note under it. `/settings` shows Account. Under 600 px the list is a page of its own at `/settings`, and each page has its name under the heading and a round button back to the list ("All settings").

- **Account.** A block headed by the person's name: Name, Password with Change, and Role (Admin or Person). Change opens a dialog of the current password and the new one, at least ten characters, said before anything is sent; a wrong current password puts that field in error with the focus in it. Under them is a switch, "Sign out my other devices", on each time the dialog opens (D62): with it the change signs the person out of every other device, this browser stays signed in, and the table below is read again; turned off, every device stays signed in. The line under the switch says which, and so does the snackbar after the change (`04-api.md`, section 3.5). Someone who signs in by pairing only has no password, and the row says that an admin can set one. Then "Your devices": a table of the person's signed-in devices, the one used last first: the device's name and its client ("Runnel for Android TV 1.0.0", or as another client names itself), with what its token may do after it where that is worth a look (`04-api.md`, section 3.2): "Browse and play only" for a device whose token is a `playback` one, and, for an admin, "Can manage the server" for one whose token is `full`; or "This browser" with its own name. Every token made before tokens had a scope is `full`, a shared TV's too (D62): the line is what points an admin at such a device, which is signed out here and let in again with a code to browse and play; when it signed in; when it was last used, roughly ("Now" within the ten minutes the server writes it in, then minutes, hours, Yesterday, a date); and Sign out on each but this browser, which asks first. Then Switch person (with two or more people on the browser, else Add person) and Sign out of this browser.
- **Languages.** "For everything you watch": Audio language ("When a file has it"), Show subtitles (Off, Forced only, Automatic, Always; the line under it says what the choice does, "Automatic: when the audio isn't English"), Subtitle language, each a row that opens a menu, and a change is saved at once (`PUT /auth/me/prefs`). A language menu has "The file's default" first, then languages by name: the codes are ISO 639-2 in their bibliographic form, as Matroska and the server's names keep them, and a code the person has that is not in the list is added to it. "For one library": a row for each library the person sees, in their order, which says "As for everything" or its own choice ("Japanese audio · English subtitles"), with Change, which opens the same three rows under it and becomes Done, and with Reset where it has one. A change is saved at once (`PUT /libraries/{id}/prefs`). The first one starts from a copy of the choice for everything, so that the rows say all of what the library's is. Where a library's choice names no language its rows say "As for everything", since the general choice then decides (`10-clients.md`, section 3, rule 5); Forced only without a language says "The audio's language". "Series and seasons with their own choice": each series with a choice, by title, and under it each of its seasons that has one ("Harbor Lantern · Season 2"), the specials last, each with Reset. A series whose specials alone have a choice has only their row. Reset on a series forgets its seasons' choices too, and the note under the block says so; on a season it forgets the season's. Nothing here sets a series' choice: a pick in the player does. What a choice does not name is left out of its line. After each Reset a snackbar offers Undo, which puts back every choice that went, whole: a series' (`PUT /items/{id}/prefs`) and then its seasons' (`season_only`), with the title and channels of the audio track and the title and forced flag of the subtitle track that the choice also holds (`04-api.md`, section 7.8; `track_flags`). The page picks languages and not tracks, so a change of a language sends the choice with what went with the language before it left out, and the page shows only the languages. The player chooses tracks by a stored choice as `10-clients.md`, section 3, says, with the title, the channels and the forced flag.
- **Subtitle appearance.** A preview, then Size (Smaller, Default, Larger, Largest: 85, 100, 120 and 145 per cent), Position (Bottom, A little higher, Higher) and Background box, a dark box behind plain subtitles. Size and position apply to every subtitle; styled ones keep their look otherwise. Kept in the browser, for each person.
- **Playback.** Play the next episode, a switch, on by default. Kept in the browser, for each person.
- **Appearance.** Colours: Follow the system (the default), Lagoon, Paper, as a radio group: the arrows choose, and the page changes at once.
- **Let a device sign in.** The pairing, below, on `surface-1`, with a note under it: a TV shows its code, and a QR code that opens `/pair` on a phone with the code filled in; the code lasts ten minutes. A `code` in the address is filled in. Cancel empties the boxes, and after an approval "Let another device sign in" starts again.
- **About.** The lockup; the version of Runnel and the server's name; the licence, with a link to the source code; "Open-source licences", a link to `licences.txt`, which carries in full the licences of Svelte, the Figtree typeface, the SQLite driver, SQLite, and Go's own libraries (`02-architecture.md`, section 3); and TMDB's sentence, "This product uses the TMDB API but is not endorsed or certified by TMDB.", with a link to TMDB.

| State | What the page shows |
|---|---|
| Loading | The heading and the list at once; a page's rows when they arrive |
| The account, the devices or the languages could not be loaded | A warning banner with Try again |
| A change of language could not be saved | The value goes back, and a snackbar says so |
| A device signed out from elsewhere already | Its row goes, as if signed out here |
| Too many password tries | A banner in the dialog: "Too many tries. Wait a minute and try again." With more than a minute to wait it says how many, as sign-in does. |
| No series with a choice of its own | One row that says so, and a note on how one comes |
| No library to see | No block for libraries |

Where it differs from the design, and why:

- **TMDB's logo** is not beside its sentence yet: it comes with the server's About page, which shows the same notice.
- **Show subtitles** opens a menu, as the other two rows do, rather than a page of its own.
- **A client's version** is shown as the client gives it, "1.0.0", not shortened.
- **A switch that is hidden.** The pairing's switch is shown only where the device would sign in as an admin: for anyone else it would change nothing that they can do.

### Approving a pairing code

A device that signs in by pairing (a TV) shows a code of six characters, and a QR code for `/pair` with the code in it (`04-api.md`, section 3.3). Someone signed in lets it in, in Settings (Let a device sign in, before About), or at `/pair`, usually on a phone.

- **The code's six boxes** over one field, which a screen reader names "Pairing code". Typed, the code fills them in turn; pasted, all six at once. Small or capital letters, spaces and dashes are taken, and what cannot be in a code (0, O, 1, I, L, anything but letters and digits) is left out, as the server takes it. The box the next character goes in is outlined in `primary`. Without a code from the address, the boxes have the focus when the page opens.
- **The device first.** The code is looked up as soon as it has six characters (`GET /auth/pair/{code}`), and the device's name and client are shown ("Living room TV", "Runnel for Android TV 1.0.0") with who it will sign in as, so that what is let in is seen before anything is approved. Approve is off until then.
- **Who it signs in as.** An admin chooses, from everyone on the server (`GET /admin/users`), starting on themselves. Anyone else signs it in as themselves, and the row says so.
- **What it may do.** A device that is let in browses and plays, and cannot manage the server: it gets a `playback` token (`04-api.md`, sections 3.2 and 3.3; D62). Where the person it signs in as is an admin, a switch under that row, "This device may manage the server", asks for a `full` token instead. It is off each time, and the line under it says what the choice does: "It browses and plays as ada, and cannot manage the server.", or "It can do everything ada can: people, libraries and settings too." For anyone else there is no switch, since nothing of the server is theirs to manage.
- **Approve** (`POST /auth/pair/approve`) ends on "Living room TV is signed in", with the focus on it, and under it "As Noor.", or for an admin "As ada, to browse and play. It cannot manage the server." or "As ada. It can manage the server." The device then collects its token by itself.
- **`/pair`** is outside the shell, drawn for a phone: the lockup, "Let a device sign in", a line that says whether the code came from the QR code, the pairing, and Approve across the column with Cancel, which goes Home. Its end adds "You can close this page." A browser that holds no one gets sign-in on `/pair` itself, titled "Sign in to approve", with the code in its line ("A device is waiting with code K7Q2M9. Sign in, and you'll come straight back here."), and comes straight back.

| State | What the page shows |
|---|---|
| No device waits with the code (`404`) | An error banner, "No device is waiting with that code.", and Approve stays off |
| The code expired or was used (`410`) | The boxes dimmed and "This code has expired. Get a new one on the device." |
| Approved already (`409`) | "This code was approved already." |
| Too many codes tried (`429`) | "Too many codes tried. Wait a minute and try again." |
| The server cannot be reached | "Can't reach the server. Try again." |

### Overview

What the server is doing now, for admins, at `/server` (`04-api.md`, sections 8.2, 8.3 and 8.7). It reads it all again, but for the server's log, every 5 s while it is open and the tab is seen, and nothing moves: rows come in the order the server keeps them.

- **The heading,** with "Scan all libraries" (tonal) at its end, which scans every library (`POST /admin/scan`) and says so in the snackbar.
- **A scan whose changes are held** (D59; `04-api.md`, section 8.2, `held`): a warning banner, the design system's Banner in `warn-c`, under the heading and above everything else, one for each such library: "A scan of Films would remove or merge 29 items at once. The folders they are in are left as they were." Its one action, "Look at it", opens that library's held scan on Libraries (below), where an admin decides. It is read again with the page, every 5 s, and stays until nothing is held.
- **A nightly copy that failed** (D93; `04-api.md`, section 8.7, `nightly_copy`): a warning banner under the held scans, "The nightly copy of the database failed 3 h ago. The newest copy was made 2 Dec. The server said: …", or "There is no copy of it." It has no action, is read with the page every 5 s, and stays until a copy is made.
- **A newer release,** when the server's daily check found one (`04-api.md`, section 8.8; D47): a banner in `primary-c`, read when the page opens, "Runnel v0.5.0 is out; this server runs v0.4.0.", with "What is new", a link to the release's page on GitHub, and how to update, as the server was installed (`install`): "To update, run deploy/install.sh again, as when Runnel was installed. The server never replaces itself.", which on a server that runs a pre-release (its version has a `-` part, `v0.4.0-rc.1`) is "To update, run deploy/install.sh --pre again, as when Runnel was installed. This server runs a pre-release, and the script takes full releases only unless it is given --pre. The server never replaces itself." (D66; `02-architecture.md`, section 11.1), or, in Runnel's image (D57), "To update, start the container again from the newer image: with Runnel's compose file, docker compose pull, then docker compose up -d. Where the file .env beside it names a release, set RUNNEL_VERSION=v0.5.0 there first. The server never replaces itself.", which on a pre-release, where `.env` always names one, is "…with Runnel's compose file, set RUNNEL_VERSION=v0.5.0-rc.2 in the file .env beside it, then docker compose up -d. The server never replaces itself." (`02-architecture.md`, section 11.2). The commands are set in a monospace face, each kept on one line. Nothing when the server is up to date, has not checked yet, or does not check.
- **Four tiles,** each a label, a number in large figures and a line under it:
  - **Server memory:** the server's resident memory in MB of 2^20 bytes, as `02-architecture.md` measures it, and a meter against the budget under load in its section 8, 35 MB, which turns `warn` above it.
  - **Encoding:** the encoding slots in use, "1 of 1 slot", with a meter that turns `warn` when all are taken, and the encoders at work, each named once with how many streams it encodes when more than one, with their ffmpeg children's memory ("hevc_vaapi · 100 MB", or "libx264 ×3 · 600 MB", examples and not measurements), or "Nothing is being re-encoded". With no number set, where the machine decides how many run (D76), how many run, "3 running", with no meter. After the encoders, why the server would refuse another now, from `in_use.full`: "No room for another", "No memory for another", "One is starting", "A stream is falling behind" or "No processor time for another". A server that cannot re-encode says "None", "This server cannot re-encode".
  - **Library:** the films, series and home videos, with the count of each and of episodes under it.
  - **Database:** its size, and the change sequence under it ("Change 18,204").
- **Playing now:** a table, one row a playback: who and on which device; what and where they are ("At 8:38 · paused"), or "Something no longer in the library"; how, as a pill ("Played as it is", "Re-encoded · HEVC 10-bit", "Re-encoded · HEVC 10-bit · falling behind" for a stream the machine does not keep up with, in the tone of an error where every other re-encoding is a warning, or "Getting ready · HEVC 10-bit" while it warms up), and under the pill, once the server knows it, how fast the re-encoding goes, "1.4× real time", over the last 10 seconds (`speed`): more than 1 while a player fills its buffer, about 1 while it plays, and less while it is paused; "Started in", in milliseconds from the player's report; and Stop on a playback the server re-encodes. Stop asks first ("Stop Noor's playback?", what stops on which device, and that their player may start it again), then stops it at once and says so. A playback the server does not re-encode has no Stop: the player reads the file by itself, and the server cannot stop it. With nothing playing: "Nothing is playing."
- **Background work:** a table of what the server does by itself, one row a kind of work in a library: its name ("Fetch details · Films") with when it began, or why it waits ("Waiting while something plays", "Waiting: TMDB asked to slow down"); its state as a pill (Running, Queued, Paused, Failed); its progress, a bar with "1,108 of 1,790" while it runs, "212 left" while it waits, or the error in its own words; and Cancel on what has not started, Retry on what failed, each saying in the snackbar how many tasks it dropped or queued again. A scan in progress is a row too, "Scan Films", going through the folders and then reading what it found, with "214 of 1,284 files". With nothing to do: "Nothing to do."
- **Server log:** the last lines the server wrote to its log, 500 at most, as plain text in a monospace face, the newest at the end, where the box opens (`GET /admin/log`). Requests that were answered without an error are not among them, and the line under the box says so: this page's own would push out the rest. They are read when "Read it" is pressed, and anew with "Read again", never by themselves.

| State | What the page shows |
|---|---|
| Loading | The heading and the tiles with "–"; the tables when they arrive |
| What the server is doing could not be read | A warning banner with Try again, and what was on screen stays |
| The server's log could not be read | A warning banner in its section, and the lines read before stay |
| A playback that had ended already when Stop was pressed | The snackbar says so, and the row goes |
| Opened by someone who is not an admin | "Only admins can see this" (section 2) |

Where it differs from the design, and why:

- **The memory meter** is against 35 MB, the budget under load in `02-architecture.md`, section 8, rather than the 30 MB the design shows: the document's budget is the one the server is held to.
- **Stop** is only on a playback the server re-encodes, as above.
- **A scan** is shown in Background work, though it is not a task: it is the work an admin is most likely to wait for.
- **A newer release** is a banner the design does not draw: D47 asks that an admin be told, and Overview is the page an admin opens first.
- **A held scan** is a banner the design does not draw either, for the same reason: it waits for an admin, and until one has decided, the folders it names are not followed, though the rest of the library is. It is the design system's warning Banner, and stands above the banner for a newer release because it asks for something.

### Libraries

Every library, for admins, at `/server/libraries` (`04-api.md`, section 8.2), read again every 5 s while it is open.

- **The heading,** with "Add a library" (primary) at its end.
- **A table,** one row a library, in the server's order: its name, its kind and how many items it holds ("Shows · 41 series", "Films and shows, as anime · 13 films and series"); its folders, one a line, a folder that is away marked so; its last scan, when ("2 min ago") and what it found, in files ("2 files added", "No changes"), or the error of a scan that failed; its state as a pill: Idle, Scanning (with how far, "Scanning 62%", while it reads what it found), Held (in `warn-c`, a scan whose changes wait for an admin), Folder away, or Failed; then Scan, and More, a menu of Edit, How names were read, Refresh all details (not on a home-videos library, which looks nothing up) and Remove library. A note under it: folders are watched, and walked again when the server starts and each night, so a scan is rarely needed; a folder that is away keeps its items, shown as away until it is back.
- **Add a library** and **Edit** open one dialog, 560 px: Name; what it holds, as in the first run (the name follows the kind until it is typed; turning on Match as anime while the anime files are off shows the same notice and "Download the anime files" button, and turning them on updates the page without a reload); "New items on Home", the switch of D56, whose line says where what is added shows; "Folders in this library", each with a button to take it out and, when editing, one to say that it is at another path now; the folder browser, with "Add this folder"; and Cancel with "Add library" or "Save". Editing, only the library's own kind and, for films or shows, Mixed can be chosen (D49), and choosing Mixed says that saving reads its folders again and cannot be undone. Saving sends the profile only when the switch moved it from what the library has, so that saving a new name, a folder or a kind never resets it, on a Films library as on any other. Taking out a folder says the rule where it is done: what was built from it goes at once, with everyone's progress in it, and is not kept for 30 days as what a scan finds missing is; the files stay on disk; and a folder that is only at another path now is moved, not removed. A second line is for a folder whose files were moved into another, as when a disk is retired: what was built from it follows its files there when the folder is removed, with everyone's progress, once a scan has found them, so the library is scanned first (`06-library-and-metadata.md`, section 2.1, "A folder taken out"). Where the same save adds a folder, a third line says that it is scanned only after saving: if the files are in it, it is saved first, and the old folder is removed once its scan is done. A removal that the server refuses, since changes are held where the files are now, or the files are not read as the same titles there, or the files are still being read, says why in the dialog, which stays open. Moving a folder (`move_roots`, `04-api.md`, section 8.2): its button marks the folder, and the folder browser's button then reads "/media/films is here now", with Cancel beside it; pressed, the folder's line shows the new path and the one it had ("/mnt/disk2/films · was /media/films"), with a button to leave it where it was, and a line says that a folder at a new path keeps what was built from it, with everyone's progress, that the folder itself is moved first, and that saving scans the library there. A path that the library has already is refused in the dialog. A name that is taken, no folder, and a folder that is, holds or lies inside another library's are said in the dialog, which stays open. Saved, a snackbar says so, and the navigation's libraries follow.
- **Scan** scans that library (`POST /admin/scan`), and **Refresh all details** fetches its details again (`POST /admin/libraries/{id}/refresh`), each saying so in the snackbar; without a metadata key the snackbar says there is none.
- **Remove library** asks first, in danger: "Remove Anime?", "Its 41 series and everyone's progress in them are removed from Runnel. The files stay on disk."
- **A scan whose changes are held** (D59; `04-api.md`, section 8.2): the same warning banner as on Overview, above the table, one for each such library, with "Look at it"; the library's pill says Held, and its More menu begins with "Look at the held scan". Each opens a dialog, 560 px, "A scan of Films is held": the banner's sentence, that the rest of the library is scanned as ever, and that most often a file or a folder was put where it does not belong, and that moving it back ends this by itself at the next scan; "Where", with when it was first held, and each folder with its count ("/media/films: 29 items"); "Such as", up to 5 titles with what would happen to each ("Amber Atlas would become part of /media/films", "Glass Harbor, with 12 episodes would be removed"); and what letting it through does: the items leave the library, are kept for 30 days, and come back with what everyone watched if their files or folders do. Its actions are "Leave it held", which closes it, and "Let it through", in danger, which scans the library with `allow_removes` set to the number shown (`POST /admin/scan`) and says so in the snackbar. The number stands for what the dialog showed: when the server holds something else by then it refuses with `409`, the snackbar says "What the scan would change is not what was shown any more. Look at it again.", and the list is read again. A folder where the scan would remove more than was shown is held again, with the new number. Overview's banner opens this dialog by the address, `/server/libraries?held=2`, which the page then drops. The dialog shows what the server says now, and closes when nothing is held any more. Titles and paths are shown as text.

| State | What the page shows |
|---|---|
| No library | "There are no libraries yet", and what a library is, under the heading with Add a library |
| The libraries could not be read | A warning banner with Try again, and what was on screen stays |
| A library removed meanwhile | Its edit says so; its removal says it was removed already |
| A scan's changes are held | A warning banner for each such library with Look at it, and the pill Held |

Where it differs from the design, and why:

- **A held scan,** its banner, pill and dialog, is not in the design: the design system's Banner, Status pill and Dialog, with the danger button on the step that takes items out.
- **What it holds** has four kinds, as the first run does (A1), not the design's three: films or shows matched as anime is the Match as anime switch, and the switch of D56 is new.
- **The last scan** counts files, as the server does, not episodes.
- **How names were read** is in More: the design has no page for it.

### How names were read

How the names of a library's files were read (`04-api.md`, section 8.2, the parse report; `06-library-and-metadata.md`, section 4), so that `runnel report` needs no shell. At `/server/libraries/{id}/names`, opened from a library's More.

- **The heading,** with Libraries (back) above it and the library's name, kind and files under it.
- **By how they were read:** a count for each way a name can be read, each with what it means: Plain ("A season and an episode, or a year, in the name"), After the title, After a dash, Guessed, No number, No title ("Nothing left to name it by: it makes no item"), then With a note and Unreadable (ffprobe could not read the file).
- **Files:** a table of each file's path in the library, what it was read as ("Salt Road (2010) S01E07", "No item"), how, as a pill (Guessed and No number in `warn`, No title in `error`), and its note. A menu chip, Show, chooses what is listed, in the address (`show`): To look at, which is what the report lists by default (guessed, without a number, without a title, and with a note), With a note, Every file, or one way. 500 rows are drawn at first, with Show more.
- **Unreadable:** each file ffprobe could not read, with what it said.

| State | What the page shows |
|---|---|
| Nothing to look at | "Nothing to look at: no name was guessed, left without a number or without a title, and none has a note." |
| No file of the way chosen | "No file here." |
| A library that is not there | "There is no library with this address. It may have been removed." |
| It could not be loaded | A warning banner with Try again |

### People and devices

Everyone on the server and every signed-in device, for admins, at `/server/people` (`04-api.md`, section 8.6), read again every 5 s while it is open.

- **The heading,** with "Let a device sign in" (tonal) and "Add a person" (primary) at its end.
- **A device waiting with a code:** a warning banner, "Bedroom TV is waiting to sign in with a code." (or how many, and their names), with Approve, which opens Let a device sign in.
- **People:** a table of each person: their avatar and name, "You" for oneself and "Signs in by pairing" for someone without a password; their role (Admin or Person); **Libraries** ("All", with "Admins see every library" for an admin, or "2 of 4" for a picked list, D99); how many devices they are signed in on; when they were last active, roughly, as in Settings; and More, a menu of Rename, Set a new password (Give a password, for someone without one), **Libraries…** (for people who are not admins), Make an admin or Make a person, and Remove. The server's only admin can be neither made a person nor removed, and the menu says so. Make an admin and Make a person say so in the snackbar with Undo. Whoever makes themselves a person cannot take it back, so that one is asked first, and has no Undo. Removing oneself signs this browser out of that person.
- **Signed-in devices:** a table of each device, one row for each person on it, the one used last first: its name and client ("Runnel for Android TV 1.0.0"), with "Browse and play only" after it for a device whose token is a `playback` one and "Can manage the server" for an admin's device whose token is `full`, as in Settings, or "This browser"; who it is signed in as; when it signed in; when it was last used; and Sign out, on all but this browser, which asks first: "Sign out Bedroom TV?", "noor will need to sign in on it again."
- **Add a person:** a dialog of Name, Password ("At least 10 characters. Without one, they sign in by pairing a device only."), Admin (a switch), and when Admin is off, the same library control as **Libraries…**: an "All libraries" switch ("Includes libraries added later.") with a checkbox for each library under it. When Admin is on, it says "Admins see every library." and offers no control. A name taken and a short password are said in the dialog, the password before anything is sent.
- **Libraries…** (for someone who is not an admin): opens a dialog with the "All libraries" switch and a checkbox for each library under it. Saving updates what that person can see (`PATCH /admin/users/{id}`). For an admin, the menu offers no control.
- **Rename** and **Set a new password** are dialogs of one field each. A new password that an admin sets leaves the person's devices signed in: the admin signs them out in the table above. For someone with a password, "Take it away" leaves them signing in by pairing only. Renaming oneself, or changing one's own role, changes what this browser keeps of them.
- **Remove** asks first, in danger: "Remove noor?", "They are removed from the server, with their progress, list and sign-ins. It cannot be undone."
- **Let a device sign in:** the pairing (Approving a pairing code, above) in a dialog, the code empty.

| State | What the page shows |
|---|---|
| People and devices could not be read | A warning banner with Try again, and what was on screen stays |
| The only admin | Make a person and Remove disabled in their menu; the server refuses them too (`last_admin`) |
| A person removed meanwhile | The dialog says so |
| No device signed in | "No device is signed in." |

Where it differs from the design, and why:

- **Approve** in the banner opens the pairing with the code empty, not filled in: a code is approved only by someone who reads it on the device's own screen (`04-api.md`, section 3.3), and the list of what waits does not give the code (section 8.6 there; D112).
- **Rename**, taking a password away, and **Libraries** (D99) are here, as the API allows them; the design does not draw them.

### Review and match

The films and series that could not be matched, or not surely, the matched series with episodes that TMDB does not list, and the episodes with neither a number nor a decimal, for admins, at `/server/review` (`04-api.md`, section 8.4; `06-library-and-metadata.md`, sections 6.2, 6.5, 6.7 and 6.8).

- **The heading,** a line on what is here, and chips with the counts, "All · 12", "Unmatched · 4", "Not sure · 8", which choose what is listed (`state` in the address).
- **Two panes.** On the left, 400 px, the list, in the server's order (by library, then title): each item's title and year as its name gave them, its kind and library, why it waits ("No results", "2 candidates, best 0.86", "2 candidates too close to tell apart, 0.90 and 0.90", "2 episodes that TMDB does not list", "3 files do not map to TMDB's episodes", "An episode without a number", and, for a title whose folder fits no rule of the folder of titles it is in (D59; `06-library-and-metadata.md`, section 4.9), "Its folder has no year and no season folder, so it was read as a title of its own", alone or after the matcher's reason; and, for a series that shares a provider's id with another of its library (D121), "Matched as the same series as Harbor Lantern", alone or after the matcher's reason), and a pill, Unmatched in `error-c` or Not sure in `warn-c`; the one chosen in `primary-c`. Each is a link, `/server/review/{id}`, with the chips' choice kept. On the right the one chosen: its title, pill, kind, library, why, and its folder or file on the server.
- **A series that is there twice** says so above its search: the other series, a link to it, the other's folder, and what to do. If one of the two is another series, it is matched to the right one; if both are right, they can stay as they are, and a match of this one to the same series by hand takes it off the list. It says too that in an anime library such a match ends the numbering by the anime files, so that how the files map is worth a look first.
- **The match it has first.** The pane of a film or a series reads the match that the item has before it offers anything ("Reading the match it has…"), so that nothing is saved over the numbering and the offsets kept with it, and Undo knows a match made by hand. Where it cannot be read, a banner says so with Try again, after which the focus is on the title, and there is nothing else to press.
- **A film or a series:** a search, Title and Year, which starts from what its name gave and asks TMDB at once (an empty Year asks without one); the candidates as cards, best first: the poster from TMDB, the title, the year, the kind and TMDB's id, the original title where it differs, the score, and Match, the best one outlined in `primary` with a primary Match. Under them, "Match by TMDB id", a dialog of one field, and "Leave it unmatched".
- **A matched series with episodes that TMDB does not list,** or whose running count does not map: which they are, one to a line, by season and number ("S1 E13", "S1 E13–14") with the name of the file, 12 of them and "Show all 40" where there are more; a line on what it means; how many more were left as they are; then "Change numbering", primary, which opens the dialog below on the match it has; "Leave them as they are"; "Open the series"; and "Match it to another title", which shows the search above under the heading "Another title", with the focus in Title. Where its folder fits no rule too, the search is there from the start.
- **Matching a series** opens a dialog, 600 px: the series chosen (its poster, title, year, TMDB's id, and how its files map) with Change; a preview of how the files would map ("File 1 → S1 E1 · The Long Swim", "File 113 → does not map"), asked again a moment after each change, before anything is saved (`?dry_run=true`); a text button, "Change numbering" (`aria-expanded`), that shows "How its files are numbered" (chips As the names say, the default, By season, and One running count, each with a short line explaining it) and Season offset and Episode offset (with a line saying they are added to every file's season or episode number and can be left empty); "A match is kept by folder: rescans never undo it, and nothing overwrites it."; Cancel and Match. The numbering options and offsets stay hidden until "Change numbering" is pressed or the preview says some files do not map (`unmapped` above 0), which shows them with a plain sentence above them; once shown, they stay shown until the dialog closes. For a series that waits though it is matched, the dialog begins from the numbering and the offsets of the match it has, says "Matched now" with them, and its button is Save.
- **An episode without a number:** what it is, that it plays in its series after the numbered episodes, and Leave it as it is, with Open the series.
- **Matched, left unmatched, or left as it is,** the item leaves the list at once, the counts follow, the snackbar says so with Undo, which puts back the episodes of a series that were left, and for anything else forgets the match and puts the item back on the list (a match that Runnel had made is looked for anew, and what was left of its episodes is asked about again), or puts back the match by hand that it had before ("is matched as it was"; it is on the list again once its folder is built, and the list asks again for that), and the next item is chosen with the focus on it in the list.
- **"Match it"** on an item's page opens it here. "Change match", on the page of an item that is matched, opens the dialog there (An item's page, above).
- **Under 900 px** one pane at a time: the list, then the item chosen alone, with "All waiting" back to the list and the focus on its title.

| State | What the page shows |
|---|---|
| Nothing to review | "Nothing to review", "Every film and series is matched, and every episode has a number or was left as it is." |
| Nothing chosen | "Choose one on the left to match it." |
| An item that is not waiting | "This item is not waiting for review: it is matched, or it was left as it is.", with Open it |
| TMDB found nothing | "TMDB found nothing for this. Search with other words, or match it by its TMDB id." |
| No metadata key, or TMDB cannot be asked | An error banner that says which |
| A TMDB id with no film or series | Said in the item, or in the series dialog's preview |
| The review list could not be read | A warning banner with Try again |

Where it differs from the design, and why:

- **How its files are numbered** has a third chip, As the names say, the default: a match then leaves the numbering as the build reads it (`06-library-and-metadata.md`, section 5), and By season stops a series from ever being read as a running count.
- **Why** says what the server gives; the design's "numbered 1–112 in one run" is not among its reasons.
- **An episode without a number** is on the list, as the server lists it (D51; one that a decimal places is not, D122), with its own pane; the design does not draw it.

### Import from Jellyfin

Brings over what a Jellyfin server knows, for admins, at `/server/import` (`04-api.md`, section 8.5; `06-library-and-metadata.md`, section 7).

- **The heading** and a paragraph: what it brings over (ids of films and series; the day each title was added there; each person's played marks, play counts, where they stopped, and their favourites, which go onto My list), that files are joined by their paths, that a dry run writes nothing, and that it is safe to repeat.
- **The form** on `surface-1`: Jellyfin's address and an API key, and "Find its people", which Enter in either field also runs. The key is sent with each request and written nowhere: the server holds it in memory until the import ends (D115), and it is not in the browser's storage, nor there after the page is left.
- **People:** "Jellyfin 10.10 has 2 users. Whose marks go to whom here:" (the version as Jellyfin gives it), each Jellyfin user with a menu chip of the people here and "Don't import", each first set to the person of the same name, compared as the server compares them, without case.
- **Paths, if Jellyfin sees the files elsewhere:** pairs of fields, Jellyfin sees and Runnel sees, with Add a path and a button to remove one. A pair with one side, or a side that does not start with `/`, is said under it and is not sent.
- **"Try it: dry run"** (primary) and **"Import"**. Import is offered only once a dry run of this same form has finished on this visit; a change to the form takes the offer back, and the import itself takes it back until the next dry run.
- **The report,** under "Dry run · today, 10:42" or "Import · today, 10:45", with a pill: Running (asked again every 2 s), Nothing written, Written, or Failed with the server's reason. Six StatTiles: Joined by path, with the share ("97% of 245"); Not joined, with the series not joined; Matches to write (or written), with the series joined; Play states to write (or written), per person ("ada 5,120 · noor 2,210"); Days added to write (or written); For My list (or Put on My list), per person. Where favourites of other kinds were left out, a line says how many: "7 favourites were left out: My list holds films, series and home videos, and not episodes, seasons, collections or people." Where Jellyfin failed to count them, it begins "Jellyfin could not count the favourites that were left out". Then "What did not join", the server's first rows as a table (Kind, Jellyfin's path, Why), with "And 1,204 more, in the full report." Then Import (primary, after a dry run) and "Download the full report", which saves the report with every row as a JSON file.
- **The last report** is the page's on any visit, until another runs: the server keeps it.
- **Overview:** while an import waits or runs it is one of the server's tasks, so Background work lists it as Import from Jellyfin. Not seen in the sandbox, where an import of 245 files took under a second.

| State | What the page shows |
|---|---|
| No import has run | The form alone |
| No address, or no key | Said under the field |
| Jellyfin cannot be reached, or answers as no Jellyfin does | "Jellyfin cannot be reached at that address, or answers in a way the server does not read." |
| The address answers with a redirect | The server's own words, which name where it points: "Jellyfin: /Users answered with a redirect to https://media.example, which is not followed: give the address that Jellyfin itself answers at" |
| Jellyfin refuses the key | "Jellyfin refused this key." under the field |
| An import already running | Try it and Import wait while the report says Running; one started elsewhere meanwhile: "An import is running already." |
| Jellyfin fails during the import, or the server was restarted | The report with Failed and the server's reason |

Where it differs from the design, and why:

- **Find its people** is a step of its own before the people are shown: the server lists Jellyfin's users from the address and the key (`04-api.md`, section 8.5), and the design leaves open how they arrive.
- **Not joined's** second line counts the series not joined; the design gives that tile none.
- **The server's log and the speed of a re-encoding** are not in the design: both are what an admin needs when a playback stutters or does not start.

### Playback

What the server can encode, the limits it started with, and how long playback took to start, or why it did not, for admins, at `/server/playback` (`04-api.md`, section 8.7; `05-playback.md`, sections 4.4 and 8).

- **What the server can encode:** the twelve targets as a table, Encoding to (HEVC, H.264, VP9, AV1), Bit depth, How (Hardware (VAAPI), Software), and a pill, Works or Not available with the server's reason under it; "Checked today at 10:42."; Check again, which runs the check anew (`POST /admin/encoders/check`).
- **Limits,** as `GET /admin/stats` gives them, each with what it means and what sets it: Streams re-encoded at once (`RUNNEL_TRANSCODE_SLOTS`), "Up to 16" while the machine decides (D76), with what refuses another, a stream started within 10 seconds among them, and that those figures are a proposal, to be confirmed on real hardware, Warm-ups held (P2), Memory for one encoder in MB of 2^20 bytes (`RUNNEL_FFMPEG_MAX_RSS_MB`); "Set when the server starts, and read from it here."
- **How long playback took to start,** from the playback log, newest first, 100 at a time with Show more, and Read again: today's count and medians ("Today, 12 starts. Medians: 640 ms from Play to the picture, the server's first byte in 140 ms."), then a table: When, Who and on what (the person and the device as the row keeps them), What, How (As it is; Re-encoded, warm; Re-encoded, cold; with audio from a sidecar; Video copied), Server (its first byte, for a re-encoding), Player (its share: from the server's first byte to the first picture, or from Play when the server sent nothing of its own), Total (from Play to the first picture). A row's title opens its detail: the client, the encoder, whether a warm-up was used, the three times, the decoder in hardware or software, and the frames dropped.
- **What went wrong** is in the same table (`outcome`, `04-api.md`, section 8.7; D116), with a pill under How and the reason under it: Did not start (ffmpeg failed; The file could not be opened), Refused (Every slot was in use, and the other reasons of a `503 busy`), Broke off (ffmpeg failed; ffmpeg took too much memory). Such a row has no times, and is in neither today's count nor the medians. A playback that plays after an encoder failed for it is one row, as it played, with "After another encoder failed" under How. The detail has what ffmpeg said, for each encoder that was tried. Under the table: "The server keeps the last 1,000 starts, and the last 200 times something went wrong, which the medians leave out."

| State | What the page shows |
|---|---|
| Nothing can be re-encoded | A banner: devices then play only the files they decode as they are |
| A transcode running during Check again | "Something is being re-encoded right now. Check again once it has finished." |
| Nothing logged yet | "Nothing has been played yet. Each start is logged once its player reports how long it took, and what goes wrong as it happens." |
| Nothing today | The table, with "Nothing started today." |
| The log could not be read | A warning banner |

Where it differs from the design, and why:

- **Player and Total:** the design names the player's time and the total without saying how they part; the log keeps the player's times from Play (`04-api.md`, section 7.6), so the page subtracts the server's first byte to give the player's share.
- **The detail** is a dialog opened from the row's title, a button, so that it is reached by keyboard; the design opens it by clicking the row.
- **Read again** reads the log anew; the page is not read again by itself, as Overview is, since a start is logged only when its player reports.

### About, for admins

This server and Runnel, for admins, at `/server/about` (`04-api.md`, section 8.1; `06-library-and-metadata.md`, sections 6.4 and 6.5; D34, D54). Settings' About stays for everyone.

- **This server:** Name, with Change: a dialog of one field, 1 to 40 characters, with Use the host name; Address, as this browser reaches it; Version; Newer release, what the server's daily check found: "v0.5.0 is out · checked today" with how to update, as on Overview (with `--pre` on a pre-release), and "What is new", a link to the release's page; "Up to date · checked today"; "This build is not a release. The newest is v0.5.0", for a build from source; "Not checked yet"; or that the check is off, with `RUNNEL_UPDATE_CHECK=off`; and under it the last check's error, when it failed; Metadata key, "TMDB · ends in c41f · checked today" (or "TMDB refused it when asked today", or "No key: titles come from the files' names."), with Change, a dialog whose key TMDB checks before the server keeps it, and Remove, asked first. Where the server's environment sets the name or the key, its line says "Set by the server's environment." and it has no button (D34). Language of titles and details, such as `de-DE`, which only the environment sets (`RUNNEL_LANGUAGE`; D120), so it has no button either.
- **Anime files:** a switch, "Download the anime files", off until an admin turns it on (D54); turning it off is asked first, since what was read from them is dropped and anime libraries' series are numbered again without them. Each of the two files with its project's address, its licence or that it names none, and how often it is fetched; while on, its version, entries and when it was read, and its last error.
- **Runnel:** Licence and source code; Open-source licences (`/licences.txt`).
- **Details from TMDB:** "This product uses the TMDB API but is not endorsed or certified by TMDB.", with a link to TMDB.

| State | What the page shows |
|---|---|
| A name of no characters or more than 40 | "A name has 1 to 40 characters." under the field |
| A key TMDB refuses | "TMDB refused this key." under the field; nothing is kept |
| TMDB cannot be reached | "TMDB could not be reached. Try again." under the field |
| Set by the server's environment | The value, "Set by the server's environment.", no button |
| An anime file that failed | Its error, in `error` |
| The check for a newer release failed | "The last check failed:", with GitHub's answer, under Newer release; the last good answer stays above it |

Where it differs from the design, and why:

- **Data folder** is not shown: the API does not give it. `RUNNEL_DATA` sets it (`02-architecture.md`, section 6).
- **TMDB's logo** is not shown yet. TMDB's developer FAQ asks for one of its approved logos beside the sentence (`06-library-and-metadata.md`, section 6.4); its file has not been taken from TMDB yet.
- **The metadata key's Remove** and **the anime files** are here, as the API has them; the design's About draws neither.
- **Newer release** is in This server; the design's About does not draw it, and D47 asks that an admin be told.

### Pages for admins, nothing at an address

- An address under `/server/` opened by someone who is not an admin: "Only admins can see this", "Ask the person who runs Larkspur."
- An address no page has: "Nothing at this address", "It may have been removed, or the address is not quite right.", Go to Home.

## 6. No copy of the library

The web interface keeps no copy of the library (D58). A page asks the API for what it shows when it is opened, and again after a change it makes, such as a mark. What a tab does keep:

- the people signed in on the browser, and which of them the tab is for (`02-architecture.md`, section 10);
- the card that was opened, which an item's page draws from until its detail arrives, and the last 40 details fetched, for the person who fetched them (section 5, An item's page);
- the browser's own cache: Home, `GET /items` and an item's detail carry an `ETag`, so one asked for again is answered `304` when nothing changed (`04-api.md`, section 1).

Measured before deciding, in the sandbox on 4 December 2026, against 20,000 generated items: a page drew in about two frames on the same machine, and within a request's time and a frame or two with 40 ms added to every request; a copy in IndexedDB drew a library no sooner, and its first sync took more than a second for each person on the browser. D58 has the figures. While the server is away, what is on screen stays (section 2); a page not opened yet cannot be drawn, and the web interface itself cannot be loaded again: without a service worker, which a page on a plain-HTTP address cannot have (D45), the browser asks the server for it.

## 7. Phone width, the keyboard and screen readers

Every page is built to work from 360 px wide, with a keyboard alone, and with a screen reader (exit criterion 4 of stage 5). What every page holds:

- **At 360 px** nothing scrolls sideways but a row, which is meant to.
- **Headings.** One `h1`, the page's name, which takes the focus when the page changes (section 1); below it `h2` for its sections and `h3` inside them, no level skipped. A dialog's title is its `h2`.
- **Landmarks.** One `main`, and one `nav` named Main: the rail, or under 600 px the bottom bar. The page's language is set on its root.
- **Names.** Every link, button, field, switch, radio, menu item and dialog has a name a screen reader can say: a card by its title and second line, a round button by its label (also its tooltip), a field by its label, a dialog by its title. Pictures that only repeat what the text says have an empty `alt`.
- **The keyboard.** "Skip to content" is the first stop. Every control is reached with Tab and shows that it has the focus, and nothing fixed on the page covers it. Menus, rows, grids and the letter column move with the arrows (section 3). A dialog keeps the focus inside it while it is open, and Escape puts it back on what opened it.
- **References** such as `aria-labelledby` and `aria-controls` name only what is on the page: a closed dialog or menu is named by nothing.

Checked in the sandbox on 4 December 2026, in Chrome for Testing 158, headless, against a server with a generated library: every page of section 1 (44 addresses, as an admin and as someone who is not, with sign-in for a browser that holds no one, and the first run's first step on a server that has no one yet) at 360 px and at 1440 px, with Chrome's accessibility tree for the names; each Tab stop drawn with the focus and again once the focus had moved on, the two compared; and 11 dialogs opened from the keyboard. The colour roles, in both colourways, give text at least 4.5:1 against each surface it is drawn on, and the focus ring at least 3:1 against the ground. Not checked here: text over a picture, what a real screen reader says, a phone's own browser, and touch.
