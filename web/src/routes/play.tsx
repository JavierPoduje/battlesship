import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { type KeyboardEvent, useEffect, useRef, useState } from "react";
import { Header } from "../components/Header";
import { LiveGames, Ticker } from "../components/Live";
import { Panel } from "../components/Panel";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { clockText, type State } from "../lib/game";
import { conn, useGame } from "../lib/socket";
import type { BotName, Mode, TimeControl } from "../proto/proto.gen";
import { Match } from "../screens/Match";
import styles from "../screens/screens.module.css";

type Search = { join?: string | undefined; watch?: string | undefined };

export const Route = createFileRoute("/play")({
	validateSearch: (s: Record<string, unknown>): Search => ({
		join: typeof s.join === "string" && /^[A-Za-z0-9]{4}$/.test(s.join) ? s.join.toUpperCase() : undefined,
		watch: typeof s.watch === "string" && /^[a-z0-9]{8}$/.test(s.watch) ? s.watch : undefined,
	}),
	component: Play,
});

function Play() {
	const st = useGame();
	const { join, watch } = Route.useSearch();
	useEffect(() => {
		if (join) conn.send({ t: "room.join", d: { code: join } });
		else if (watch) conn.send({ t: "spectate", d: { match: watch } });
	}, [join, watch]);
	const leave = () => conn.update((s) => ({ ...s, match: undefined, error: undefined }));

	let body = <Menu st={st} />;
	if (st.match) body = <Match m={st.match} onLeave={leave} />;
	else if (st.room) body = <Room st={st} />;
	else if (st.queue) body = <Queue st={st} />;

	return (
		<main className={styles.screen}>
			<Header />
			{body}
			{st.error && !st.match && (
				<p className={styles.error} role="alert">
					{st.error}
				</p>
			)}
		</main>
	);
}

const bots: [BotName, string][] = [
	["dinghy", copy.menuBotDinghy],
	["sonar", copy.menuBotSonar],
	["kraken", copy.menuBotKraken],
];

/** Up/down move between the menu's buttons, as in the terminal. */
function menuKeys(e: KeyboardEvent<HTMLElement>) {
	if (e.key !== "ArrowDown" && e.key !== "ArrowUp" && e.key !== "j" && e.key !== "k") return;
	const items = [...e.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)")];
	const i = items.indexOf(document.activeElement as HTMLButtonElement);
	const step = e.key === "ArrowDown" || e.key === "j" ? 1 : -1;
	items[(i + step + items.length) % items.length]?.focus();
	e.preventDefault();
}

