import { readFileSync } from "node:fs";
import { join } from "node:path";
import * as fontkit from "fontkit";
import { describe, expect, it } from "vitest";
import { unicodeBorders, unicodeGlyphs } from "./tokens.gen";

// The subsetted fonts are built by scripts/fonts.mjs (run before tests). If a
// glyph is missing, the browser silently falls back to another font and the
// board grid drifts by a fraction of a cell, so this is worth a test.
const fontsDir = join(__dirname, "..", "fonts");

describe("web fonts", () => {
	for (const file of ["jetbrains-mono-400.woff2", "jetbrains-mono-700.woff2"]) {
		it(`${file} contains every glyph and border token`, () => {
			const font = fontkit.create(readFileSync(join(fontsDir, file))) as fontkit.Font;
			const chars = [...Object.values(unicodeGlyphs), ...Object.values(unicodeBorders)].join("");
			const missing = [...chars].filter((c) => !font.hasGlyphForCodePoint(c.codePointAt(0) ?? 0));
			expect(missing).toEqual([]);
		});
	}
});
