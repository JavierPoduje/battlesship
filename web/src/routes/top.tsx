import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { copy } from "../design/tokens.gen";
import { api } from "../lib/api";
import type { Leaderboard, Mode } from "../proto/proto.gen";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/top")({
	validateSearch: (s: Record<string, unknown>): { pool: Mode } => ({
		pool: s.pool === "salvo" ? "salvo" : "classic",
	}),
	component: Top,
});

function Top() {
	const { pool } = Route.useSearch();
	const lb = useQuery({ queryKey: ["top", pool], queryFn: () => api<Leaderboard>(`top/${pool}`) });
	return (
		<main className={styles.screen}>
			<Header />
			<Panel
				title={copy.topTitle({ pool: pool === "classic" ? "Classic" : "Salvo" })}
				className={styles.card}
			>
				<div className={styles.tabs}>
					{(["classic", "salvo"] as const).map((p) => (
						<Link key={p} to="/top" search={{ pool: p }} aria-current={p === pool ? "page" : undefined}>
							{p}
						</Link>
					))}
				</div>
				<p className={styles.help}>
					{copy.topPools} {pool === "classic" ? copy.menuModeClassic : copy.menuModeSalvo}
				</p>
				{lb.error && <p className={styles.error}>{lb.error.message}</p>}
				{lb.data && lb.data.rows.length === 0 && <p className={styles.muted}>{copy.topEmpty}</p>}
				{lb.data && lb.data.rows.length > 0 && (
					<table className={styles.table}>
						<thead>
							<tr>
								<th scope="col">#</th>
								<th scope="col">name</th>
								<th scope="col">rating</th>
								<th scope="col">won</th>
								<th scope="col">lost</th>
							</tr>
						</thead>
						<tbody>
							{lb.data.rows.map((r) => (
								<tr key={r.handle}>
									<td>{r.rank}</td>
									<td>
										<Link to="/u/$handle" params={{ handle: r.handle }}>
											{r.handle}
										</Link>
									</td>
									<td>{r.rating}</td>
									<td>{r.wins}</td>
									<td>{r.losses}</td>
								</tr>
							))}
						</tbody>
					</table>
				)}
			</Panel>
		</main>
	);
}
