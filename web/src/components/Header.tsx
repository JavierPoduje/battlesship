import { Link } from "@tanstack/react-router";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { useMe } from "../lib/api";
import { useGame } from "../lib/socket";
import styles from "../screens/screens.module.css";
import { Wordmark } from "./Wordmark";

/** The bar every app page shares: the logo, live counters, who you are. */
export function Header() {
	const st = useGame();
	const me = useMe().data;
	return (
		<header className={styles.header}>
			<h1 className={styles.title}>
				<Link to="/" className={styles.brand}>
					<Wordmark />
				</Link>
			</h1>
			<nav className={styles.presence} aria-label="Site">
				<span className={styles.counts}>
					{st.conn === "offline" ? (
						"reconnecting…"
					) : (
						<>
							<span className={styles.online}>{g.online}</span>{" "}
							{copy.presenceOnline({ count: st.presence.online })} ·{" "}
							{copy.presenceAtSea({ count: st.presence.atSea })}
						</>
					)}
				</span>
				<Link to="/play" className={styles.who}>
					Play
				</Link>
				<Link to="/top" search={{ pool: "classic" }} className={styles.who}>
					Leaderboard
				</Link>
				{me?.account ? (
					<Link to="/account" className={styles.who}>
						{me.account.handle}
					</Link>
				) : (
					<Link to="/signin" className={styles.who} data-primary>
						Sign up / Sign in
					</Link>
				)}
			</nav>
		</header>
	);
}
