// Subsets the vendored OFL fonts down to exactly the characters battlesship
// uses: printable ASCII and Latin-1 (for Spanish later), every glyph and
// border in design/tokens.json, every character in design/copy.json, and the
// block elements used for heatmaps and sparklines.
//
// Off-the-shelf font packages split fonts by language subset, and none of the
// board glyphs (■ ○ ✕ ▓ ╭) are in any of them, so the browser would fall back
// to a system font and the grid would drift. Subsetting ourselves fixes that
// and keeps each font file small.
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import * as fontkit from "fontkit";
import subsetFont from "subset-font";

const here = dirname(fileURLToPath(import.meta.url));
const web = join(here, "..");
const designDir = join(web, "..", "design");
const outDir = join(web, "src", "fonts");

export async function charset() {
	const tokens = JSON.parse(await readFile(join(designDir, "tokens.json"), "utf8"));
	const copy = JSON.parse(await readFile(join(designDir, "copy.json"), "utf8"));
	const chars = new Set();
	const add = (s) => {
		for (const c of s) chars.add(c);
	};
	for (let cp = 0x20; cp <= 0x7e; cp++) chars.add(String.fromCodePoint(cp));
	for (let cp = 0xa0; cp <= 0xff; cp++) chars.add(String.fromCodePoint(cp));
	add("‘’“”–—…•·×←↑→↓⏎▁▂▃▄▅▆▇█░▒▓▀▌▐");
	for (const group of [tokens.glyphs, tokens.borders]) {
		for (const g of Object.values(group)) add(g.unicode);
	}
	for (const [key, text] of Object.entries(copy)) if (!key.startsWith("$")) add(text);
	return [...chars].sort().join("");
}

const fonts = [
	{ src: "JetBrainsMonoNL-Regular.ttf", out: "jetbrains-mono-400.woff2", strict: true },
	{ src: "JetBrainsMonoNL-Bold.ttf", out: "jetbrains-mono-700.woff2", strict: true },
	// Departure Mono is for display headings only; its missing glyphs fall
	// back to JetBrains Mono through the CSS font stack.
	{ src: "DepartureMono-Regular.otf", out: "departure-mono-400.woff2", strict: false },
];

async function main() {
	const text = await charset();
	await mkdir(outDir, { recursive: true });
	for (const f of fonts) {
		const srcPath = join(web, "fonts-src", f.src);
		const font = fontkit.openSync(srcPath);
		const missing = [...text].filter((c) => !font.hasGlyphForCodePoint(c.codePointAt(0)));
		// Latin-1 holds a few characters no monospace font draws; ignore those.
		const relevant = missing.filter((c) => c.codePointAt(0) > 0xff || /\p{L}/u.test(c));
		if (f.strict && relevant.length > 0) {
			throw new Error(`${f.src} is missing glyphs: ${relevant.join(" ")}`);
		}
		const out = await subsetFont(await readFile(srcPath), text, { targetFormat: "woff2" });
		await writeFile(join(outDir, f.out), out);
		console.log(`fonts: ${f.out} ${(out.length / 1024).toFixed(1)} KiB`);
	}
}

if (import.meta.url === `file://${process.argv[1]}`) {
	main().catch((err) => {
		console.error(err.message);
		process.exit(1);
	});
}
