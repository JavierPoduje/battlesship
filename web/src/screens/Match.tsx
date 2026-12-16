import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { Board, type Look } from "../components/Board";
import { Emotes, emoteLine } from "../components/Live";
import { Panel } from "../components/Panel";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { type Cell, cellName, fits, KINDS, LENGTH, parseCell, shipCells, verifyFleet } from "../lib/fleet";
import {
	clockText,
	heatBoard,
	left,
	type MatchView,
	mine,
	myTurn,
	opp,
	type P,
	type Verify,
} from "../lib/game";
import { conn } from "../lib/socket";
import type { Ship, ShipKind } from "../proto/proto.gen";
import { EMOTE_NAMES } from "../proto/proto.gen";
import styles from "./screens.module.css";

const shipName: Record<ShipKind, string> = {
	carrier: copy.shipCarrier,
	dreadnought: copy.shipDreadnought,
	cruiser: copy.shipCruiser,
	submarine: copy.shipSubmarine,
	destroyer: copy.shipDestroyer,
};

/** Re-renders every second so clocks count down between server updates. */
function useNow(): number {
	const [now, setNow] = useState(Date.now);
	useEffect(() => {
		const t = setInterval(() => setNow(Date.now()), 250);
		return () => clearInterval(t);
	}, []);
	return now;
}

/** Keys a focused control needs for itself. */
const isTyping = (e: KeyboardEvent) =>
	e.target instanceof HTMLInputElement ||
	(e.target instanceof HTMLButtonElement && (e.key === "Enter" || e.key === " "));

