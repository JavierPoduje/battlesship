import { Link } from "@tanstack/react-router";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { type Cell, cellName, shipCells } from "../lib/fleet";
import type { MatchView, P } from "../lib/game";
import { conn } from "../lib/socket";
import { EMOTE_NAMES, type LiveGame, type TickerItem } from "../proto/proto.gen";
import { reasons } from "../screens/Match";
import type { Look } from "./Board";
import styles from "./Live.module.css";

/** The games at sea, each with a watch link. */
export function LiveGames({ games }: { games: LiveGame[] }) {
	if (games.length === 0) return <p className={styles.muted}>{copy.liveNone}</p>;
	return (
		<ul className={styles.list}>
			{games.map((x) => (
				<li key={x.match}>
					<span>
						{x.seats[0].label} {x.seats[0].rating ?? ""} <span className={styles.muted}>vs</span>{" "}
						{x.seats[1].label} {x.seats[1].rating ?? ""}
					</span>
					<span className={styles.muted}>
						{x.exhibition ? copy.liveExhibition : `${x.mode}${x.rated ? ` · ${copy.matchRated}` : ""}`}
						{x.viewers > 0 && ` · ${copy.liveViewers({ count: x.viewers })}`}
					</span>
					<Link
						to="/play"
						search={{ watch: x.match }}
						aria-label={`${copy.liveWatch} ${x.seats[0].label} vs ${x.seats[1].label}`}
					>
						{g.pointer} {copy.liveWatch}
					</Link>
				</li>
			))}
		</ul>
	);
}

/** Recent results, newest first, each linking to its replay. */
export function Ticker({ items }: { items: TickerItem[] }) {
	if (items.length === 0) return <p className={styles.muted}>{copy.tickerNone}</p>;
	return (
		<ul className={styles.list}>
			{items.map((x) => (
				<li key={x.match}>
					<Link to="/g/$id" params={{ id: x.match }}>
						{copy.tickerItem({ winner: x.winner, loser: x.loser, reason: reasons[x.reason], shots: x.shots })}
					</Link>
					{x.rating ? <span className={styles.brass}>{x.rating}</span> : null}
				</li>
			))}
		</ul>
	);
}

/** Quick messages for a player in a match. */
export function Emotes() {
	return (
		<div className={styles.emotes}>
			<span className={styles.muted}>{copy.keysEmote}</span>
			{EMOTE_NAMES.map((e, i) => (
				<button key={e} type="button" onClick={() => conn.send({ t: "emote", d: { emote: e } })}>
					<kbd>{i + 1}</kbd> {e}
				</button>
			))}
		</div>
	);
}

/** How long an emote stays on screen. */
export const EMOTE_MS = 4000;

/** The last emote, while it is fresh. */
export function emoteLine(m: MatchView, now: number): string {
	const e = m.emote;
	if (!e || now - e.at > EMOTE_MS) return "";
	return copy.emoteSaid({ name: m.s.seats[e.player]?.label ?? "", emote: e.text });
}

/** A spectator's look at board p, with Kraken's odds when it has them. */
export function watchLook(m: MatchView, p: P, heat: boolean) {
	const sunk = new Set(m.sunk[p].flatMap((s) => shipCells(s) ?? []));
	return (c: Cell): Look => {
		const shot = m.shots[p][cellName(c)];
		if (sunk.has(c)) return { glyph: g.sunk, tone: "sunk", label: "sunk" };
		if (shot === "hit" || shot === "sunk") return { glyph: g.hit, tone: "hit", label: "hit" };
		if (shot === "miss") return { glyph: g.miss, tone: "miss", label: "miss" };
		if (m.s.result?.reveal[p]?.layout?.some((s) => shipCells(s)?.includes(c)))
			return { glyph: g.ship, tone: "revealed", label: "ship" };
		return { glyph: g.water, tone: "water", label: "water", heat: heat ? m.heat?.[c] : undefined };
	};
}
