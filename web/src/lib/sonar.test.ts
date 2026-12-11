import { describe, expect, it } from "vitest";
import fixture from "../../../design/fixtures/sonar.json";
import { sonarLevel } from "./sonar";

describe("sonarLevel", () => {
	it("matches the Go implementation frame for frame", () => {
		for (const c of fixture.cases) {
			const levels = c.levels.map((row, y) =>
				row.map((_, x) => sonarLevel(x, y, c.originX, c.originY, c.frame)),
			);
			expect(levels, `origin ${c.originX},${c.originY} frame ${c.frame}`).toEqual(c.levels);
		}
	});
});
