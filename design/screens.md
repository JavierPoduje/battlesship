# battlesship · screens

Every screen, drawn at the **80×24 minimum** the terminal client supports. The
terminal implements these mocks exactly. The web implements the same
composition at a higher resolution: same panels in the same order, same titles,
glyphs, wording and key bindings, plus motion, hover and touch.

Rules that apply to every screen:

- **Header line:** wordmark on the left, live presence on the right (`● online`,
  `≈ at sea`). Bots are never counted.
- **Footer line:** key hints, accent-colored key then muted label, in this
  order: primary action, secondary actions, `? help`, `q quit`/`esc back`.
  The web shows the same hint bar and accepts the same keys.
- **Colors:** `sonar` = you / your turn / focus, `flare` = hit, `ember` = sunk,
  `spray` = miss, `brass` = rating gains, `mist` = secondary, `foam` = text.
- **Panels:** rounded borders in `grid`, title in `mist` caps on the top border.
- **Width:** ≤ 80 columns, ≤ 24 rows. At ≥ 120×36 the terminal switches to big
  boards (4×2 character cells). On the web below 900 px, panels stack in source
  order.
- **Copy:** every string comes from `design/copy.json`.

Legend: `·` water, `■` ship, `○` miss, `✕` hit, `▓` sunk, `[ ]` cursor.

---

## 1. Splash (pre-launch, built in Phase 0)

```
               ◈ battlesship  Naval warfare for terminals and browsers.

                           ╭─ ENEMY WATERS ─────────╮
                           │    A B C D E F G H I J │
                           │  1 · · · · · · · · · · │
                           │  2 · · · · · · · · · · │
                           │  3 · · · · · · ● ● ● · │
                           │  4 · · · · · ◎ ◎ ○ ◎ ◎ │
                           │  5 · · · · ● ◎ ◌ ◌ ◌ ◎ │
                           │  6 · · · · ● ○ ◌ · ◌ ○ │
                           │  7 · · · · ● ◎ ◌ ◌ ◌ ◎ │
                           │  8 · · · · · ◎ ◎ ○ ◎ ◎ │
                           │  9 · · · · · · ● ● ● · │
                           │ 10 · · · · · · · · · · │
                           ╰────────────────────────╯

               The fleet is still in dry dock. Battles open soon.

                                     q quit
```

Motion: a sonar ping ripples out from a random cell every ~2.3 s
(`design/tokens.json` → `motion`; both clients are checked against
`design/fixtures/sonar.json`).

## 2. Main menu

```
 ◈ battlesship                                       ● 412 online  ≈ 37 at sea

  ╭─ PLAY ──────────────────╮ ╭─ AT SEA NOW ────────────────────────────────╮
  │ ▸ Quick play            │ │ kestrel 1612  vs  vexer   1587    classic   │
  │   Ranked                │ │ moray   1840  vs  tern    1799    salvo     │
  │   Play a bot            │ │ Kraken        vs  Sonar           exhibition│
  │   Private room          │ │ +34 more                         w watch    │
  │   Watch live            │ ├─ LATEST ────────────────────────────────────┤
  │   Leaderboard           │ │ kestrel sank vexer's Carrier · 38 shots     │
  │   Profile               │ │ tern +12 → 1811 · beat moray in 52 shots    │
  │   Help                  │ │ new captain: halyard                        │
  ╰─────────────────────────╯ ╰─────────────────────────────────────────────╯

  ╭─ YOU ───────────────────────────────────────────────────────────────────╮
  │ kestrel   classic 1612 ▲12   salvo 1544?   ● terminal                   │
  ╰─────────────────────────────────────────────────────────────────────────╯

  ↑↓ select   ⏎ open   w open in browser   ? help   q quit
```

Guests see `guest-4821 · c claim a callsign` in the YOU panel. `1544?` marks a
provisional rating (RD > 110).

## 3. Claim a callsign (terminal guest)

```
 ◈ battlesship                                       ● 412 online  ≈ 37 at sea

  ╭─ CLAIM A CALLSIGN ──────────────────────────────────────────────────────╮
  │                                                                         │
  │  Your SSH key becomes your login. No password, no email.                │
  │                                                                         │
  │  callsign  ▸ kestrel█                                                   │
  │            3-16 chars · a-z 0-9 _ - · starts with a letter              │
  │                                                                         │
  │  ✓ available                                                            │
  │                                                                         │
  │  key       SHA256:AxWK4WLxmBGeucYq7pQUMk7eY4x/EpzGOxr1PD+azao           │
  │                                                                         │
  ╰─────────────────────────────────────────────────────────────────────────╯

  ⏎ claim   esc back
```

