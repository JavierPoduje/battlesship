import { useEffect, useState } from "react";
import { unicodeGlyphs as g, layout, motion } from "../design/tokens.gen";
import { sonarLevel } from "../lib/sonar";
import styles from "./Sea.module.css";

const n = layout.boardSize;
const columns = Array.from({ length: n }, (_, i) => String.fromCharCode(65 + i));
const rows = Array.from({ length: n }, (_, i) => i);
const glyphByLevel = [g.water, g.splash1, g.splash2, g.splash3, g.splash4] as const;

type Ping = { frame: number; x: number; y: number };

const randomPing = (): Ping => ({
	frame: 0,
	x: Math.floor(Math.random() * n),
	y: Math.floor(Math.random() * n),
});

/** Steps the sonar animation at the shared frame rate, like the TUI's tick. */
function usePing(): Ping {
	const [ping, setPing] = useState<Ping>(() => ({ ...randomPing(), frame: motion.pingFrames + 1 }));
	useEffect(() => {
		if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
		let raf = 0;
		let last = performance.now();
		const loop = (now: number) => {
			if (now - last >= motion.frameMs) {
				last = now;
				setPing((p) =>
					p.frame > motion.pingFrames + motion.pingRestFrames ? randomPing() : { ...p, frame: p.frame + 1 },
				);
			}
			raf = requestAnimationFrame(loop);
		};
		raf = requestAnimationFrame(loop);
		return () => cancelAnimationFrame(raf);
	}, []);
	return ping;
}

/** An empty 10×10 sea with a sonar ping rippling across it. Decorative. */
export function Sea() {
	const ping = usePing();
	return (
		<div className={styles.sea} role="img" aria-label="A sonar ping sweeping an empty sea">
			<span />
			{columns.map((c) => (
				<span key={c} className={styles.label}>
					{c}
				</span>
			))}
			{rows.map((y) => [
				<span key={`r${y}`} className={styles.rowLabel}>
					{y + 1}
				</span>,
				...columns.map((column, x) => {
					const level = sonarLevel(x, y, ping.x, ping.y, ping.frame);
					return (
						<span key={`${column}${y + 1}`} className={styles.cell} data-level={level}>
							{glyphByLevel[level]}
						</span>
					);
				}),
			])}
		</div>
	);
}
