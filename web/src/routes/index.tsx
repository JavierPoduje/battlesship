import { createFileRoute, Link } from "@tanstack/react-router";
import { CopyCommand } from "../components/CopyCommand";
import { Panel } from "../components/Panel";
import { Sea } from "../components/Sea";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { useGame } from "../lib/socket";
import styles from "./index.module.css";

export const Route = createFileRoute("/")({
	component: Splash,
});

/** The landing page: the brand, a live sea, the counters and two ways in. */
function Splash() {
	const { presence: p } = useGame();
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

			<p className={styles.status}>
				<span className={styles.online}>{g.online}</span> {copy.presenceOnline({ count: p.online })} ·{" "}
				<span className={styles.atSea}>{g.atSea}</span> {copy.presenceAtSea({ count: p.atSea })}
			</p>

			<div className={styles.ways}>
				<Link to="/play" className={styles.play}>
					{g.pointer} Play in the browser
				</Link>
				<CopyCommand />
			</div>

			<footer className={styles.footer}>{copy.appNotAffiliated}</footer>
		</main>
	);
}
