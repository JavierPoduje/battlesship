import { createFileRoute, Link } from "@tanstack/react-router";
import { useEffect } from "react";
import { Board } from "../components/Board";
import { CopyCommand } from "../components/CopyCommand";
import { LiveGames, Ticker, watchLook } from "../components/Live";
import { Panel } from "../components/Panel";
import { ReportLink } from "../components/ReportLink";
import { Sea } from "../components/Sea";
import { Wordmark } from "../components/Wordmark";
import { copy, unicodeGlyphs as g } from "../design/tokens.gen";
import { heatBoard, opp } from "../lib/game";
import { conn, useGame } from "../lib/socket";
import styles from "./index.module.css";

export const Route = createFileRoute("/")({
	component: Splash,
});

/** The landing page: the brand, a live sea, the counters and two ways in. */
function Splash() {
	const st = useGame();
	const p = st.presence;
	const show = useExhibition();
	return (
		<main className={styles.screen}>
			<div className={styles.hero}>
				<header className={styles.header}>
					<h1 className={styles.wordmark}>
						<Wordmark />
					</h1>
					<p className={styles.tagline}>{copy.appTagline}</p>
					<p className={styles.about}>{copy.appAbout}</p>
					<div className={styles.ways}>
						<Link to="/play" className={styles.play}>
							Play now
						</Link>
						<span className={styles.or}>or in a terminal</span>
						<CopyCommand />
					</div>
					<p className={styles.status}>
						<span className={styles.online}>{g.online}</span> {copy.presenceOnline({ count: p.online })} ·{" "}
						{copy.presenceAtSea({ count: p.atSea })}
					</p>
				</header>

				{show ? (
					<Panel title={copy.liveExhibitionTitle} className={styles.board}>
						<Board
							label={copy.liveExhibitionTitle}
							look={watchLook(show, heatBoard(show) ?? opp(show), true)}
						/>
						<p className={styles.caption}>
							{show.s.seats[0].label} vs {show.s.seats[1].label}
						</p>
						<p className={styles.caption}>
							{show.s.phase === "finished"
								? copy.liveExhibitionBetween
								: copy.liveHeat({ name: show.s.seats[heatBoard(show) ?? opp(show)].label })}
						</p>
					</Panel>
				) : (
					// Same title and (invisible) captions as the exhibition, so the swap does not shift the page.
					<Panel title={copy.liveExhibitionTitle} className={styles.board}>
						<Sea />
						<div aria-hidden="true" style={{ visibility: "hidden" }}>
							<p className={styles.caption}>Kraken vs Sonar</p>
							<p className={styles.caption}>{copy.liveHeat({ name: "Sonar" })}</p>
						</div>
					</Panel>
				)}
			</div>

			<div className={styles.live}>
				<Panel title={copy.liveTitle}>
					<LiveGames games={st.lobby} />
				</Panel>
				<Panel title={copy.tickerTitle}>
					<Ticker items={st.ticker} />
				</Panel>
			</div>

			<footer className={styles.footer}>
				{copy.appMadeBy} <a href={`https://${copy.appAuthorSite}`}>{copy.appAuthor}</a> ·{" "}
				{copy.appNotAffiliated} · <Link to="/rules">{copy.helpLink}</Link> ·{" "}
				<Link to="/status">{copy.statusLink}</Link> · <ReportLink />
			</footer>
		</main>
	);
}

/**
 * Watches the exhibition while the page is open, unless this browser is
 * playing a match of its own. Returns the exhibition's view.
 */
function useExhibition() {
	const st = useGame();
	const id = st.lobby.find((x) => x.exhibition)?.match;
	const playing = st.match !== undefined && st.match.s.you >= 0 && st.match.s.phase !== "finished";
	useEffect(() => {
		if (!id || playing) return;
		conn.send({ t: "spectate", d: { match: id } });
	}, [id, playing]);
	useEffect(
		() => () => {
			const m = conn.state.match;
			if (m && m.s.you < 0 && m.s.exhibition) {
				conn.send({ t: "spectate", d: { match: "" } });
				conn.update((s) => ({ ...s, match: undefined }));
			}
		},
		[],
	);
	return st.match?.s.exhibition ? st.match : undefined;
}
