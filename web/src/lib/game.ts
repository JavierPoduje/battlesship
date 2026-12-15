import { copy } from "../design/tokens.gen";
import type {
	Clock,
	Hello,
	Identity,
	LiveGame,
	Lobby,
	MatchEvent,
	MatchSnapshot,
	Presence,
	QueueStatus,
	RoomStatus,
	Ship,
	Shot,
	Ticker,
	TickerItem,
} from "../proto/proto.gen";
import { parseCell, shipCells } from "./fleet";

/** A server envelope, as it arrives. */
export type ServerEnvelope = { v: number; t: string; seq?: number; d?: unknown };

export type ShotResult = Shot["result"];

/**
 * This browser's picture of one match, built only from the snapshot and the
 * events the server sent: the same fold the terminal client does
 * (internal/tui/match.go).
 */
export type MatchView = {
	s: MatchSnapshot;
	shots: [Record<string, ShotResult>, Record<string, ShotResult>];
	sunk: [Ship[], Ship[]];
	own?: Ship[] | undefined;
	/** Local time (ms) the clock in s arrived. */
	clockAt: number;
	msg: string;
	/** Per seat: unknown, verified, or failed. */
	verified: [Verify, Verify];
	/** Spectators of Kraken: its odds per cell of the board it attacks, 0–99. */
	heat?: number[] | undefined;
	/** The last quick message, and when it arrived (local ms). */
	emote?: { player: number; text: string; at: number } | undefined;
};
export type Verify = "unknown" | "ok" | "bad";

export type State = {
	conn: "connecting" | "online" | "offline";
	me?: Identity | undefined;
	presence: Presence;
	queue?: QueueStatus | undefined;
	queueAt: number;
	room?: RoomStatus | undefined;
	match?: MatchView | undefined;
	error?: string | undefined;
	lastSeq: number;
	/** serverNow − clientNow, ms. */
	offset: number;
	/** Live games, for watching. */
	lobby: LiveGame[];
	/** Recent results, newest first. */
	ticker: TickerItem[];
};

export const initial: State = {
	conn: "connecting",
	presence: { online: 0, terminal: 0, web: 0, atSea: 0, queue: 0 },
	queueAt: 0,
	lastSeq: 0,
	offset: 0,
	lobby: [],
	ticker: [],
};

const shipName = (s: Ship) =>
	({
		carrier: copy.shipCarrier,
		dreadnought: copy.shipDreadnought,
		cruiser: copy.shipCruiser,
		submarine: copy.shipSubmarine,
		destroyer: copy.shipDestroyer,
	})[s.kind];

/** A seat: 0 or 1. */
export type P = 0 | 1;

/** The board viewer attacks (seat 1 for spectators) and the one they own. */
export const opp = (m: MatchView): P => (m.s.you === 1 ? 0 : 1);
export const mine = (m: MatchView): P => (m.s.you === 1 ? 1 : 0);
/** The board Kraken attacks, when the server shades it with Kraken's odds. */
export const heatBoard = (m: MatchView): P | undefined => {
	const k = m.s.seats.findIndex((s) => s.client === "bot" && s.label === "kraken");
	return k < 0 || !m.heat ? undefined : k === 0 ? 1 : 0;
};
export const myTurn = (m: MatchView) =>
	m.s.phase === "battle" && m.s.you >= 0 && m.s.turn === m.s.you && m.s.controller;

function addShots(m: MatchView, board: P, shots: readonly Shot[] | undefined) {
	const marks = { ...m.shots[board] };
	const sunk = [...(m.sunk[board] ?? [])];
	for (const sh of shots ?? []) {
		marks[sh.cell] = sh.result;
		if (sh.sunk) sunk.push(sh.sunk);
	}
	m.shots = board === 0 ? [marks, m.shots[1]] : [m.shots[0], marks];
	m.sunk = board === 0 ? [sunk, m.sunk[1]] : [m.sunk[0], sunk];
}

export function fromSnapshot(s: MatchSnapshot, now: number): MatchView {
	const m: MatchView = {
		s,
		shots: [{}, {}],
		sunk: [[], []],
		own: s.own,
		heat: s.heat,
		clockAt: now,
		msg: "",
		verified: ["unknown", "unknown"],
	};
	for (const p of [0, 1] as const) {
		addShots(m, p, s.boards[p]?.shots);
		m.sunk[p] = [...(m.sunk[p] ?? []), ...(s.boards[p]?.sunk ?? [])].filter(
			(x, i, all) => all.findIndex((y) => y.kind === x.kind) === i,
		);
	}
	m.msg = turnLine(m);
	return m;
}

export function turnLine(m: MatchView): string {
	if (m.s.you < 0 || m.s.phase !== "battle") return "";
	return m.s.turn === m.s.you ? copy.turnYours : copy.turnTheirs({ name: m.s.seats[opp(m)].label });
}

