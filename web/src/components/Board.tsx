import { type CSSProperties, type KeyboardEvent, useEffect, useRef } from "react";
import { type Cell, cellName, SIZE } from "../lib/fleet";
import styles from "./Board.module.css";

export type Tone = "water" | "miss" | "hit" | "sunk" | "ship" | "revealed" | "ghost" | "bad" | "target";
/** heat (0–99) shades the cell: Kraken's odds, shown to spectators. */
export type Look = { glyph: string; tone: Tone; label: string; heat?: number | undefined };

const columns = Array.from({ length: SIZE }, (_, i) => String.fromCharCode(65 + i));
const rows = Array.from({ length: SIZE }, (_, i) => i);

/** Arrow keys and hjkl move the cursor, as in the terminal. */
export function moveCell(c: Cell, key: string): Cell | undefined {
	const r = Math.floor(c / SIZE);
	const col = c % SIZE;
	switch (key) {
		case "ArrowUp":
		case "k":
			return Math.max(r - 1, 0) * SIZE + col;
		case "ArrowDown":
		case "j":
			return Math.min(r + 1, SIZE - 1) * SIZE + col;
		case "ArrowLeft":
		case "h":
			return r * SIZE + Math.max(col - 1, 0);
		case "ArrowRight":
		case "l":
			return r * SIZE + Math.min(col + 1, SIZE - 1);
	}
	return undefined;
}

/**
 * A 10×10 board: an ARIA grid with one tab stop (roving tabindex). Every
 * cell says what it is ("G3, hit"); the terminal's glyphs are the visuals.
 */
export function Board({
	label,
	look,
	cursor,
	onCursor,
	onActivate,
	onRotate,
}: {
	label: string;
	look: (c: Cell) => Look;
	cursor?: Cell | undefined;
	onCursor?: ((c: Cell) => void) | undefined;
	onActivate?: ((c: Cell) => void) | undefined;
	onRotate?: (() => void) | undefined;
}) {
	const grid = useRef<HTMLTableElement>(null);
	const interactive = onActivate !== undefined;
	const focusCell = cursor ?? 0;

	// Keep DOM focus on the cursor while the board has it.
	useEffect(() => {
		const el = grid.current;
		if (!el?.contains(document.activeElement)) return;
		el.querySelector<HTMLElement>(`[data-cell="${focusCell}"]`)?.focus();
	}, [focusCell]);

	const onKeyDown = (e: KeyboardEvent) => {
		const next = moveCell(focusCell, e.key);
		if (next !== undefined) {
			e.preventDefault();
			onCursor?.(next);
		} else if (e.key === "Enter" || e.key === " ") {
			e.preventDefault();
			onActivate?.(focusCell);
		}
	};

	return (
		<table
			ref={grid}
			role={interactive ? "grid" : undefined}
			aria-label={label}
			className={styles.board}
			data-interactive={interactive || undefined}
			onKeyDown={interactive ? onKeyDown : undefined}
		>
			<thead className={styles.row}>
				<tr className={styles.row}>
					<td />
					{columns.map((c) => (
						<th key={c} scope="col" className={styles.label}>
							{c}
						</th>
					))}
				</tr>
			</thead>
			<tbody className={styles.row}>
				{rows.map((y) => (
					<tr key={y} className={styles.row}>
						<th scope="row" className={styles.rowLabel}>
							{y + 1}
						</th>
						{columns.map((_, x) => {
							const c = y * SIZE + x;
							const l = look(c);
							const isCursor = interactive && c === cursor;
							return (
								// biome-ignore lint/a11y/useKeyWithClickEvents: the grid handles keys (roving tabindex)
								<td
									key={c}
									role={interactive ? "gridcell" : undefined}
									data-cell={c}
									data-tone={l.tone}
									data-cursor={isCursor || undefined}
									aria-label={`${cellName(c)}, ${l.label}`}
									tabIndex={interactive ? (c === focusCell ? 0 : -1) : undefined}
									className={styles.cell}
									style={l.heat ? ({ "--heat": `${l.heat}%` } as CSSProperties) : undefined}
									onClick={interactive ? () => onActivate?.(c) : undefined}
									onMouseEnter={interactive ? () => onCursor?.(c) : undefined}
									onFocus={interactive ? () => c !== cursor && onCursor?.(c) : undefined}
									onContextMenu={
										onRotate
											? (e) => {
													e.preventDefault();
													onRotate();
												}
											: undefined
									}
								>
									{l.glyph}
								</td>
							);
						})}
					</tr>
				))}
			</tbody>
		</table>
	);
}
