import { createFileRoute, Link } from "@tanstack/react-router";
import { Header } from "../components/Header";
import { Panel } from "../components/Panel";
import { copy } from "../design/tokens.gen";
import { KINDS, LENGTH } from "../lib/fleet";
import styles from "../screens/screens.module.css";

export const Route = createFileRoute("/rules")({ component: RulesPage });

const NAME = {
	carrier: copy.shipCarrier,
	dreadnought: copy.shipDreadnought,
	cruiser: copy.shipCruiser,
	submarine: copy.shipSubmarine,
	destroyer: copy.shipDestroyer,
};

// The same lines as the terminal's help panel (internal/tui/app.go helpView).
function RulesPage() {
	return (
		<main className={styles.screen}>
			<Header />
			<Panel title={copy.helpTitle} className={styles.card}>
				<p>{copy.helpGoal}</p>
				<table className={styles.table}>
					<tbody>
						{KINDS.map((k) => (
							<tr key={k}>
								<td>{NAME[k]}</td>
								<td aria-label={`${LENGTH[k]}`}>{"■ ".repeat(LENGTH[k]).trim()}</td>
							</tr>
						))}
					</tbody>
				</table>
				<p className={styles.help}>{copy.helpTouch}</p>
				<p className={styles.help}>
					{copy.helpClassic}
					<br />
					{copy.helpSalvo}
					<br />
					{copy.helpNoExtra}
				</p>
				<p className={styles.help}>
					{copy.helpClock}
					<br />
					{copy.helpEnd}
					<br />
					{copy.helpRanked}
				</p>
				<p>
					<Link to="/play" className={styles.primary}>
						{copy.menuPlay}
					</Link>
				</p>
			</Panel>
		</main>
	);
}