export function Match({ m, onLeave }: { m: MatchView; onLeave: () => void }) {
	const now = useNow();
	const me = m.s.you;
	const [placing, setPlacing] = useState<Ship[]>([]);
	const [cursor, setCursor] = useState<Cell>(0);
	const [dir, setDir] = useState<"h" | "v">("h");
	const [aim, setAim] = useState<Cell>(44);
	const [targets, setTargets] = useState<Cell[]>([]);
	const [confirmResign, setConfirmResign] = useState(false);
	const [firing, setFiring] = useState(false); // a volley is on its way: no second one
	const verified = useVerify(m);

	const submitted = me >= 0 && m.s.placed[mine(m)];
	const canPlace = m.s.phase === "placement" && me >= 0 && !submitted && m.s.controller;
	const turn = myTurn(m);
	const nextKind = KINDS[placing.length];
	const ghost: Ship | undefined = nextKind && { kind: nextKind, bow: cellName(cursor), dir };

	// A new turn clears half-built volleys.
	const turnKey = `${m.s.turn}:${Object.keys(m.shots[opp(m)]).length}`;
	// biome-ignore lint/correctness/useExhaustiveDependencies: reset on turn change only
	useEffect(() => setTargets([]), [turnKey]);
	// A landed volley or an error (which replaces the message line) unlocks firing.
	// biome-ignore lint/correctness/useExhaustiveDependencies: reset on these changes only
	useEffect(() => setFiring(false), [turnKey, m.msg]);

	const place = (c: Cell) => {
		if (!canPlace || !nextKind) return;
		const s: Ship = { kind: nextKind, bow: cellName(c), dir };
		if (!fits(s, placing)) return;
		const next = [...placing, s];
		setPlacing(next);
		if (next.length === KINDS.length) conn.send({ t: "place.submit", d: { layout: next } });
	};
	const auto = () => canPlace && conn.send({ t: "place.submit", d: { layout: [] } });
	const undo = () => {
		const last = placing.at(-1);
		if (!last) return;
		setPlacing(placing.slice(0, -1));
		setCursor(parseCell(last.bow) ?? 0);
		setDir(last.dir);
	};
	const fire = (c: Cell) => {
		if (!turn || firing || m.shots[opp(m)][cellName(c)]) return;
		if (targets.includes(c)) return setTargets(targets.filter((t) => t !== c));
		const next = [...targets, c];
		if (next.length < m.s.volley) return setTargets(next);
		setTargets([]);
		setFiring(true);
		conn.send({ t: "fire", d: { cells: next.map(cellName) } });
	};

	// The terminal's keys, everywhere on the page.
	useEffect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (isTyping(e) || e.metaKey || e.ctrlKey || e.altKey) return;
			if (m.s.phase === "finished") {
				if (e.key === "Escape") onLeave();
				if (e.key === "n") {
					conn.send({ t: "queue.join", d: { mode: m.s.mode, tc: m.s.tc, ranked: m.s.rated } });
					onLeave();
				}
				return;
			}
			const emote = me >= 0 ? EMOTE_NAMES[Number(e.key) - 1] : undefined;
			if (emote && !confirmResign) {
				conn.send({ t: "emote", d: { emote } });
				return;
			}
			if (confirmResign) {
				setConfirmResign(false);
				if (e.key === "y") conn.send({ t: "resign", d: {} });
				return;
			}
			if (m.s.phase === "placement" && canPlace) {
				if (e.key === "r") setDir((d) => (d === "h" ? "v" : "h"));
				else if (e.key === "a") auto();
				else if (e.key === "Backspace") undo();
			} else if (m.s.phase === "battle" && e.key === "r" && me >= 0) {
				setConfirmResign(true);
			} else if (e.key === "Escape" && me < 0) {
				onLeave();
			}
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	});

	const sunkCells = (p: P) => new Set(m.sunk[p].flatMap((s) => shipCells(s) ?? []));
	const look =
		(p: P) =>
		(c: Cell): Look => {
			const name = cellName(c);
			const shot = m.shots[p][name];
			if (sunkCells(p).has(c)) return { glyph: g.sunk, tone: "sunk", label: "sunk" };
			if (shot === "hit" || shot === "sunk") return { glyph: g.hit, tone: "hit", label: "hit" };
			if (shot === "miss") return { glyph: g.miss, tone: "miss", label: "miss" };
			if (p === opp(m) && turn && targets.includes(c))
				return { glyph: g.splash3, tone: "target", label: "target" };
			if (p === mine(m) && canPlace) {
				if (ghost && shipCells(ghost)?.includes(c)) {
					const ok = fits(ghost, placing);
					return { glyph: g.ship, tone: ok ? "ghost" : "bad", label: ok ? "placing" : "blocked" };
				}
				if (placing.some((s) => shipCells(s)?.includes(c)))
					return { glyph: g.ship, tone: "ship", label: "ship" };
			} else if (p === mine(m) && m.own?.some((s) => shipCells(s)?.includes(c))) {
				return { glyph: g.ship, tone: "ship", label: "ship" };
			}
			const reveal = m.s.result?.reveal[p]?.layout;
			if (reveal?.some((s) => shipCells(s)?.includes(c)))
				return { glyph: g.ship, tone: "revealed", label: "ship" };
			return {
				glyph: g.water,
				tone: "water",
				label: "water",
				heat: p === heatBoard(m) ? m.heat?.[c] : undefined,
			};
		};

	const titleText = (p: P) => {
		if (me < 0) return copy.boardNamed({ name: m.s.seats[p].label });
		if (p === me) return copy.boardYours;
		return m.s.phase === "finished" ? copy.boardTheirs : copy.boardEnemy;
	};
	// A spectator sees whose board is whose, the name in the brand colour.
	const title = (p: P) =>
		me < 0 ? (
			<>
				<span className={styles.name}>{m.s.seats[p].label}</span>
				{copy.boardNamed({ name: "" })}
			</>
		) : (
			titleText(p)
		);

	let line = m.msg;
	if (confirmResign) line = "Resign this game? y yes · n no";
	else if (turn && m.s.volley > 1)
		line = copy.matchSalvoTargets({ count: targets.length, total: m.s.volley });
	else if (!line && m.s.phase === "placement") line = submitted ? copy.placementReady : copy.placementHint;

	const ownBoard = (
		<Panel title={title(mine(m))} label={titleText(mine(m))} className={styles.boardPanel}>
			<Board
				label={titleText(mine(m))}
				look={look(mine(m))}
				cursor={canPlace ? cursor : undefined}
				onCursor={canPlace ? setCursor : undefined}
				onActivate={canPlace ? place : undefined}
				onRotate={canPlace ? () => setDir((d) => (d === "h" ? "v" : "h")) : undefined}
			/>
		</Panel>
	);

	return (
		<div className={styles.match} data-phase={m.s.phase}>
			<p className={styles.matchHead}>
				{m.s.mode} · {m.s.rated ? copy.matchRated : copy.matchCasual} · {m.s.tc}
				{m.s.phase === "placement" && m.s.placeBy ? (
					<span className={styles.deploy}>
						{" "}
						{g.clock}{" "}
						{copy.placementDeployBy({
							time: clockText(Math.max(0, m.s.placeBy - m.s.clock.serverNow - (now - m.clockAt))),
						})}
					</span>
				) : null}
			</p>
			{m.s.phase === "battle" && me >= 0 && (
				<p className={styles.turn} data-yours={turn || undefined} aria-live="polite">
					{turn ? copy.turnBannerYours : copy.turnBannerTheirs({ name: m.s.seats[opp(m)].label })}
				</p>
			)}
			<div className={styles.boards}>
				{m.s.phase === "placement" ? (
					<>
						{ownBoard}
						<FleetPanel
							placing={placing}
							submitted={submitted}
							canPlace={canPlace}
							enemyReady={m.s.placed[opp(m)]}
							enemy={m.s.seats[opp(m)]}
							onRotate={() => setDir((d) => (d === "h" ? "v" : "h"))}
							onAuto={auto}
							onUndo={undo}
						/>
					</>
				) : (
					<>
						{ownBoard}
						<Panel
							title={title(opp(m))}
							label={titleText(opp(m))}
							className={turn ? `${styles.boardPanel} ${styles.target}` : styles.boardPanel}
						>
							<Board
								label={titleText(opp(m))}
								look={look(opp(m))}
								cursor={turn ? aim : undefined}
								onCursor={turn ? setAim : undefined}
								onActivate={turn ? fire : undefined}
							/>
						</Panel>
						{m.s.phase === "finished" ? (
							<ResultPanel m={m} verified={verified} onLeave={onLeave} />
						) : (
							<SidePanel
								m={m}
								now={now}
								confirm={confirmResign}
								onResign={me >= 0 ? setConfirmResign : undefined}
							/>
						)}
					</>
				)}
			</div>
			<p className={styles.line} aria-live="polite">
				{line && (
					<>
						<span className={styles.pointer}>{g.pointer}</span> {line}
					</>
				)}
			</p>
			{emoteLine(m, now) && (
				<p className={styles.muted} aria-live="polite">
					{emoteLine(m, now)}
				</p>
			)}
			{heatBoard(m) !== undefined && m.s.phase !== "finished" && (
				<p className={styles.legend}>{copy.liveHeat({ name: m.s.seats[heatBoard(m) ?? 0].label })}</p>
			)}
			{me >= 0 && <Emotes />}
			{/* the exhibition is never saved, so it has no replay */}
			{m.s.phase === "finished" && !m.s.exhibition && (
				<p className={styles.muted}>
					<Link to="/g/$id" params={{ id: m.s.match }}>
						{copy.endReplay({ id: m.s.match })}
					</Link>
				</p>
			)}
		</div>
	);
}