function shotLine(m: MatchView, e: MatchEvent): string {
	const shots = e.shots ?? [];
	if (shots.length === 0) return turnLine(m);
	const rank = { miss: 0, hit: 1, sunk: 2 };
	const sh = shots.reduce((a, b) => (rank[b.result] > rank[a.result] ? b : a));
	const ship = sh.sunk ? shipName(sh.sunk) : "";
	const mineFired = e.player === m.s.you || (m.s.you < 0 && e.player === 0);
	if (mineFired) {
		if (sh.result === "sunk") return copy.shotSunk({ cell: sh.cell, ship });
		return sh.result === "hit" ? copy.shotHit({ cell: sh.cell }) : copy.shotMiss({ cell: sh.cell });
	}
	if (sh.result === "sunk") return copy.shotIncomingSunk({ ship });
	if (sh.result === "hit") {
		const c = parseCell(sh.cell);
		const hit = m.own?.find((s) => c !== undefined && shipCells(s)?.includes(c));
		return copy.shotIncomingHit({ ship: hit ? shipName(hit) : "ship", cell: sh.cell });
	}
	return copy.shotIncomingMiss({ cell: sh.cell });
}

/** Applies one match event. Returns a new view; the old one is untouched. */
export function applyEvent(prev: MatchView, e: MatchEvent, now: number): MatchView {
	const m: MatchView = { ...prev, s: { ...prev.s } };
	const setClock = (c?: Clock) => {
		if (c) {
			m.s.clock = c;
			m.clockAt = now;
		}
	};
	switch (e.kind) {
		case "placed": {
			const placed: [boolean, boolean] = [...m.s.placed];
			placed[e.player] = true;
			m.s.placed = placed;
			if (e.player === m.s.you && e.layout) m.own = e.layout;
			break;
		}
		case "battle_started":
			m.s.phase = "battle";
			m.s.turn = e.turn;
			m.s.volley = e.volley;
			if (e.commits) m.s.commits = e.commits;
			setClock(e.clock);
			m.msg = turnLine(m);
			break;
		case "volley":
			addShots(m, e.player === 0 ? 1 : 0, e.shots);
			m.s.turn = e.turn;
			m.s.volley = e.volley;
			setClock(e.clock);
			m.msg = shotLine(m, e);
			m.heat = e.heat;
			break;
		case "suspended":
			setClock(e.clock);
			m.msg = copy.connRestarting;
			break;
		case "resumed":
			setClock(e.clock);
			m.msg = turnLine(m);
			break;
		case "controller":
			if (e.controller !== undefined) {
				m.s.controller = e.controller;
				m.msg = e.controller ? turnLine(m) : copy.matchReadOnly;
			}
			break;
		case "presence":
			if (e.online) {
				m.s.online = e.online;
				const o = opp(m);
				if (m.s.you >= 0 && !e.online[o] && m.s.phase !== "finished") {
					m.msg = copy.connOpponentLeft({ name: m.s.seats[o].label, time: clockText(left(m, o, now)) });
				}
			}
			break;
		case "emote":
			if (e.emote) m.emote = { player: e.player, text: e.emote, at: now };
			break;
		case "finished":
			m.s.phase = "finished";
			m.heat = undefined;
			if (e.result) m.s.result = e.result;
			setClock(e.clock);
			m.msg = "";
			break;
	}
	return m;
}

/** Player p's remaining time now, counting down locally from the last clock. */
export function left(m: MatchView, p: number, now: number): number {
	let ms = m.s.clock.left[p] ?? 0;
	if (m.s.clock.running === p && m.s.phase === "battle") ms -= now - m.clockAt;
	return Math.max(ms, 0);
}

export function clockText(ms: number): string {
	const s = Math.round(ms / 1000);
	return `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
}

/** How many results the ticker keeps. */
const TICKER = 8;

/** Applies one server envelope to the client state. */
export function reduce(st: State, env: ServerEnvelope, now: number): State {
	const d = env.d as never;
	const lastSeq = env.seq ? Math.max(st.lastSeq, env.seq) : st.lastSeq;
	switch (env.t) {
		case "hello": {
			const h = d as Hello;
			return { ...st, conn: "online", me: h.you, offset: h.serverNow - now, error: undefined };
		}
		case "pong":
			return st;
		case "presence":
			return { ...st, presence: d as Presence };
		case "lobby.games":
			return { ...st, lobby: (d as Lobby).games };
		case "ticker":
			return { ...st, ticker: [...[...(d as Ticker).items].reverse(), ...st.ticker].slice(0, TICKER) };
		case "queue.status": {
			const q = d as QueueStatus;
			if (!q.searching) return { ...st, queue: undefined, room: undefined };
			return { ...st, queue: q, queueAt: st.queue ? st.queueAt : now - q.waitingMs, room: undefined };
		}
		case "room.status":
			return { ...st, room: d as RoomStatus, queue: undefined };
		case "match.snapshot": {
			const s = d as MatchSnapshot;
			const m = fromSnapshot(s, now);
			if (st.queue && !st.queue.ranked && s.seats.some((x, i) => i !== s.you && x.client === "bot")) {
				m.msg = copy.queueBotFallback;
			}
			return { ...st, match: m, queue: undefined, room: undefined, error: undefined, lastSeq: s.seq };
		}
		case "match.event": {
			const e = d as MatchEvent;
			if (!st.match || st.match.s.match !== e.match) return st;
			return { ...st, match: applyEvent(st.match, e, now), lastSeq };
		}
		case "error": {
			const msg = (d as { message: string }).message;
			return st.match ? { ...st, error: msg, match: { ...st.match, msg } } : { ...st, error: msg };
		}
	}
	return st;
}
