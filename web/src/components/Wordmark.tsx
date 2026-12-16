import { copy } from "../design/tokens.gen";
import styles from "./Wordmark.module.css";

/** The logo: battle·ssh·ip, the ssh in the brand colour, as in the terminal. */
export function Wordmark({ className }: { className?: string | undefined }) {
	const name = copy.appName;
	const i = name.indexOf("ssh");
	return (
		<span className={className ? `${styles.mark} ${className}` : styles.mark} role="img" aria-label={name}>
			<span aria-hidden="true">
				{name.slice(0, i)}
				<span className={styles.ssh}>ssh</span>
				{name.slice(i + 3)}
			</span>
		</span>
	);
}
