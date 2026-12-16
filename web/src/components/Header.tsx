import { Link } from "@tanstack/react-router";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { useMe } from "../lib/api";
import { useGame } from "../lib/socket";
import styles from "../screens/screens.module.css";

/** The bar every app page shares: brand, live counters, who you are. */
export function Header() {
	const st = useGame();
	const me = useMe().data;
	return (
		<header className={styles.header}>
			<h1 className={styles.title}>
				<Link to="/" className={styles.brand}>
					<span aria-hidden="true">{g.mark}</span> {copy.appName}
				</Link>
			</h1>
			<span className={styles.presence}>
				{st.conn === "offline" ? (
					<span className={styles.muted}>reconnecting…</span>
				) : (
					<>
						<span className={styles.online}>{g.online}</span>{" "}
						{copy.presenceOnline({ count: st.presence.online })}{" "}
						<span className={styles.atSea}>{g.atSea}</span> {copy.presenceAtSea({ count: st.presence.atSea })}
					</>
				)}
				<Link to="/top" search={{ pool: "classic" }} className={styles.who}>
					leaderboard
				</Link>
				{me?.account ? (
					<Link to="/account" className={styles.who}>
						{me.account.handle}
					</Link>
				) : (
					<Link to="/signin" className={styles.who}>
						sign in / sign up
					</Link>
				)}
			</span>
		</header>
	);
}
