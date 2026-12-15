import { describe, expect, it } from "vitest";
import type { MatchSnapshot } from "../proto/proto.gen";
import { heatBoard, initial, reduce, type State } from "./game";

const env = (t: string, d: unknown) => ({ v: 1, t, d });

const snap: MatchSnapshot = {
	match: "abcd1234",
	seq: 1,
	mode: "classic",
	tc: "5+3",
	rated: false,
	seats: [
		{ label: "kraken", client: "bot" },
		{ label: "sonar", client: "bot" },
	],
	you: -1,
	controller: false,
	phase: "battle",
	placed: [true, true],
	boards: [
		{ shots: [], sunk: [] },
		{ shots: [], sunk: [] },
	],
	commits: ["", ""],
	turn: 0,
	volley: 1,
	clock: { left: [1, 1], running: 0, serverNow: 0 },
	viewers: 1,
	exhibition: true,
	heat: Array(100).fill(5),
	online: [true, true],
} as MatchSnapshot;

describe("live layer", () => {
	it("keeps the lobby and the newest results first", () => {
		let st: State = reduce(initial, env("lobby.games", { games: [{ match: "x" }] }), 0);
		expect(st.lobby).toHaveLength(1);
		const item = (match: string) => ({
			match,
			mode: "classic",
			winner: "a",
			loser: "b",
			reason: "sunk",
			shots: 30,
			at: 0,
		});
		st = reduce(st, env("ticker", { items: [item("1"), item("2")] }), 0);
		st = reduce(st, env("ticker", { items: [item("3")] }), 0);
		expect(st.ticker.map((x) => x.match)).toEqual(["3", "2", "1"]);
		for (let i = 4; i < 20; i++) st = reduce(st, env("ticker", { items: [item(String(i))] }), 0);
		expect(st.ticker).toHaveLength(8);
	});

	it("shades the board Kraken attacks, and shows emotes", () => {
		let st = reduce(initial, env("match.snapshot", snap), 0);
		const m = st.match;
		expect(m && heatBoard(m)).toBe(1);
		st = reduce(
			st,
			env("match.event", {
				match: "abcd1234",
				kind: "emote",
				player: 1,
				at: 0,
				emote: "gg",
				turn: 0,
				volley: 1,
			}),
			50,
		);
		expect(st.match?.emote).toEqual({ player: 1, text: "gg", at: 50 });
		st = reduce(
			st,
			env("match.event", {
				match: "abcd1234",
				kind: "volley",
				player: 0,
				at: 0,
				shots: [{ cell: "A1", result: "miss" }],
				turn: 1,
				volley: 1,
			}),
			60,
		);
		expect(st.match?.heat).toBeUndefined(); // the heat comes with Kraken's volleys only while it plays
	});
});
