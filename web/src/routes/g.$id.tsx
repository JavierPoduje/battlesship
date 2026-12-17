import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { Board, type Look } from "../components/Board";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { ReportLink } from "../components/ReportLink";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { api } from "../lib/api";
import { type Cell, cellName, shipCells } from "../lib/fleet";
import type { Replay } from "../proto/proto.gen";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/g/$id")({ component: ReplayPage });

const reasons: Record<string, string> = {
	sunk: copy.endReasonSunk,
	resign: copy.endReasonResign,
	timeout: copy.endReasonTimeout,
	abandon: copy.endReasonAbandon,
	abort: copy.endReasonAbort,
};

/** A finished game, volley by volley, both fleets showing. */
function ReplayPage() {
	const { id } = Route.useParams();
	const q = useQuery({ queryKey: ["replay", id], queryFn: () => api<Replay>(`games/${id}`), retry: false });
	const r = q.data;
	const n = r?.volleys.length ?? 0;
	const [step, setStep] = useState<number | undefined>(undefined);
	const at = Math.min(step ?? n, n); // opens on the final position

	useEffect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.target instanceof HTMLInputElement) return;
			const next = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: n }[e.key];
			if (next === undefined) return;
			e.preventDefault();
			setStep(Math.max(0, Math.min(n, next)));
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [at, n]);

	if (q.error)
		return (
			<main className={styles.screen}>
				<Header />
				<Panel title={copy.replayTitle} className={styles.card}>
					<p>{q.error.message}</p>
					<p>
						<ReportLink />
					</p>
				</Panel>
			</main>
		);
	if (!r) return null;

	const look = (p: 0 | 1) => {
		const shots = new Map<string, string>();
		const sunk = new Set<Cell>();
		for (const v of r.volleys.slice(0, at)) {
			if (v.player === p) continue; // shots land on the other board
			for (const s of v.shots) {
				shots.set(s.cell, s.result);
				if (s.sunk) for (const c of shipCells(s.sunk) ?? []) sunk.add(c);
			}
		}
		const fleet = new Set(r.result.reveal[p].layout.flatMap((s) => shipCells(s) ?? []));
		return (c: Cell): Look => {
			const shot = shots.get(cellName(c));
			if (sunk.has(c)) return { glyph: g.sunk, tone: "sunk", label: "sunk" };
			if (shot === "hit" || shot === "sunk") return { glyph: g.hit, tone: "hit", label: "hit" };
			if (shot === "miss") return { glyph: g.miss, tone: "miss", label: "miss" };
			if (fleet.has(c)) return { glyph: g.ship, tone: "revealed", label: "ship" };
			return { glyph: g.water, tone: "water", label: "water" };
		};
	};
	const v = at > 0 ? r.volleys[at - 1] : undefined;
	const winner = r.result.winner >= 0 ? r.seats[r.result.winner as 0 | 1].label : undefined;
	return (
		<main className={styles.screen}>
			<Header />
			<div className={styles.boards}>
				{([0, 1] as const).map((p) => (
					<Panel key={p} title={copy.boardNamed({ name: r.seats[p].label })} className={styles.boardPanel}>
						<Board label={copy.boardNamed({ name: r.seats[p].label })} look={look(p)} />
					</Panel>
				))}
				<Panel title={copy.replayTitle} className={styles.side}>
					<p aria-live="polite">
						{copy.replayStep({ n: at, total: n })}
						<br />
						<span className={styles.muted}>
							{v
								? `${r.seats[v.player as 0 | 1].label}: ${v.shots.map((s) => `${s.cell} ${s.result}`).join(", ")}`
								: copy.replayDeployed}
						</span>
					</p>
					<input
						type="range"
						min={0}
						max={n}
						value={at}
						aria-label="Volley"
						onChange={(e) => setStep(Number(e.target.value))}
						className={styles.slider}
					/>
					<div className={styles.actions}>
						<button type="button" onClick={() => setStep(0)} aria-label="First volley">
							⏮
						</button>
						<button type="button" onClick={() => setStep(Math.max(0, at - 1))} aria-label="Previous volley">
							◀
						</button>
						<button type="button" onClick={() => setStep(Math.min(n, at + 1))} aria-label="Next volley">
							▶
						</button>
						<button type="button" onClick={() => setStep(n)} aria-label="Last volley">
							⏭
						</button>
					</div>
					{at === n && (
						<p>
							{winner ? copy.endWonBy({ name: winner }) : copy.endOver}
							<br />
							<span className={styles.muted}>{reasons[r.result.reason]}</span>
						</p>
					)}
					<p className={styles.muted}>
						{r.mode} · {r.tc} · {r.rated ? "rated" : "unrated"}
					</p>
					{([0, 1] as const).map((p) => {
						const { label, client } = r.seats[p];
						// Callsigns link to profiles; guests, bots and deleted captains have none.
						return client !== "bot" &&
							/^[a-z][a-z0-9_-]{2,15}$/.test(label) &&
							!label.startsWith("guest-") ? (
							<p key={p}>
								<Link to="/u/$handle" params={{ handle: label }}>
									{label}
								</Link>
							</p>
						) : null;
					})}
				</Panel>
			</div>
		</main>
	);
}
