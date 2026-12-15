import { cellName, SIZE } from "../lib/fleet";
import styles from "./Heatmap.module.css";

/** A 10×10 grid tinted by count. The label names the hottest cells. */
export function Heatmap({
	counts,
	tone,
	label,
}: {
	counts: number[];
	tone: "sonar" | "flare";
	label: string;
}) {
	const top = Math.max(1, ...counts);
	const hottest = counts
		.map((n, i) => [n, i] as const)
		.filter(([n]) => n > 0)
		.sort((a, b) => b[0] - a[0])
		.slice(0, 3)
		.map(([, i]) => cellName(i));
	const summary = hottest.length ? `${label}: most often ${hottest.join(", ")}` : `${label}: no games yet`;
	return (
		<div
			className={styles.grid}
			role="img"
			aria-label={summary}
			style={{ ["--tone" as string]: `var(--color-${tone})` }}
		>
			{Array.from({ length: SIZE * SIZE }, (_, i) => (
				<span
					// biome-ignore lint/suspicious/noArrayIndexKey: cells are positions
					key={i}
					style={{ ["--heat" as string]: `${Math.round((100 * (counts[i] ?? 0)) / top)}%` }}
				/>
			))}
		</div>
	);
}
