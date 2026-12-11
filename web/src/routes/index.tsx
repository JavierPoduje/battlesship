import { createFileRoute } from "@tanstack/react-router";
import { CopyCommand } from "../components/CopyCommand";
import { Panel } from "../components/Panel";
import { Sea } from "../components/Sea";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import styles from "./index.module.css";

export const Route = createFileRoute("/")({
	component: Splash,
});

/** Pre-launch screen. Same composition as the TUI splash (internal/tui/splash.go). */
function Splash() {
	return (
		<main className={styles.screen}>
			<header className={styles.header}>
				<h1 className={styles.wordmark}>
					<span className={styles.mark} aria-hidden="true">
						{g.mark}
					</span>{" "}
					{copy.appName}
				</h1>
				<p className={styles.tagline}>{copy.appTagline}</p>
			</header>

			<Panel title={copy.boardEnemy} className={styles.board}>
				<Sea />
			</Panel>

			<p className={styles.status}>{copy.splashComingSoon}</p>

			<CopyCommand />

			<footer className={styles.footer}>{copy.appNotAffiliated}</footer>
		</main>
	);
}
