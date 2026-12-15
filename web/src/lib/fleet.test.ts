import { describe, expect, it } from "vitest";
import type { Ship } from "../proto/proto.gen";
import { cellName, encodeLayout, fits, parseCell, shipCells, verifyFleet } from "./fleet";

// Computed by Go's game.Commit for the same layout and salt 00 01 … 1f.
const layout: Ship[] = [
	{ kind: "carrier", bow: "A1", dir: "h" },
	{ kind: "dreadnought", bow: "J1", dir: "v" },
	{ kind: "cruiser", bow: "A5", dir: "h" },
	{ kind: "submarine", bow: "A7", dir: "h" },
	{ kind: "destroyer", bow: "A9", dir: "h" },
];
const salt = Array.from({ length: 32 }, (_, i) => i.toString(16).padStart(2, "0")).join("");
const commit = "d92ca69cf57158c8aa5f1dbbb0004f2fd466938af729d6b697a573caae7faee2";

describe("fleet", () => {
	it("names cells like Go", () => {
		expect(parseCell("G3")).toBe(26);
		expect(cellName(26)).toBe("G3");
		expect(parseCell("J10")).toBe(99);
		expect(parseCell("K1")).toBeUndefined();
		expect(parseCell("A11")).toBeUndefined();
	});

	it("encodes a layout exactly as Go does", () => {
		const hex = Array.from(encodeLayout(layout) ?? [], (b) => b.toString(16).padStart(2, "0")).join("");
		expect(hex).toBe("010000090128003c005000");
	});

	it("verifies the commitment, and rejects any change", async () => {
		expect(await verifyFleet(layout, salt, commit)).toBe(true);
		expect(await verifyFleet([...layout].reverse(), salt, commit)).toBe(true); // order on the wire is free
		const moved = layout.map((s) => (s.kind === "destroyer" ? { ...s, bow: "B9" } : s));
		expect(await verifyFleet(moved, salt, commit)).toBe(false);
		expect(await verifyFleet(layout, `${salt.slice(0, 62)}ff`, commit)).toBe(false);
		expect(await verifyFleet(layout, "zz", commit)).toBe(false);
	});

	it("keeps ships on the board and apart", () => {
		expect(shipCells({ kind: "carrier", bow: "G1", dir: "h" })).toBeUndefined();
		expect(shipCells({ kind: "destroyer", bow: "A10", dir: "v" })).toBeUndefined();
		expect(fits({ kind: "cruiser", bow: "A1", dir: "v" }, layout)).toBe(false);
		expect(fits({ kind: "cruiser", bow: "A2", dir: "h" }, layout)).toBe(true);
	});
});