Web twin: same panel with "Sign in with GitHub" and "Sign in with your
terminal" below (screen 11).

## 4. Queue

```
 ◈ battlesship                                       ● 412 online  ≈ 37 at sea

                    ╭─ RANKED · CLASSIC · 2+1 ─────────────╮
                    │                                      │
                    │        · · · ◌ ○ ◎ ● ◎ ○ ◌ · · ·     │
                    │                                      │
                    │   Searching for a captain within     │
                    │   ±75 of 1612…                       │
                    │                                      │
                    │   in queue    0:14                   │
                    │   captains    9 searching            │
                    │                                      │
                    ╰──────────────────────────────────────╯

  esc leave queue   ? help
```

The range widens every 5 s. Quick play only (never ranked) falls back to a
bot after 20 s and says so: "No captains nearby. A bot is taking the helm."

## 5. Placement

```
 ◈ battlesship   classic · rated · 2+1                ◔ 0:47 to deploy

  ╭─ YOUR WATERS ─────────╮  ╭─ YOUR FLEET ──────────────────────────────╮
  │    A B C D E F G H I J│  │ ▸ Carrier      ■ ■ ■ ■ ■   placing        │
  │  1 · · ■ ■ ■ ■ ■ · · ·│  │   Dreadnought  ■ ■ ■ ■     ✓              │
  │  2 · · · · · · · · · ·│  │   Cruiser      ■ ■ ■                      │
  │  3 · ■ · · · · · · · ·│  │   Submarine    ■ ■ ■                      │
  │  4 · ■ · · · · · · · ·│  │   Destroyer    ■ ■                        │
  │  5 · ■ · · · · · · · ·│  ├─ ENEMY ───────────────────────────────────┤
  │  6 · ■ · · · · · · · ·│  │ vexer 1587   deploying…                   │
  │  7 · · · · · · · · · ·│  │                                           │
  │  8 · · · · · · · · · ·│  │ Place every ship. Ships may touch,        │
  │  9 · · · · · · · · · ·│  │ never overlap.                            │
  │ 10 · · · · · · · · · ·│  │                                           │
  ╰───────────────────────╯  ╰───────────────────────────────────────────╯

  ←↑→↓ move   r rotate   ⏎ place   a auto-place   ⌫ undo   ? help
```

The ship being placed is drawn in `sonar`; an invalid position turns it
`flare` and ⏎ does nothing. Mouse: click to place, right-click to rotate. Web:
drag and drop, `r` to rotate, tap-tap on touch.

## 6. Battle

```
 ◈ battlesship   classic · rated · 2+1               ● 412 online  ≈ 37 at sea
 ╭─ YOUR WATERS ─────────╮ ╭─ ENEMY WATERS ────────╮ ╭──────────────────────╮
 │   A B C D E F G H I J │ │   A B C D E F G H I J │ │ ▸ kestrel   1612     │
 │ 1 · · ■ ■ ■ ■ ■ · · · │ │ 1 · · · ○ · · · · · · │ │   ◔ 01:41            │
 │ 2 · · · · · · · · ○ · │ │ 2 · ○ · · · · ✕ · · · │ │                      │
 │ 3 · ■ · · ✕ · · · · · │ │ 3 · · · · · · ✕ · · · │ │   vexer     1587?    │
 │ 4 · ■ · · · ○ · · · · │ │ 4 · · ○ · · ·[ ]· · · │ │   ◔ 01:58            │
 │ 5 · ■ · · · · · · · · │ │ 5 · · · · · · · · ○ · │ ├─ THEIR FLEET ────────┤
 │ 6 · · · · ■ ■ ■ ■ · · │ │ 6 · · · · · · · · · · │ │ Carrier     ■■■■■    │
 │ 7 · ○ · · · · · · · · │ │ 7 ▓ ▓ ▓ · · · ○ · · · │ │ Dreadnought ■■■■     │
 │ 8 · · · ■ ■ · · · · · │ │ 8 · · · · · · · · · · │ │ Cruiser     ▓▓▓ sunk │
 │ 9 · · · · · · · · ○ · │ │ 9 · · · ○ · · · · · · │ │ Submarine   ■■■      │
 │10 · · · · · · ■ ■ ■ · │ │10 · · · · · · · · · · │ │ Destroyer   ■■       │
 ╰───────────────────────╯ ╰───────────────────────╯ ╰──────────────────────╯
  ▸ G3: direct hit. Something big is under there.
  ←↑→↓ aim   ⏎ fire   e emote   r resign   ? help
```

