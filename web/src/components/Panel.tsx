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
	label,
}: {
	title: ReactNode;
	/** The accessible name, when the title is not plain text. */
	label?: string | undefined;
	children: ReactNode;
	className?: string | undefined;
}) {
	return (
		<section
			className={className ? `${styles.panel} ${className}` : styles.panel}
			aria-label={label ?? (typeof title === "string" ? title : undefined)}
		>
			<h2 className={styles.title}>{title}</h2>
			{children}
		</section>
	);
}
