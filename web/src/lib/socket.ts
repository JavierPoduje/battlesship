import { useSyncExternalStore } from "react";
import { type ClientMessage, PROTOCOL_VERSION } from "../proto/proto.gen";
import { initial, reduce, type ServerEnvelope, type State } from "./game";

type Listener = () => void;

/**
 * The one connection to the server. It reconnects with jittered backoff; on
 * reconnect the server puts a player straight back into their match, and a
 * spectator resumes from the last event seen.
 */
class Connection {
	state: State = initial;
	private ws: WebSocket | undefined;
	private listeners = new Set<Listener>();
	private attempt = 0;
	private ping: ReturnType<typeof setInterval> | undefined;
	private outbox: string[] = [];

	constructor(private url: string) {}

	subscribe = (l: Listener) => {
		this.listeners.add(l);
		if (!this.ws) this.connect();
		return () => this.listeners.delete(l);
	};

	snapshot = () => this.state;

	private set(next: State) {
		if (next === this.state) return;
		this.state = next;
		for (const l of this.listeners) l();
	}

	private connect() {
		const ws = new WebSocket(this.url);
		this.ws = ws;
		ws.onopen = () => {
			this.attempt = 0;
			const m = this.state.match;
			if (m && m.s.you < 0 && m.s.phase !== "finished") {
				this.send({ t: "resume", d: { match: m.s.match, lastSeq: this.state.lastSeq } });
			}
			for (const b of this.outbox.splice(0)) ws.send(b);
			this.ping = setInterval(() => this.send({ t: "ping", d: { clientNow: Date.now() } }), 25_000);
		};
		ws.onmessage = (ev) => {
			try {
				this.set(reduce(this.state, JSON.parse(String(ev.data)) as ServerEnvelope, Date.now()));
			} catch {
				// A malformed frame is the server's bug; skip it rather than die.
			}
		};
		ws.onclose = () => {
			clearInterval(this.ping);
			this.set({ ...this.state, conn: "offline" });
			const delay = Math.min(10_000, 500 * 2 ** this.attempt++) * (0.5 + Math.random() / 2);
			setTimeout(() => this.connect(), delay);
		};
	}

	send(m: ClientMessage) {
		const b = JSON.stringify({ v: PROTOCOL_VERSION, ...m });
		if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(b);
		else this.outbox.push(b);
	}

	/** Reconnects, e.g. after signing in, so the server sees the new identity. */
	reconnect() {
		this.ws?.close();
	}

	/** Local-only changes (leaving a finished match, clearing an error). */
	update(f: (s: State) => State) {
		this.set(f(this.state));
	}
}

const proto = typeof location !== "undefined" && location.protocol === "https:" ? "wss:" : "ws:";
export const conn = new Connection(typeof location !== "undefined" ? `${proto}//${location.host}/ws` : "");

export function useGame(): State {
	return useSyncExternalStore(conn.subscribe, conn.snapshot);
}