function Menu({ st }: { st: State }) {
	const [mode, setMode] = useState<Mode>("classic");
	const [tc, setTc] = useState<TimeControl>("2+1");
	const [sub, setSub] = useState<"" | "bots" | "room">("");
	const [code, setCode] = useState("");

	useEffect(() => {
		const onKey = (e: globalThis.KeyboardEvent) => {
			if (e.target instanceof HTMLInputElement) return;
			if (e.key === "Tab" && e.shiftKey === false && e.target === document.body) {
				e.preventDefault();
				setMode((m) => (m === "classic" ? "salvo" : "classic"));
			} else if (e.key === "t") setTc((t) => (t === "2+1" ? "5+3" : "2+1"));
			else if (e.key === "Escape") setSub("");
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, []);

	// Focus the first choice whenever the menu changes, so keys work at once.
	const nav = useRef<HTMLElement>(null);
	const go = useNavigate();
	// biome-ignore lint/correctness/useExhaustiveDependencies: refocus when the submenu changes
	useEffect(() => nav.current?.querySelector("button")?.focus(), [sub]);

	const p = st.presence;
	return (
		<div className={styles.menu}>
			<Panel
				title={sub === "bots" ? copy.menuChooseBot : sub === "room" ? copy.menuRoom : copy.menuPlay}
				className={styles.play}
			>
				<nav ref={nav} onKeyDown={menuKeys}>
					{sub === "" && (
						<>
							<button
								type="button"
								className={styles.primary}
								onClick={() => conn.send({ t: "queue.join", d: { mode, tc, ranked: false } })}
							>
								{copy.menuQuickPlay}
							</button>
							<button
								type="button"
								onClick={() =>
									st.me?.guest
										? void go({ to: "/signin", search: { why: "ranked" } })
										: conn.send({ t: "queue.join", d: { mode, tc, ranked: true } })
								}
							>
								{copy.menuRanked}
							</button>
							<button type="button" onClick={() => setSub("bots")}>
								{copy.menuVsBot}
							</button>
							<button type="button" onClick={() => setSub("room")}>
								{copy.menuRoom}
							</button>
							<button type="button" onClick={() => void go({ to: "/top", search: { pool: mode } })}>
								{copy.menuLeaderboard}
							</button>
							<button type="button" onClick={() => void go({ to: "/rules" })}>
								{copy.helpLink}
							</button>
							{st.me && !st.me.guest && (
								<button
									type="button"
									onClick={() => void go({ to: "/u/$handle", params: { handle: st.me?.label ?? "" } })}
								>
									{copy.menuProfile}
								</button>
							)}
						</>
					)}
					{sub === "bots" &&
						bots.map(([bot, label]) => (
							<button
								key={bot}
								type="button"
								onClick={() => conn.send({ t: "bot.play", d: { mode, tc, bot } })}
							>
								{label}
							</button>
						))}
					{sub === "room" && (
						<>
							<button type="button" onClick={() => conn.send({ t: "room.create", d: { mode, tc } })}>
								{copy.menuRoomCreate}
							</button>
							<form
								className={styles.join}
								onSubmit={(e) => {
									e.preventDefault();
									conn.send({ t: "room.join", d: { code: code.toUpperCase() } });
								}}
							>
								<label>
									{copy.menuRoomJoin}
									<input
										value={code}
										onChange={(e) => setCode(e.target.value.replace(/[^a-z0-9]/gi, "").slice(0, 4))}
										placeholder="XK4P"
										autoComplete="off"
										spellCheck={false}
										aria-label={copy.roomCodeLabel}
									/>
								</label>
								<button type="submit" disabled={code.length !== 4}>
									{copy.keysJoin}
								</button>
							</form>
						</>
					)}
					{sub !== "" && (
						<button type="button" className={styles.back} onClick={() => setSub("")}>
							<kbd>esc</kbd> {copy.keysBack}
						</button>
					)}
				</nav>
				<fieldset className={styles.settings} aria-label={copy.menuSettings({ mode, tc })}>
					<div className={styles.choice}>
						<span>{copy.menuMode}</span>
						<div className={styles.seg}>
							{(["classic", "salvo"] as const).map((x) => (
								<button key={x} type="button" aria-pressed={mode === x} onClick={() => setMode(x)}>
									{x === "classic" ? "Classic" : "Salvo"}
								</button>
							))}
						</div>
					</div>
					<div className={styles.choice}>
						<span>{copy.menuClock}</span>
						<div className={styles.seg}>
							{(["2+1", "5+3"] as const).map((x) => (
								<button key={x} type="button" aria-pressed={tc === x} onClick={() => setTc(x)}>
									{x}
								</button>
							))}
						</div>
					</div>
					<p className={styles.help}>
						{mode === "classic" ? copy.menuModeClassic : copy.menuModeSalvo}{" "}
						{copy.menuClockHelp({ tc, min: tc.split("+")[0] ?? "", inc: tc.split("+")[1] ?? "" })}
					</p>
				</fieldset>
			</Panel>
			<Panel title={copy.menuAtSea} className={styles.side}>
				<p>
					<span className={styles.online}>{g.online}</span> {copy.presenceOnline({ count: p.online })}{" "}
					<span className={styles.muted}>
						·{" "}
						{copy.presenceTerminalShare({
							percent: p.online ? Math.round((100 * p.terminal) / p.online) : 0,
						})}
					</span>
				</p>
				<p>
					<span className={styles.atSea}>{g.atSea}</span> {copy.presenceAtSea({ count: p.atSea })}
				</p>
				<p>
					<span className={styles.muted}>{g.clock}</span> {copy.menuInQueue({ count: p.queue })}
				</p>
				<p className={styles.muted}>
					{copy.menuYou}: {st.me?.label ?? "…"}
					{st.me?.guest && (
						<>
							{" · "}
							<Link to="/signin">create an account</Link>
						</>
					)}
				</p>
			</Panel>
			<Panel title={copy.liveTitle} className={styles.side}>
				<LiveGames games={st.lobby} />
			</Panel>
			<Panel title={copy.tickerTitle} className={styles.side}>
				<Ticker items={st.ticker} />
			</Panel>
		</div>
	);
}

function Queue({ st }: { st: State }) {
	const q = st.queue;
	const [now, setNow] = useState(Date.now);
	useEffect(() => {
		const t = setInterval(() => setNow(Date.now()), 1000);
		return () => clearInterval(t);
	}, []);
	if (!q) return null;
	return (
		<Panel
			title={`${q.ranked ? copy.queueRanked : copy.queueQuick} · ${q.mode} · ${q.tc}`}
			className={styles.card}
		>
			<p aria-live="polite">{copy.queueSearching({ range: `±${q.window}`, rating: 1500 })}</p>
			<p className={styles.muted}>
				{copy.queueElapsed} {clockText(now - st.queueAt)} ·{" "}
				{copy.queueSearchingCount({ count: st.presence.queue })}
			</p>
			<div className={styles.actions}>
				<button type="button" onClick={() => conn.send({ t: "queue.leave", d: {} })}>
					<kbd>esc</kbd> {copy.keysLeaveQueue}
				</button>
			</div>
		</Panel>
	);
}

function Room({ st }: { st: State }) {
	const r = st.room;
	if (!r) return null;
	const link = `${location.origin}/play?join=${r.code}`;
	return (
		<Panel title={`${copy.roomTitle} · ${r.mode} · ${r.tc}`} className={styles.card}>
			<p className={styles.code}>{r.code}</p>
			<p>{copy.roomShare}</p>
			<p>
				<code className={styles.command}>
					{copy.appSshCommand} join {r.code}
				</code>
			</p>
			<p className={styles.muted}>
				or open <a href={link}>{link}</a>
			</p>
			<p className={styles.muted} aria-live="polite">
				{copy.roomWaiting}
			</p>
			<div className={styles.actions}>
				<button type="button" onClick={() => conn.send({ t: "queue.leave", d: {} })}>
					<kbd>esc</kbd> {copy.keysCloseRoom}
				</button>
			</div>
		</Panel>
	);
}
