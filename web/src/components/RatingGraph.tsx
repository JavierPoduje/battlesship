import type { RatingPoint } from "../proto/proto.gen";

/** Rating after each game, as a line. Points are evenly spaced by game. */
export function RatingGraph({ points }: { points: RatingPoint[] }) {
	if (points.length < 2) return null;
	const w = 320;
	const h = 80;
	const ratings = points.map((p) => p.rating);
	const lo = Math.min(...ratings);
	const hi = Math.max(...ratings);
	const y = (r: number) => (hi === lo ? h / 2 : h - 4 - ((r - lo) * (h - 8)) / (hi - lo));
	const d = points
		.map((p, i) => `${((i * w) / (points.length - 1)).toFixed(1)},${y(p.rating).toFixed(1)}`)
		.join(" ");
	const first = ratings[0] ?? 0;
	const last = ratings[ratings.length - 1] ?? 0;
	return (
		<figure style={{ margin: 0 }}>
			<svg
				viewBox={`0 0 ${w} ${h}`}
				width="100%"
				height={h}
				preserveAspectRatio="none"
				role="img"
				aria-label={`Rating over ${points.length} games: from ${first} to ${last}, between ${lo} and ${hi}`}
			>
				<polyline
					points={d}
					fill="none"
					stroke="var(--color-sonar)"
					strokeWidth="2"
					vectorEffect="non-scaling-stroke"
				/>
			</svg>
			<figcaption style={{ color: "var(--color-mist)", display: "flex", justifyContent: "space-between" }}>
				<span>low {lo}</span>
				<span>high {hi}</span>
			</figcaption>
		</figure>
	);
}