- `▸` marks whose turn it is; that player's clock counts down in `sonar`,
  turning `flare` under 10 s.
- A shot plays the splash frames `◌ ○ ◎ ●` on the target cell, then settles to
  `○` or `✕`. A sinking ship turns to `▓` one cell at a time, in sync on both
  clients.
- Emotes appear for 3 s in the message line: `vexer: nice shot`.
- Mouse: click an enemy cell to fire. Web: the same, plus hover highlights the
  row and column labels.

## 7. Game over

```
 ◈ battlesship   classic · rated · 2+1               ● 412 online  ≈ 37 at sea
 ╭─ YOUR WATERS ─────────╮ ╭─ THEIR WATERS ────────╮ ╭─ VICTORY ────────────╮
 │   A B C D E F G H I J │ │   A B C D E F G H I J │ │ The sea is yours.    │
 │ 1 · · ■ ■ ■ ■ ■ · · · │ │ 1 · · · ○ · ■ ■ ■ ■ · │ │                      │
 │ 2 · · · · · · · · ○ · │ │ 2 · ○ · · · · ▓ · · · │ │ kestrel  1612 → 1624 │
 │ 3 · ■ · · ✕ · · · · · │ │ 3 · · · · · · ▓ · · · │ │          ▲ 12        │
 │ 4 · ■ · · · ○ · · · · │ │ 4 · · ○ · · · ▓ · · · │ │ vexer    1587 → 1575 │
 │ 5 · ■ · · · · · · · · │ │ 5 · · · · · · ▓ · ○ · │ │                      │
 │ 6 · · · · ■ ■ ■ ■ · · │ │ 6 · · · · · · ▓ · · · │ │ shots      38        │
 │ 7 · ○ · · · · · · · · │ │ 7 ▓ ▓ ▓ · · · ○ · · · │ │ accuracy   45%       │
 │ 8 · · · ■ ■ · · · · · │ │ 8 · · · · · · · · · · │ │ time       4:12      │
 │ 9 · · · · · · · · ○ · │ │ 9 · · · ○ · · · · · · │ │                      │
 │10 · · · · · · ■ ■ ■ · │ │10 ▓ ▓ · · · · · · · · │ │ ✓ fleet verified     │
 ╰───────────────────────╯ ╰───────────────────────╯ ╰──────────────────────╯
  replay: battlesship.com/g/7KQ2MXRA
  ⏎ rematch   n new game   v replay   esc menu
```

The opponent's surviving ships are revealed in `mist` `■`. The rating line
counts up in `brass`. `✓ fleet verified` appears after the client has
recomputed `SHA-256(layout ‖ salt)` and matched the commitment it received at
battle start.

## 8. Spectate

Same as Battle, with both boards showing shots only (no ships until the end),
titles `KESTREL'S WATERS` / `VEXER'S WATERS`, and a spectator count in the side
panel (`◉ 14 watching`). Bot games add a heatmap of the bot's probability
estimate under the board it is attacking: background shading from `abyss` to
`sonar`, with the most likely cell marked `◈`.

## 9. Leaderboard

```
 ◈ battlesship                                       ● 412 online  ≈ 37 at sea

  ╭─ LEADERBOARD · CLASSIC ─────────────────────────────────────────────────╮
  │   #  captain        rating     games   win %   last seen                │
  │   1  moray          1840 ±52     214     71%   ● now                    │
  │   2  tern           1811 ±60     167     66%   2h                       │
  │   3  halyard        1790 ±71      98     64%   ● now                    │
  │   4  kestrel        1624 ±58     133     58%   ● now                    │
  │   5  bosun          1611 ±80      41     61%   1d                       │
  │   6  scupper        1598 ±66      77     55%   5h                       │
  │   7  vexer          1575 ±69      90     52%   ● now                    │
  │   …                                                                     │
  │  42  you: kestrel   1624                                                │
  ╰─────────────────────────────────────────────────────────────────────────╯
  Listed: 10+ rated games and RD < 110.

  tab classic/salvo   ↑↓ scroll   ⏎ profile   esc back
```

Also available as `ssh battlesship.com top [classic|salvo] [--json]`.

## 10. Profile