function FleetPanel(p: {
	placing: Ship[];
	submitted: boolean;
	canPlace: boolean;
	enemyReady: boolean;
	enemy: { label: string; rating?: number };
	onRotate: () => void;
	onAuto: () => void;
	onUndo: () => void;
}) {
	return (
		<Panel title={copy.boardYourFleet} className={styles.side}>
			<ul className={styles.fleet}>
				{KINDS.map((k, i) => (
					<li key={k} data-current={(!p.submitted && i === p.placing.length) || undefined}>
						<span>{shipName[k]}</span>
						<span className={styles.ships}>{Array(LENGTH[k]).fill(g.ship).join(" ")}</span>
						<span className={styles.status}>
							{p.submitted || i < p.placing.length
								? g.verified
								: i === p.placing.length
									? copy.placementPlacing
									: ""}
						</span>
					</li>
				))}
			</ul>
			{p.canPlace && (
				<div className={styles.actions}>
					<button type="button" onClick={p.onRotate}>
						<kbd>r</kbd> {copy.keysRotate}
					</button>
					<button type="button" onClick={p.onAuto}>
						<kbd>a</kbd> {copy.keysAuto}
					</button>
					<button type="button" onClick={p.onUndo} disabled={p.placing.length === 0}>
						<kbd>⌫</kbd> {copy.keysUndo}
					</button>
				</div>
			)}
			<p className={styles.muted}>
				{copy.placementEnemy}: {p.enemy.label} {p.enemy.rating ?? ""} ·{" "}
				{p.enemyReady ? `${g.verified} ${copy.placementDeployed}` : copy.placementDeploying}
			</p>
		</Panel>
	);
}

