import { useQuery, useQueryClient } from "@tanstack/react-query";
import { conn } from "./socket";

export type Account = { id: string; handle: string; githubId?: number; created: string };
export type Key = {
	fingerprint: string;
	publicKey: string;
	comment: string;
	created: string;
	lastUsed?: string;
};
export type Session = { id: string; created: string; lastSeen: string; userAgent: string };
export type Me = { account?: Account; github: boolean };
export type AccountPage = {
	account: Account;
	keys: Key[];
	sessions: Session[];
	current: string;
	github: boolean;
};

/** A JSON call to the REST API. State-changing calls carry the header the server's CSRF guard asks for. */
export async function api<T>(path: string, body?: unknown): Promise<T> {
	const init: RequestInit =
		body === undefined
			? { credentials: "same-origin" }
			: {
					method: "POST",
					headers: { "Content-Type": "application/json", "X-Battlesship": "1" },
					body: JSON.stringify(body),
					credentials: "same-origin",
				};
	const res = await fetch(`/api/v1/${path}`, init);
	const data = (await res.json().catch(() => ({}))) as T & { error?: string };
	if (!res.ok) throw new Error(data.error ?? res.statusText);
	return data;
}

export function useMe() {
	return useQuery({ queryKey: ["me"], queryFn: () => api<Me>("me") });
}

/** After signing in or out: refresh who we are, and reconnect the game socket as them. */
export function useSignedIn() {
	const qc = useQueryClient();
	return async () => {
		await qc.invalidateQueries();
		conn.reconnect();
	};
}
