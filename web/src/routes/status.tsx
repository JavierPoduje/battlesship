import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { ReportLink } from "../components/ReportLink";
import { copy } from "../design/tokens.gen";
import { api } from "../lib/api";
import type { Status } from "../proto/proto.gen";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/status")({ component: StatusPage });

function uptime(s: number): string {
	const d = Math.floor(s / 86400);
	const h = Math.floor((s % 86400) / 3600);
	const m = Math.floor((s % 3600) / 60);
	return d > 0 ? `${d}d ${h}h` : h > 0 ? `${h}h ${m}m` : `${m}m`;
}

function StatusPage() {
	const st = useQuery({
		queryKey: ["status"],
		queryFn: () => api<Status>("status"),
		refetchInterval: 10_000,
	});
	const s = st.data;
	return (
		<main className={styles.screen}>
			<Header />
			<Panel title={copy.statusTitle} className={styles.card}>
				{st.error && <p className={styles.error}>{st.error.message}</p>}
				<p>
					<ReportLink />
				</p>
				{s && (
					<>
						<p role="status">{s.database ? copy.statusOk : copy.statusDown}</p>
						<table className={styles.table}>
							<tbody>
								<tr>
									<th scope="row">{copy.statusVersion}</th>
									<td>{s.version}</td>
								</tr>
								<tr>
									<th scope="row">{copy.statusUp}</th>
									<td>{uptime(s.up)}</td>
								</tr>
								<tr>
									<th scope="row">{copy.statusDatabase}</th>
									<td>{s.database ? "ok" : "down"}</td>
								</tr>
								<tr>
									<th scope="row">{copy.statusPlayers}</th>
									<td>{s.players.online}</td>
								</tr>
								<tr>
									<th scope="row">{copy.statusSsh}</th>
									<td>{s.players.terminal}</td>
								</tr>
								<tr>
									<th scope="row">{copy.statusAtSea}</th>
									<td>{s.players.atSea}</td>
								</tr>
								<tr>
									<th scope="row">{copy.statusQueue}</th>
									<td>{s.players.queue}</td>
								</tr>
							</tbody>
						</table>
					</>
				)}
			</Panel>
		</main>
	);
}