function SidePanel({
	m,
	now,
	confirm,
	onResign,
}: {
	m: MatchView;
	now: number;
	confirm: boolean;
	onResign?: ((open: boolean) => void) | undefined;
}) {
	const sunk = new Set(m.sunk[opp(m)].map((s) => s.kind));
	return (
		<Panel title={copy.matchPlayers} className={styles.side}>
			<ul className={styles.players}>
				{[mine(m), opp(m)].map((p) => {
					const ms = left(m, p, now);
					const tone = m.s.clock.running === p ? (ms < 10_000 ? "low" : "running") : "idle";
					const seat = m.s.seats[p];
					return (
						<li key={p} data-turn={(m.s.phase === "battle" && m.s.turn === p) || undefined}>
							<span className={styles.pointer} aria-hidden="true">
								{m.s.turn === p ? g.pointer : " "}
							</span>
							<span>
								{seat.label}
								{p === m.s.you ? " (you)" : ""}
							</span>
							{!m.s.online[p] && seat.client !== "bot" && <span className={styles.muted}>(away)</span>}{" "}
							<span className={styles.muted}>{seat.rating ?? ""}</span>
							<span className={styles.clock} data-tone={tone}>
								{g.clock} {clockText(ms)}
							</span>
						</li>
					);
				})}
			</ul>
			{m.s.viewers > 0 && <p className={styles.muted}>{copy.matchWatching({ count: m.s.viewers })}</p>}
			<p className={styles.muted}>
				{m.s.you < 0 ? copy.boardNamedFleet({ name: m.s.seats[opp(m)].label }) : copy.boardTheirFleet}
			</p>
			<ul className={styles.fleet}>
				{KINDS.map((k) => (
					<li key={k} data-sunk={sunk.has(k) || undefined}>
						<span>{shipName[k]}</span>
						<span className={styles.ships}>{(sunk.has(k) ? g.sunk : g.ship).repeat(LENGTH[k])}</span>
						<span className={styles.status}>{sunk.has(k) ? copy.shipSunk : ""}</span>
					</li>
				))}
			</ul>
			{onResign && m.s.controller && (
				<div className={styles.actions}>
					{confirm ? (
						<>
							<button
								type="button"
								onClick={() => {
									onResign(false);
									conn.send({ t: "resign", d: {} });
								}}
							>
								<kbd>y</kbd> yes, resign
							</button>
							<button type="button" onClick={() => onResign(false)}>
								<kbd>n</kbd> keep fighting
							</button>
						</>
					) : (
						<button type="button" onClick={() => onResign(true)}>
							<kbd>r</kbd> {copy.keysResign}
						</button>
					)}
				</div>
			)}
		</Panel>
	);
}

export const reasons = {
	sunk: copy.endReasonSunk,
	resign: copy.endReasonResign,
	timeout: copy.endReasonTimeout,
	abandon: copy.endReasonAbandon,
	abort: copy.endReasonAbort,
};

