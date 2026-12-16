import { useMutation, useQuery } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { api, useSignedIn } from "../lib/api";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/link/$code")({ component: OpenFromTerminal });

/**
 * "Open in browser": the terminal showed a QR code for this page. The code
 * is only used on an explicit click, so link previews cannot spend it.
 */
function OpenFromTerminal() {
	const { code } = Route.useParams();
	const nav = useNavigate();
	const signedIn = useSignedIn();
	const peek = useQuery({
		queryKey: ["link", code],
		queryFn: () => api<{ handle: string }>(`link/${code}`),
		retry: false,
	});
	const use = useMutation({
		mutationFn: () => api(`link/${code}`, {}),
		onSuccess: async () => {
			await signedIn();
			await nav({ to: "/play" });
		},
	});
	return (
		<main className={styles.screen}>
			<Header />
			<Panel title="Open in browser" className={styles.card}>
				{peek.isPending && <p className={styles.muted}>…</p>}
				{peek.error && <p className={styles.error}>{peek.error.message}</p>}
				{peek.data && (
					<>
						<p>
							Sign this browser in as <strong>{peek.data.handle}</strong>?
						</p>
						<div className={styles.actions}>
							<button type="button" onClick={() => use.mutate()} disabled={use.isPending}>
								Sign in as {peek.data.handle}
							</button>
						</div>
						{use.error && <p className={styles.error}>{use.error.message}</p>}
					</>
				)}
			</Panel>
		</main>
	);
}
