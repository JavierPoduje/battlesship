import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { copy } from "../design/tokens.gen";
import { type AccountPage, api, useSignedIn } from "../lib/api";
import styles from "../screens/screens.module.css";
import { TerminalCode } from "./signin";

export const Route = createFileRoute("/account")({
	validateSearch: (
		s: Record<string, unknown>,
	): { keys?: string | undefined; error?: string | undefined } => ({
		keys: s.keys === "offer" ? "offer" : undefined,
		error: typeof s.error === "string" ? s.error.slice(0, 40) : undefined,
	}),
	component: Account,
});

const day = (iso?: string) => (iso ? new Date(iso).toLocaleDateString() : "never");

function Account() {
	const qc = useQueryClient();
	const nav = useNavigate();
	const signedIn = useSignedIn();
	const { keys: offer, error } = Route.useSearch();
	const page = useQuery({ queryKey: ["account"], queryFn: () => api<AccountPage>("account"), retry: false });
	const refresh = () => qc.invalidateQueries({ queryKey: ["account"] });
	const call = useMutation({
		mutationFn: ({ path, body }: { path: string; body: unknown }) => api(path, body),
		onSuccess: refresh,
	});
	const [handle, setHandle] = useState("");
	const [confirm, setConfirm] = useState("");
	const [adding, setAdding] = useState(false);

	if (page.error) {
		return (
			<main className={styles.screen}>
				<Header />
				<Panel title="ACCOUNT" className={styles.card}>
					<p>You are not signed in.</p>
					<div className={styles.actions}>
						<button type="button" onClick={() => void nav({ to: "/signin" })}>
							Sign in
						</button>
					</div>
				</Panel>
			</main>
		);
	}
	const p = page.data;
	if (!p) return null;
	const signOut = async (path: string) => {
		await api(path, {});
		await signedIn();
		await nav({ to: "/" });
	};

	return (
		<main className={styles.screen}>
			<Header />
			{error && (
				<p className={styles.error} role="alert">
					{error === "github-linked" ? "That GitHub account belongs to another callsign." : error}
				</p>
			)}
			{call.error && (
				<p className={styles.error} role="alert">
					{call.error.message}
				</p>
			)}
			<div className={styles.account}>
				<Panel title="CALLSIGN" className={styles.side}>
					<p className={styles.code}>{p.account.handle}</p>
					<form
						className={styles.join}
						onSubmit={(e) => {
							e.preventDefault();
							call.mutate({ path: "rename", body: { handle } });
						}}
					>
						<label>
							new callsign
							<input
								value={handle}
								onChange={(e) => setHandle(e.target.value)}
								maxLength={16}
								autoComplete="off"
							/>
						</label>
						<button type="submit" disabled={handle.length < 3}>
							rename
						</button>
					</form>
					<p className={styles.muted}>{copy.claimRules}</p>
				</Panel>

				{offer && <GitHubOffer onDone={() => void nav({ to: "/account", search: {} })} />}

				<Panel title="SSH KEYS" className={styles.side}>
					<ul className={styles.list}>
						{p.keys.map((k) => (
							<li key={k.fingerprint}>
								<code>{k.fingerprint}</code> <span className={styles.muted}>{k.comment}</span>
								<span className={styles.muted}> · last used {day(k.lastUsed)}</span>
								<button
									type="button"
									className={styles.inline}
									onClick={() => call.mutate({ path: "keys/delete", body: { fingerprint: k.fingerprint } })}
								>
									remove
								</button>
							</li>
						))}
						{p.keys.length === 0 && <li className={styles.muted}>No keys yet.</li>}
					</ul>
					{adding ? (
						<TerminalCode adding onDone={refresh} />
					) : (
						<div className={styles.actions}>
							<button type="button" onClick={() => setAdding(true)}>
								add a key from another machine
							</button>
						</div>
					)}
				</Panel>

				{p.github && (
					<Panel title="GITHUB" className={styles.side}>
						{p.account.githubId ? (
							<p>Linked. You can sign in with GitHub.</p>
						) : (
							<p>
								<a className={styles.button} href="/auth/github">
									Link GitHub
								</a>
							</p>
						)}
					</Panel>
				)}

				<Panel title="SIGNED-IN BROWSERS" className={styles.side}>
					<ul className={styles.list}>
						{p.sessions.map((s) => (
							<li key={s.id}>
								{s.userAgent} <span className={styles.muted}>· since {day(s.created)}</span>
								{s.id === p.current ? (
									<span className={styles.online}> · this one</span>
								) : (
									<button
										type="button"
										className={styles.inline}
										onClick={() => call.mutate({ path: "sessions/revoke", body: { id: s.id } })}
									>
										sign out
									</button>
								)}
							</li>
						))}
					</ul>
					<div className={styles.actions}>
						<button type="button" onClick={() => void signOut("signout")}>
							sign out
						</button>
						<button type="button" onClick={() => void signOut("sessions/revoke-all")}>
							sign out everywhere
						</button>
					</div>
				</Panel>

				<Panel title="YOUR DATA" className={styles.side}>
					<p>
						<a href="/api/v1/export" download>
							Download everything we store about you (JSON)
						</a>
					</p>
					<form
						className={styles.join}
						onSubmit={async (e) => {
							e.preventDefault();
							await api("delete", { confirm });
							await signedIn();
							await nav({ to: "/" });
						}}
					>
						<label>
							type your callsign to delete your account
							<input value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />
						</label>
						<button type="submit" disabled={confirm.toLowerCase() !== p.account.handle.toLowerCase()}>
							delete account
						</button>
					</form>
					<p className={styles.muted}>Your games stay in the record, played by a "deleted captain".</p>
				</Panel>
			</div>
		</main>
	);
}

/** After a GitHub sign-in: "Link these 2 SSH keys?" */
function GitHubOffer({ onDone }: { onDone: () => void }) {
	const qc = useQueryClient();
	const offer = useQuery({
		queryKey: ["github-keys"],
		queryFn: () => api<{ fingerprint: string; type: string; linked: boolean }[]>("github/keys"),
	});
	const link = useMutation({
		mutationFn: () => api<{ added: number }>("github/keys", {}),
		onSuccess: async () => {
			await qc.invalidateQueries({ queryKey: ["account"] });
			onDone();
		},
	});
	const fresh = (offer.data ?? []).filter((k) => !k.linked);
	if (fresh.length === 0) return null;
	return (
		<Panel title="FROM GITHUB" className={styles.side}>
			<p>
				Link {fresh.length === 1 ? "this SSH key" : `these ${fresh.length} SSH keys`}? Then{" "}
				<code className={styles.command}>{copy.appSshCommand}</code> knows you.
			</p>
			<ul className={styles.list}>
				{fresh.map((k) => (
					<li key={k.fingerprint}>
						<code>{k.fingerprint}</code> <span className={styles.muted}>{k.type}</span>
					</li>
				))}
			</ul>
			<div className={styles.actions}>
				<button type="button" onClick={() => link.mutate()}>
					link {fresh.length === 1 ? "it" : "them"}
				</button>
				<button type="button" onClick={onDone}>
					not now
				</button>
			</div>
		</Panel>
	);
}
