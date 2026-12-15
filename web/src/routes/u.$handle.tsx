import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { useState } from "react";
import { Header } from "../components/Header";
import { Heatmap } from "../components/Heatmap";
import { Panel } from "../components/Panel";
import { RatingGraph } from "../components/RatingGraph";
import { copy } from "../design/tokens.gen";
import { api } from "../lib/api";
import type { Mode, Profile } from "../proto/proto.gen";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/u/$handle")({ component: ProfilePage });

function ProfilePage() {
	const { handle } = Route.useParams();
	const q = useQuery({
		queryKey: ["profile", handle],
		queryFn: () => api<Profile>(`players/${handle}`),
		retry: false,
	});
	const [pool, setPool] = useState<Mode>("classic");
	const p = q.data;
	return (
		<main className={styles.screen}>
			<Header />
			{q.error && (
				<Panel title="PROFILE" className={styles.card}>
					<p>{copy.profileNotFound({ name: handle })}</p>
				</Panel>
			)}
			{p && (
				<div className={styles.account}>
					<Panel title={p.handle.toUpperCase()} className={styles.side}>
						{p.pools.length === 0 && <p className={styles.muted}>{copy.profileUnrated}</p>}
						<ul className={styles.list}>
							{p.pools.map((s) => (
								<li key={s.pool}>
									<button
										type="button"
										className={styles.inline}
										aria-pressed={s.pool === pool}
										onClick={() => setPool(s.pool)}
									>
										{s.pool}
									</button>{" "}
									<strong>
										{s.rating}
										{s.provisional ? "?" : ""}
									</strong>{" "}
									<span className={styles.muted}>
										{s.wins}W {s.losses}L{s.rank ? ` · #${s.rank}` : ""}
									</span>
								</li>
							))}
						</ul>
						<RatingGraph points={p.pools.find((s) => s.pool === pool)?.history ?? []} />
						<p className={styles.muted}>
							{p.games > 0
								? copy.profileGames({ games: p.games, accuracy: p.accuracy, shots: p.shotsToWin.toFixed(1) })
								: copy.profileNoGames}
						</p>
					</Panel>
					<Panel title={copy.profileFirstShots} className={styles.side}>
						<Heatmap counts={p.firstShots} tone="flare" label={copy.profileFirstShots} />
					</Panel>
					<Panel title={copy.profilePlacement} className={styles.side}>
						<Heatmap counts={p.placement} tone="sonar" label={copy.profilePlacement} />
					</Panel>
					<Panel title={copy.profileRecent} className={styles.side}>
						<ul className={styles.list}>
							{p.recent.map((g) => (
								<li key={g.id}>
									<span
										className={
											g.result === "win" ? styles.up : g.result === "loss" ? styles.down : styles.muted
										}
									>
										{g.result}
									</span>{" "}
									vs {g.opponent}{" "}
									{g.rated && g.delta !== 0 && (
										<span className={styles.muted}>{g.delta > 0 ? `+${g.delta}` : g.delta}</span>
									)}{" "}
									<Link to="/g/$id" params={{ id: g.id }}>
										replay
									</Link>
								</li>
							))}
						</ul>
					</Panel>
				</div>
			)}
		</main>
	);
}