```
 ◈ battlesship                                       ● 412 online  ≈ 37 at sea

  ╭─ KESTREL ───────────────────────────╮ ╭─ FIRST SHOTS ─────────────────────╮
  │ classic  1624 ±58   #4    133 games │ │    A B C D E F G H I J            │
  │ salvo    1544 ±104  —      12 games │ │  1 ░ · · · · · · · · ░            │
  │ joined   2027-01-04 · ● terminal    │ │  2 · · · · · · · · · ·            │
  │                                     │ │  3 · · ░ · · · · ░ · ·            │
  │ rating, last 90 days                │ │  4 · · · ▒ · · ▒ · · ·            │
  │ ▁▁▂▂▃▃▂▃▄▄▅▅▄▅▆▆▅▆▇▇▆▇▇█            │ │  5 · · · · ▓ █ · · · ·            │
  │                                     │ │  6 · · · · █ ▓ · · · ·            │
  │ win 58%   accuracy 44%              │ │  7 · · · ▒ · · ▒ · · ·            │
  │ mean shots to win 47                │ │  8 · · ░ · · · · ░ · ·            │
  ╰─────────────────────────────────────╯ ╰───────────────────────────────────╯
  ╭─ RECENT ──────────────────────────────────────────────────────────────────╮
  │ W  vs vexer  1587   38 shots   ▲12   2m   │ L  vs moray 1840   ▼6   1h    │
  ╰───────────────────────────────────────────────────────────────────────────╯
  tab first shots / placements   ⏎ open game   esc back
```

Also `ssh battlesship.com stats <callsign> [--json]`. The web draws the rating
line as SVG and the heatmaps as tinted cells.

## 11. Sign in with your terminal (web) / login code (terminal)

Web:

```
  ╭─ SIGN IN ───────────────────────────────────────────╮
  │                                                     │
  │  Run this in your terminal:                         │
  │                                                     │
  │    $ ssh battlesship.com login K7Q-2MX        copy   │
  │                                                     │
  │  ◌ waiting… (expires in 1:52)                       │
  │                                                     │
  │  or  Sign in with GitHub                            │
  ╰─────────────────────────────────────────────────────╯
```

Terminal (`ssh battlesship.com login K7Q-2MX`, non-interactive):

```
✓ Signed in to the browser as kestrel. You can close this terminal.
```

The reverse, terminal to web: `w` in the menu shows a QR code drawn with
half-block characters, plus `battlesship.com/l/Q4T9-ZP2W` (single use, 2 min).

## 12. Help

```
 ◈ battlesship                                       ● 412 online  ≈ 37 at sea

  ╭─ HOW TO PLAY ──────────────────────╮ ╭─ KEYS ────────────────────────────╮
  │ Sink all five enemy ships first.   │ │ ←↑→↓ / hjkl   aim, move           │
  │                                    │ │ ⏎ / space     fire, place, select │
  │ Carrier      ■ ■ ■ ■ ■             │ │ r             rotate · resign     │
  │ Dreadnought  ■ ■ ■ ■               │ │ a             auto-place          │
  │ Cruiser      ■ ■ ■                 │ │ e             emote               │
  │ Submarine    ■ ■ ■                 │ │ w             open in browser     │
  │ Destroyer    ■ ■                   │ │ ?             this help           │
  │                                    │ │ esc / q       back · quit         │
  │ Classic: one shot per turn.        │ │                                   │
  │ Salvo: one shot per ship afloat.   │ │ Mouse works too: click to fire.   │
  │ Your clock only runs on your turn. │ │                                   │
  ╰────────────────────────────────────╯ ╰───────────────────────────────────╯

  esc back
```

## 13. Admin (terminal only, admins only)

```
 ◈ battlesship · admin                               ● 412 online  ≈ 37 at sea

  ╭─ REPORTS ───────────────────────────────────────────────────────────────╮
  │ ▸ 2027-02-01 14:02  callsign "xxxxx"  reported by tern   offensive name │
  │   2027-01-30 09:41  kestrel          reported by vexer   (no reason)    │
  ╰─────────────────────────────────────────────────────────────────────────╯
  ╭─ CONNECTIONS ───────────────────────────────────────────────────────────╮
  │ terminal 252 · web 160 · ws msgs/s 84 · matches 37 · queue 9            │
  ╰─────────────────────────────────────────────────────────────────────────╯

  ⏎ open   b ban   n force rename   x dismiss   esc back
```
