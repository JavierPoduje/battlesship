import { useMutation } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { copy } from "../design/tokens.gen";
import { api, useMe, useSignedIn } from "../lib/api";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/signin")({
	validateSearch: (
		s: Record<string, unknown>,
	): { error?: string | undefined; why?: "ranked" | undefined } => ({
		error: typeof s.error === "string" ? s.error.slice(0, 40) : undefined,
		why: s.why === "ranked" ? "ranked" : undefined,
	}),
	component: SignIn,
});

/** The code shown in the browser, to be typed into a terminal. */
export function TerminalCode({ onDone, adding }: { onDone: () => void; adding?: boolean }) {
	const start = useMutation({ mutationFn: () => api<{ code: string }>("link/terminal", {}) });
	const me = useMe();
	const signedIn = useSignedIn();
	const { mutate } = start;
	useEffect(() => mutate(), [mutate]);
	// Poll until the terminal has used the code (it lives two minutes).
	useEffect(() => {
		if (!start.data || adding) return;
		const t = setInterval(async () => {
			const m = await api<{ account?: unknown }>("me");
			if (m.account) {
				clearInterval(t);
				await signedIn();
				onDone();
			}
		}, 1500);
		return () => clearInterval(t);
	}, [start.data, adding, signedIn, onDone]);
	if (start.error) return <p className={styles.error}>{start.error.message}</p>;
	if (!start.data) return <p className={styles.muted}>…</p>;
	return (
		<>
			<p>{adding ? "On the machine with the new key, run:" : "In a terminal with your key, run:"}</p>
			<p>
				<code className={styles.command}>
					{copy.appSshCommand} login {start.data.code}
				</code>
			</p>
			<p className={styles.muted} aria-live="polite">
				{adding ? "Then reload this page. " : "This page signs in by itself. "}The code works once, for two
				minutes.{" "}
				<button type="button" className={styles.inline} onClick={() => mutate()}>
					new code
				</button>
			</p>
			{me.data?.account && adding === undefined && <p>Signed in as {me.data.account.handle}.</p>}
		</>
	);
}

function SignIn() {
	const me = useMe();
	const nav = useNavigate();
	const { error, why } = Route.useSearch();
	useEffect(() => {
		if (me.data?.account) void nav({ to: "/play" });
	}, [me.data, nav]);
	return (
		<main className={styles.screen}>
			<Header />
			{why === "ranked" && <p>{copy.menuRankedSignIn}</p>}
			<div className={styles.menu}>
				{me.data?.github && (
					<Panel title="SIGN IN OR CREATE AN ACCOUNT" className={styles.card}>
						<p>
							<a className={styles.button} href="/auth/github">
								Continue with GitHub
							</a>
						</p>
						<p className={styles.muted}>
							New here? This creates your account. We only read your GitHub username and public SSH keys: no
							email, no password.
						</p>
					</Panel>
				)}
				<Panel
					title={me.data?.github ? "OR USE YOUR TERMINAL" : "SIGN IN WITH YOUR TERMINAL"}
					className={styles.card}
				>
					<TerminalCode onDone={() => void nav({ to: "/play" })} />
					<p className={styles.muted}>
						No account yet? Run <code className={styles.command}>{copy.appSshCommand}</code> and press{" "}
						<kbd>c</kbd>.
					</p>
				</Panel>
			</div>
			{error && (
				<p className={styles.error} role="alert">
					Sign-in did not finish ({error}). Try again.
				</p>
			)}
		</main>
	);
}
