import type { Ship, ShipKind } from "../proto/proto.gen";

/** Fleet order, as internal/game: it fixes the commitment encoding. */
export const KINDS: readonly ShipKind[] = ["carrier", "dreadnought", "cruiser", "submarine", "destroyer"];
export const LENGTH: Record<ShipKind, number> = {
	carrier: 5,
	dreadnought: 4,
	cruiser: 3,
	submarine: 3,
	destroyer: 2,
};
export const SIZE = 10;

/** A cell is row*10+col, exactly as Go's game.Cell. */
export type Cell = number;

export const cellName = (c: Cell) => `${String.fromCharCode(65 + (c % SIZE))}${Math.floor(c / SIZE) + 1}`;

export function parseCell(s: string): Cell | undefined {
	const m = /^([A-J])(10|[1-9])$/.exec(s);
	if (!m?.[1] || !m[2]) return undefined;
	return (Number(m[2]) - 1) * SIZE + (m[1].charCodeAt(0) - 65);
}

/** The cells a ship covers, or undefined if it leaves the board. */
export function shipCells(s: Ship): Cell[] | undefined {
	const bow = parseCell(s.bow);
	if (bow === undefined) return undefined;
	const r = Math.floor(bow / SIZE);
	const c = bow % SIZE;
	const n = LENGTH[s.kind];
	if ((s.dir === "h" ? c : r) + n > SIZE) return undefined;
	return Array.from({ length: n }, (_, i) => (s.dir === "h" ? bow + i : bow + i * SIZE));
}

/** Whether ship s fits next to the already placed ones. */
export function fits(s: Ship, placed: readonly Ship[]): boolean {
	const cells = shipCells(s);
	if (!cells) return false;
	const taken = new Set(placed.flatMap((p) => shipCells(p) ?? []));
	return cells.every((c) => !taken.has(c));
}

/** Go's Layout.Encode: version byte 1, then bow and direction per ship in fleet order. */
export function encodeLayout(layout: readonly Ship[]): Uint8Array | undefined {
	const out = new Uint8Array(1 + 2 * KINDS.length);
	out[0] = 1;
	for (const [i, kind] of KINDS.entries()) {
		const s = layout.find((x) => x.kind === kind);
		const bow = s && parseCell(s.bow);
		if (!s || bow === undefined) return undefined;
		out[1 + 2 * i] = bow;
		out[2 + 2 * i] = s.dir === "h" ? 0 : 1;
	}
	return out;
}

const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
const unhex = (s: string) => new Uint8Array((s.match(/../g) ?? []).map((x) => Number.parseInt(x, 16)));

/**
 * Recomputes SHA-256(encode(layout) ‖ salt) and compares it with the
 * commitment the server published before the first shot (ADR 0003).
 */
export async function verifyFleet(
	layout: readonly Ship[],
	saltHex: string,
	commitHex: string,
): Promise<boolean> {
	const enc = encodeLayout(layout);
	const salt = unhex(saltHex);
	if (!enc || salt.length !== 32 || !/^[0-9a-f]{64}$/.test(saltHex)) return false;
	const msg = new Uint8Array(enc.length + salt.length);
	msg.set(enc);
	msg.set(salt, enc.length);
	const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", msg));
	return hex(digest) === commitHex;
}