function ResultPanel({
	m,
	verified,
	onLeave,
}: {
	m: MatchView;
	verified: [Verify, Verify];
	onLeave: () => void;
}) {
	const r = m.s.result;
	if (!r) return null;
	const me = m.s.you;
	let title: string = copy.endOver;
	let line: string = copy.endReasonAbort;
	if (r.winner >= 0 && me < 0) line = copy.endWonBy({ name: m.s.seats[r.winner]?.label ?? "" });
	else if (r.winner >= 0 && r.winner === me) [title, line] = [copy.endVictory, copy.endWin];
	else if (r.winner >= 0) [title, line] = [copy.endDefeat, copy.endLoss];
	const shots = Object.values(m.shots[opp(m)]);
	const hits = shots.filter((s) => s !== "miss").length;
	const checked = ([0, 1] as const).filter((p) => (r.reveal[p]?.layout.length ?? 0) > 0 && m.s.commits[p]);
	const bad = checked.some((p) => verified[p] === "bad");
	const ok = checked.length > 0 && checked.every((p) => verified[p] === "ok");
	return (
		<Panel title={title} className={styles.side}>
			<p>{line}</p>
			<p className={styles.muted}>{reasons[r.reason]}</p>
			<ul className={styles.players}>
				{[mine(m), opp(m)].map((p) => {
					const seat = m.s.seats[p];
					const d = r.deltas[p] ?? 0;
					return (
						<li key={p}>
							<span>{seat.label}</span>{" "}
							{r.rated && seat.rating ? (
								<>
									<CountUp from={seat.rating} to={seat.rating + d} />{" "}
									<span className={d < 0 ? styles.down : styles.up}>
										{d < 0 ? "▼" : "▲"}
										{Math.abs(d)}
									</span>
								</>
							) : (
								<span className={styles.muted}>{copy.youUnrated}</span>
							)}
						</li>
					);
				})}
			</ul>
			{me >= 0 && (
				<p className={styles.muted}>
					{copy.endShots} {shots.length} · {copy.endAccuracy}{" "}
					{shots.length ? Math.round((100 * hits) / shots.length) : 0}%
				</p>
			)}
			{bad && <p className={styles.down}>{copy.endVerifyFailed}</p>}
			{ok && (
				<p className={styles.verified}>
					{g.verified} {copy.endVerified}
				</p>
			)}
			<div className={styles.actions}>
				{me >= 0 && (
					<button
						type="button"
						onClick={() => {
							conn.send({ t: "queue.join", d: { mode: m.s.mode, tc: m.s.tc, ranked: m.s.rated } });
							onLeave();
						}}
					>
						<kbd>n</kbd> {copy.keysNewGame}
					</button>
				)}
				<button type="button" onClick={onLeave}>
					<kbd>esc</kbd> {copy.keysMenu}
				</button>
			</div>
		</Panel>
	);
}

/** Checks both revealed fleets against their commitments, in the browser. */
function useVerify(m: MatchView): [Verify, Verify] {
	const [v, setV] = useState<[Verify, Verify]>(["unknown", "unknown"]);
	const r = m.s.result;
	const commits = m.s.commits;
	useEffect(() => {
		if (!r) return;
		let live = true;
		void Promise.all(
			([0, 1] as const).map(async (p): Promise<Verify> => {
				const rev = r.reveal[p];
				if (!rev?.layout.length || !commits[p]) return "unknown";
				return (await verifyFleet(rev.layout, rev.salt, commits[p])) ? "ok" : "bad";
			}),
		).then((res) => live && setV([res[0] ?? "unknown", res[1] ?? "unknown"]));
		return () => {
			live = false;
		};
	}, [r, commits]);
	return v;
}

/** The new rating counts up (or down) from the old one, in brass. */
function CountUp({ from, to }: { from: number; to: number }) {
	const [shown, setShown] = useState(from);
	useEffect(() => {
		if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
			setShown(to);
			return;
		}
		const start = performance.now();
		let raf = 0;
		const tick = (now: number) => {
			const t = Math.min(1, (now - start) / 900);
			setShown(Math.round(from + (to - from) * (1 - (1 - t) ** 3)));
			if (t < 1) raf = requestAnimationFrame(tick);
		};
		raf = requestAnimationFrame(tick);
		return () => cancelAnimationFrame(raf);
	}, [from, to]);
	return <span className={styles.brass}>{shown}</span>;
}
