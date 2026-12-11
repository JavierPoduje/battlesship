import type { ReactNode } from "react";
import styles from "./Panel.module.css";

/**
 * A titled box: the web twin of the TUI's rounded Lip Gloss panel
 * ╭─ TITLE ───╮. The title sits on the top border, just like in the terminal.
 */
export function Panel({
	title,
	children,
	className,
}: {
	title: string;
	children: ReactNode;
	className?: string | undefined;
}) {
	return (
		<section className={className ? `${styles.panel} ${className}` : styles.panel} aria-label={title}>
			<h2 className={styles.title}>{title}</h2>
			{children}
		</section>
	);
}
