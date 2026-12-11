import { useState } from "react";
import { copy } from "../design/tokens.gen";
import styles from "./CopyCommand.module.css";

/** The terminal entry point, one click from the clipboard. */
export function CopyCommand() {
	const [copied, setCopied] = useState(false);
	const onCopy = async () => {
		try {
			await navigator.clipboard.writeText(copy.appSshCommand);
			setCopied(true);
			setTimeout(() => setCopied(false), 1600);
		} catch {
			// Clipboard can be denied (insecure context, permissions); the command
			// is still visible and selectable.
		}
	};
	return (
		<button type="button" className={styles.command} onClick={onCopy}>
			<span className={styles.prompt} aria-hidden="true">
				$
			</span>
			<span className={styles.text}>{copy.appSshCommand}</span>
			<span className={styles.action} aria-live="polite">
				{copied ? "copied ✓" : "copy"}
			</span>
		</button>
	);
}
